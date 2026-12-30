// Package names holds what the sensors say their metrics and families are called, and fills
// a metric's name with the labels of one series (docs/specs/metric-names.md).
package names

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/pravbeseda/monitor/internal/i18n"
)

// MaxLength is the longest name kept, in characters.
const MaxLength = 80

// Text is one name in each locale it was declared in.
type Text map[i18n.Locale]string

// Book is every name the hub has been told: metrics by id, families by the part of an id
// before its first dot, and the label each grouped family is grouped by
// (docs/specs/metric-names.md#groups).
type Book struct {
	Metrics  map[string]Text
	Families map[string]Text
	Groups   map[string]string
}

// In is the name in locale, in English when locale has none; false when neither was
// declared, and what it names is to be shown by its id.
func (t Text) In(locale i18n.Locale) (string, bool) {
	if name, ok := t[locale]; ok {
		return name, true
	}
	name, ok := t[i18n.English]
	return name, ok
}

// FamilyOf is the family of a metric id: the part before its first dot, or the whole id
// when it has none.
func FamilyOf(metric string) string {
	family, _, _ := strings.Cut(metric, ".")
	return family
}

// Bare is a metric's name with its references left out: what it says of every series.
func Bare(template string) string {
	bare, _ := Fill(template, nil, nil)
	return bare
}

// Family is the name of a family in locale, in English when locale has none, and its id
// when neither was declared.
func (b Book) Family(locale i18n.Locale, family string) string {
	if name, named := b.Families[family].In(locale); named {
		return name
	}
	return family
}

// Fill replaces each reference to a label — `{` + key + `}`, read left to right — with that
// label's value as quote renders it, and reports which labels it used. A reference to a
// label the series lacks is left out with one space beside it; any other character is
// literal, and a filled value is never read again.
func Fill(template string, labels map[string]string, quote func(string) string) (string, map[string]bool) {
	var out strings.Builder
	used := map[string]bool{}
	for rest := template; rest != ""; {
		open := strings.IndexByte(rest, '{')
		if open < 0 {
			out.WriteString(rest)
			break
		}
		out.WriteString(rest[:open])
		key, length := reference(rest[open:])
		if length == 0 {
			out.WriteByte('{')
			rest = rest[open+1:]
			continue
		}
		rest = rest[open+length:]
		value, ok := labels[key]
		if !ok {
			// The reference goes with one of the spaces around it, or the name keeps a gap.
			if out.Len() == 0 || strings.HasSuffix(out.String(), " ") {
				rest = strings.TrimPrefix(rest, " ")
			}
			continue
		}
		out.WriteString(quote(value))
		used[key] = true
	}
	return strings.TrimSpace(out.String()), used
}

// ValidKey reports whether key is a label key a name can refer to, no longer than a name.
func ValidKey(key string) bool {
	_, length := reference("{" + key + "}")
	return length == len(key)+2 && len(key) <= MaxLength
}

// reference reads `{key}` at the start of text and returns the key and the reference's
// length in bytes, or a length of zero when text does not start with one.
func reference(text string) (string, int) {
	end := strings.IndexByte(text, '}')
	if end < 2 {
		return "", 0
	}
	key := text[1:end]
	for _, r := range key {
		if r != '_' && (r < 'a' || r > 'z') && (r < '0' || r > '9') {
			return "", 0
		}
	}
	return key, end + 1
}

// Valid reports whether a declared name may be kept: a valid line of at most MaxLength
// characters.
func Valid(name string) bool { return ValidLine(name, MaxLength) }

// ValidLine reports whether text can be shown as one line of a page or a message: not white
// space alone, at most maxLength characters, and free of control, format and line-separating
// characters, which would let it break a message into lines or turn its text around.
func ValidLine(text string, maxLength int) bool {
	if strings.TrimSpace(text) == "" || !utf8.ValidString(text) || utf8.RuneCountInString(text) > maxLength {
		return false
	}
	return !strings.ContainsFunc(text, breaksALine)
}

// OneLine makes any text one ValidLine accepts, its length and emptiness apart: every run of
// white space and of the characters a line may not hold becomes one space.
func OneLine(text string) string {
	return strings.Join(strings.FieldsFunc(strings.ToValidUTF8(text, "\uFFFD"), func(r rune) bool {
		return unicode.IsSpace(r) || breaksALine(r)
	}), " ")
}

func breaksALine(r rune) bool {
	return unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp)
}
