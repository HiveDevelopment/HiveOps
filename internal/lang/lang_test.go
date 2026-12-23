package lang

import (
	"regexp"
	"slices"
	"testing"
	"time"
)

func TestTranslationsAreCompleteAndSafe(t *testing.T) {
	holes := regexp.MustCompile(`%[a-z]`)
	for _, code := range Codes[1:] {
		for english := range messages["de"] {
			text, ok := messages[code][english]
			if !ok || !slices.Equal(holes.FindAllString(english, -1), holes.FindAllString(text, -1)) {
				t.Errorf("%s: %q -> %q", code, english, text)
			}
			for _, r := range text {
				if r < ' ' || r > '~' || r == ';' || r == '"' {
					t.Errorf("%s uses %q in %q", code, r, text)
				}
			}
		}
		if len(messages[code]) != len(messages["de"]) {
			t.Error("extra texts in", code)
		}
	}
	defer SetGame("en")
	for code, want := range map[string]string{"de": "Du wurdest gekickt. Grund: 5%", "xx": "You were kicked. Reason: 5%", "en": "You were kicked. Reason: 5%"} {
		SetGame(code)
		if got := T("You were kicked. Reason: %s", "5%"); got != want {
			t.Error(got)
		}
	}
	for d, want := range map[time.Duration]string{0: "1 minute", time.Minute + 1: "2 minutes", 2 * time.Hour: "2 hours", 49 * time.Hour: "3 days"} {
		if got := Length("en", d); got != want {
			t.Error(d, got)
		}
	}
	if got := Length("fr", 48*time.Hour); got != "2 jours" {
		t.Error(got)
	}
}
