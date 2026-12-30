package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/pravbeseda/monitor/internal/evaluate"
	"github.com/pravbeseda/monitor/internal/i18n"
)

// telegramAPI is the Bot API root. The token goes in the path, which is why no error and
// no log line here ever prints a URL (ADR 0007 rule 4).
const telegramAPI = "https://api.telegram.org"

// telegramLimit is the most text one message may hold, in UTF-16 code units: Telegram
// counts that way, so a character outside the Basic Multilingual Plane weighs two.
const telegramLimit = 4096

// telegramTimeout bounds one send. The evaluator abandons a channel that outlasts its own
// deadline anyway; this is what keeps a socket from being held until then.
const telegramTimeout = 15 * time.Second

// Telegram sends one message per notification to the configured chat. Stage 2 only sends:
// long polling and inbound commands are worth building when there is history to show.
type Telegram struct {
	Token, ChatID string
	Locale        i18n.Locale
	// Client defaults to one bounded by telegramTimeout.
	Client *http.Client
	// API is the Bot API root, and defaults to Telegram's own.
	API string
}

var _ evaluate.Notifier = Telegram{}

// Notify renders the message in the configured locale and sends it.
func (t Telegram) Notify(ctx context.Context, m evaluate.Message) error {
	return t.send(ctx, Render(i18n.For(t.Locale), m))
}

// Digest sends the day's summary as one text, not one message per subject; send parts it
// when it is too long for one message.
func (t Telegram) Digest(ctx context.Context, _ time.Time, entries []evaluate.Message, unwatched int) error {
	return t.send(ctx, RenderDigest(i18n.For(t.Locale), entries, unwatched))
}

// send delivers text as one message, or, past what one may hold, as several in order. A
// part that fails fails the send, so the whole text is sent again later: a reader may see
// the first parts twice, which beats never seeing the rest.
func (t Telegram) send(ctx context.Context, text string) error {
	for _, part := range parts(text, telegramLimit) {
		if err := t.sendOne(ctx, part); err != nil {
			return err
		}
	}
	return nil
}

// parts cuts text into pieces of at most limit UTF-16 code units: whole lines while they fit,
// and a line longer than limit alone cut inside it, never inside a character.
func parts(text string, limit int) []string {
	var out, part []string
	size := 0
	for _, line := range strings.Split(text, "\n") {
		units := utf16Units(line)
		if len(part) > 0 && size+1+units > limit {
			out = append(out, strings.Join(part, "\n"))
			part, size = nil, 0
		}
		for units > limit {
			head, rest := cutUnits(line, limit)
			out = append(out, head)
			line, units = rest, utf16Units(rest)
		}
		if len(part) > 0 {
			size++
		}
		part = append(part, line)
		size += units
	}
	return append(out, strings.Join(part, "\n"))
}

// cutUnits splits text after the last whole character that keeps the head within limit
// UTF-16 code units.
func cutUnits(text string, limit int) (string, string) {
	units := 0
	for i, r := range text {
		units += utf16.RuneLen(r)
		if units > limit {
			return text[:i], text[i:]
		}
	}
	return text, ""
}

func utf16Units(text string) int {
	units := 0
	for _, r := range text {
		units += utf16.RuneLen(r)
	}
	return units
}

func (t Telegram) sendOne(ctx context.Context, text string) error {
	type preview struct {
		Disabled bool `json:"is_disabled"`
	}
	// No preview: a note may hold an address, and Telegram would fetch it (ADR 0063).
	body, err := json.Marshal(struct {
		ChatID  string  `json:"chat_id"`
		Text    string  `json:"text"`
		Preview preview `json:"link_preview_options"`
	}{ChatID: t.ChatID, Text: text, Preview: preview{Disabled: true}})
	if err != nil {
		return fmt.Errorf("encode a telegram message: %w", err)
	}

	endpoint := t.api() + "/bot" + t.Token + "/sendMessage"
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("build the telegram request: %w", withoutTheURL(err))
	}
	request.Header.Set("Content-Type", "application/json")

	response, err := t.client().Do(request)
	if err != nil {
		return fmt.Errorf("send to telegram: %w", withoutTheURL(err))
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("telegram refused the message: %s", response.Status)
	}
	return nil
}

func (t Telegram) api() string {
	if t.API != "" {
		return t.API
	}
	return telegramAPI
}

func (t Telegram) client() *http.Client {
	if t.Client != nil {
		return t.Client
	}
	return &http.Client{Timeout: telegramTimeout}
}

// withoutTheURL drops the address from an error. Both url.Parse, which the request builder
// runs, and the client's own Do wrap the URL into a *url.Error, and this URL carries the
// token in its path — while the cause underneath names only the host (ADR 0007 rule 4).
func withoutTheURL(err error) error {
	var wrapped *url.Error
	if errors.As(err, &wrapped) {
		return wrapped.Err
	}
	return err
}

// String keeps the bot's credentials out of a debug print of the channel.
func (t Telegram) String() string { return "telegram channel" }
