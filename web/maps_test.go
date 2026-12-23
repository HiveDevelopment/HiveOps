package web

import (
	"bytes"
	"image/jpeg"
	"testing"
)

func TestBundledMapCatalogArtwork(t *testing.T) {
	seen := map[string]bool{}
	for id, v := range catalog {
		body, err := content.ReadFile("dist/map-gallery/" + v.Artwork)
		if err != nil {
			t.Fatalf("%s artwork missing: %v", id, err)
		}
		if _, err = jpeg.DecodeConfig(bytes.NewReader(body)); err != nil {
			t.Fatalf("%s invalid JPEG", id)
		}
		seen[v.Artwork] = true
	}
	if len(seen) != 62 {
		t.Fatal("unexpected supplied gallery size", len(seen))
	}
	for id, want := range map[string]string{"mp_boneyard": "Scrapyard", "mp_checkpoint": "Karachi", "mp_airport": "Terminal", "mp_subbase": "Sub Base"} {
		if v, ok := MapInfo(id); !ok || v.Name != want {
			t.Fatal(id, v)
		}
	}
}
