package card

import (
	"bytes"
	"image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Set HIVEOPS_CARD_FOLDER to look at the pictures.
func TestDraw(t *testing.T) {
	read := func(path string) []byte {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	rust, icon, full := read("../../web/dist/map-gallery/rust.jpg"), read("../../web/dist/branding/hive-icon.png"), read("../../web/dist/branding/hiveops-logo.png")
	rows := []Fact{{"Alice", "1840"}, {"Боб Ωmega 日本", "1702"}, {strings.Repeat("Very long name ", 9), "1655"}}
	facts := []Fact{{"Rank", "#4"}, {"Score", "1840"}, {"Kills", "12345"}, {"K/D", "2.31"}}
	for name, v := range map[string]Card{
		"site":     {Title: "ARN Stats | HiveOps", Text: "Jump into a game, follow the conversation and see how the community is playing.", Logo: full, LogoOnly: true},
		"board":    {Site: "ARN Stats | HiveOps", Kicker: "Season 2", Title: "Best players", Rows: rows, Logo: icon},
		"player":   {Site: "ARN Stats | HiveOps", Kicker: "Gold", Title: "Alice", Facts: facts, Logo: icon, Accent: "#6ea8ff", Background: "#080c14"},
		"match":    {Site: "ARN Stats | HiveOps", Kicker: "Best Maps 3", Title: "Match · Rust", Rows: rows, Logo: icon, Picture: rust},
		"server":   {Site: "ARN Stats | HiveOps", Kicker: "Game servers", Title: "ARN | Best Maps 3 | 24/7 the most popular maps and more", Text: "The current match, players and latest activity.", Picture: rust, Accent: "#101010"},
		"empty":    {},
		"damaged":  {Title: "\x00\xff" + strings.Repeat("x", 5000), Logo: []byte("no"), Picture: []byte("no"), Accent: "red", Rows: []Fact{{}}},
		"two long": {Title: strings.Repeat("word ", 60), Kicker: strings.Repeat("k", 300), Text: strings.Repeat("text ", 200), Site: strings.Repeat("s", 300)},
	} {
		data, err := Draw(v)
		if err != nil {
			t.Fatal(name, err)
		}
		if c, err := jpeg.DecodeConfig(bytes.NewReader(data)); err != nil || c.Width != Width || c.Height != Height || len(data) > 600<<10 {
			t.Fatal(name, c, len(data), err)
		}
		if folder := os.Getenv("HIVEOPS_CARD_FOLDER"); folder != "" {
			if err := os.WriteFile(filepath.Join(folder, name+".jpg"), data, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func BenchmarkDraw(b *testing.B) {
	rust, err := os.ReadFile("../../web/dist/map-gallery/rust.jpg")
	if err != nil {
		b.Fatal(err)
	}
	for b.Loop() {
		_, _ = Draw(Card{Title: "Match", Picture: rust, Rows: []Fact{{"Alice", "1"}}})
	}
}
