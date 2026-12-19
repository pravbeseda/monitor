package hub

import (
	"context"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"net/url"
	"slices"

	"github.com/pravbeseda/monitor/internal/i18n"
	"github.com/pravbeseda/monitor/internal/state"
)

var forgetTemplate = template.Must(template.ParseFS(templates, "templates/forget.html", "templates/shell.html"))

// NodeRemover is what deleting a node needs of persistence: everything stored under its name
// gone at once, and whether there was anything (ADR 0061).
type NodeRemover interface {
	DeleteNode(ctx context.Context, node string) (bool, error)
}

// forgetView is the page that asks before a node is deleted.
type forgetView struct {
	shell
	Node          string
	LastSeenLabel string
	LastSeen      string
	Series        string
	Warning       string
	Action        string
	DeleteLabel   string
	CancelLabel   string
	CancelURL     string
}

// Forget serves the page that deletes a node the configuration no longer names, with all its
// history, and the post that does it (docs/specs/node-removal.md).
func Forget(read StateReader, store NodeRemover) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lang := language(r.URL.Query())
		printer := i18n.For(i18n.Negotiate(lang, r.Header.Get("Accept-Language"))).In(zoneOf(r))
		shellHeaders(w)
		// A click lured through another site's frame would carry this hub's own origin.
		w.Header().Set("X-Frame-Options", "DENY")

		if r.Method != http.MethodGet && r.Method != http.MethodPost {
			http.Error(w, printer.T("error.method"), http.StatusMethodNotAllowed)
			return
		}
		if r.Method == http.MethodPost && !sameOrigin(r) {
			http.Error(w, printer.T("error.origin"), http.StatusForbidden)
			return
		}
		name, err := nodeOf(r.URL.RawQuery)
		if err != nil {
			http.Error(w, printer.T("error.node_query"), http.StatusBadRequest)
			return
		}
		ctx := r.Context()
		if r.Method == http.MethodPost {
			// Asked for once, a deletion is finished whether or not the reader waits for it.
			ctx = context.WithoutCancel(ctx)
		}
		current, err := read(ctx)
		if err != nil {
			storageFailure(w, printer, err)
			return
		}
		at := slices.IndexFunc(current.Nodes, func(n state.Node) bool { return n.Node == name })
		if at < 0 {
			http.Error(w, printer.T("error.unknown_node"), http.StatusNotFound)
			return
		}
		if current.Nodes[at].Configured {
			http.Error(w, printer.T("error.configured_node"), http.StatusConflict)
			return
		}
		if r.Method == http.MethodGet {
			if err := forgetTemplate.Execute(w, forgetOf(printer, current, current.Nodes[at], lang)); err != nil {
				slog.Error("render the page", "error", err)
			}
			return
		}

		deleted, err := store.DeleteNode(ctx, name)
		switch {
		case err != nil:
			slog.Error("delete a node", "node", name, "error", err)
			http.Error(w, printer.T("error.delete_node"), http.StatusInternalServerError)
		case !deleted:
			http.Error(w, printer.T("error.unknown_node"), http.StatusNotFound)
		default:
			slog.Info("deleted a node and its history", "node", name)
			http.Redirect(w, r, debugLink(lang, nil), http.StatusSeeOther)
		}
	})
}

func forgetOf(printer *i18n.Printer, current state.State, node state.Node, lang string) forgetView {
	// Counted from the list: a node the file does not name counts none of its series as
	// waiting for a threshold, so its own counts do not add up to them.
	series := 0
	for _, subject := range current.Subjects {
		if subject.Node == node.Node && subject.Value != nil {
			series++
		}
	}
	return forgetView{
		shell:         still(printer, "forget.title", "", lang),
		Node:          node.Node,
		LastSeenLabel: printer.T("node.last_seen"),
		LastSeen:      printer.Time(node.LastSeen),
		Series:        fmt.Sprintf(printer.T("forget.series"), series),
		Warning:       printer.T("forget.warning"),
		Action:        forgetLink(node.Node, lang),
		DeleteLabel:   printer.T("forget.delete"),
		CancelLabel:   printer.T("forget.cancel"),
		CancelURL:     debugLink(lang, url.Values{"node": {node.Node}}),
	}
}

var errNotOneNode = errors.New("the address does not name one node")

// nodeOf reads the one node an address names. Anything else in it is refused rather than
// ignored: what this page does cannot be undone.
func nodeOf(query string) (string, error) {
	values, err := url.ParseQuery(query)
	if err != nil {
		return "", err
	}
	for key := range values {
		if key != "node" && key != "lang" {
			return "", errNotOneNode
		}
	}
	if len(values["node"]) != 1 || values.Get("node") == "" {
		return "", errNotOneNode
	}
	return values.Get("node"), nil
}

// forgetLink addresses the page that deletes a node.
func forgetLink(node, lang string) string {
	values := url.Values{"node": {node}}
	if lang != "" {
		values.Set("lang", lang)
	}
	return "/forget?" + values.Encode()
}
