package site

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"strings"
	"unicode"
)

// Banner is one published server as other websites may show it.
type Banner struct {
	Name, Game, Status, Map, Mode string
	Players                       string // "5 / 18", or empty when unknown
	Online                        bool
	Accent                        string
}

func fit(text string, limit int) string {
	text = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(text, ""))
	if runes := []rune(text); len(runes) > limit {
		text = strings.TrimSpace(string(runes[:limit-1])) + "…"
	}
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(text))
	return b.String()
}

// SVG draws the banner without scripts, links or outside resources.
func (v Banner) SVG() []byte {
	if !accentPattern.MatchString(v.Accent) {
		v.Accent = "#ff8a00"
	}
	dot := "#8b8b93"
	if v.Online {
		dot = "#3fbf6f"
	}
	details := []string{}
	for _, part := range []string{v.Status, v.Map, v.Mode} {
		if part != "" {
			details = append(details, part)
		}
	}
	var b bytes.Buffer
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" width="468" height="72" viewBox="0 0 468 72" role="img" aria-label="%s: %s" font-family="Segoe UI,Helvetica,Arial,sans-serif">`, fit(v.Name, 60), fit(strings.Join(details, ", "), 90))
	fmt.Fprintf(&b, `<rect width="468" height="72" rx="8" fill="#15161a"/><rect width="5" height="72" rx="2" fill="%s"/><circle cx="26" cy="27" r="5" fill="%s"/>`, v.Accent, dot)
	fmt.Fprintf(&b, `<text x="40" y="32" font-size="16" font-weight="600" fill="#f4f4f6">%s</text>`, fit(v.Name, 34))
	fmt.Fprintf(&b, `<text x="40" y="53" font-size="12" fill="#b3b4bd">%s</text>`, fit(strings.Join(details, "  ·  "), 52))
	if v.Players != "" {
		fmt.Fprintf(&b, `<text x="452" y="32" font-size="18" font-weight="600" text-anchor="end" fill="#f4f4f6">%s</text><text x="452" y="53" font-size="11" text-anchor="end" fill="#b3b4bd">%s</text>`, fit(v.Players, 12), fit(v.Game, 12))
	}
	b.WriteString(`</svg>`)
	return b.Bytes()
}
