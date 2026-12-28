package web

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"net/http"
	"regexp"
	"time"
)

//go:embed maps/catalog.json
var catalogJSON []byte

type MapDescriptor struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Artwork string `json:"artwork"`
}

var catalog = func() map[string]MapDescriptor {
	var entries []MapDescriptor
	if err := json.Unmarshal(catalogJSON, &entries); err != nil {
		panic("invalid embedded map catalog")
	}
	result := make(map[string]MapDescriptor, len(entries))
	validID := regexp.MustCompile(`^[a-z0-9_]{1,64}$`)
	validArt := regexp.MustCompile(`^[a-z0-9-]+\.jpg$`)
	for _, v := range entries {
		if !validID.MatchString(v.ID) || !validArt.MatchString(v.Artwork) || v.Name == "" {
			panic("invalid map catalog entry")
		}
		if _, exists := result[v.ID]; exists {
			panic("duplicate map catalog identifier")
		}
		result[v.ID] = v
	}
	return result
}()

func MapInfo(id string) (MapDescriptor, bool) { v, ok := catalog[id]; return v, ok }

// MapPicture is the bundled picture of a map, or nothing.
func MapPicture(id string) []byte {
	v, ok := MapInfo(id)
	if !ok {
		return nil
	}
	return File("map-gallery/" + v.Artwork)
}

func MapArtwork(w http.ResponseWriter, r *http.Request, id string) {
	v, ok := MapInfo(id)
	if !ok {
		http.NotFound(w, r)
		return
	}
	data, err := content.ReadFile("dist/map-gallery/" + v.Artwork)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	http.ServeContent(w, r, v.Artwork, time.Time{}, bytes.NewReader(data))
}

// WeaponIcon serves a bundled icon; name must already be a plain identifier.
func WeaponIcon(w http.ResponseWriter, r *http.Request, name string) {
	data, err := content.ReadFile("dist/weapon-icons/" + name + ".png")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	http.ServeContent(w, r, name+".png", time.Time{}, bytes.NewReader(data))
}
