package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sync"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/card"
	"github.com/HiveSoftware/HiveOps/internal/config"
	"github.com/HiveSoftware/HiveOps/internal/plugin"
	"github.com/HiveSoftware/HiveOps/internal/site"
	"github.com/HiveSoftware/HiveOps/web"
)

// siteTitle is what a browser tab, a search result and a preview call the website.
func siteTitle(v site.Settings) string {
	switch {
	case v.Title != "":
		return v.Title
	case v.Name != "":
		return v.Name
	}
	return "HiveOps"
}

// cards keeps the pictures that were asked for last, because one link is often read
// by several programs. Only one is drawn at a time, so visitors cannot keep the
// computer busy that the game servers may run on.
type cards struct {
	drawing chan struct{}
	mu      sync.Mutex
	kept    map[string][]byte
	order   []string
}

const keptCards = 40

func newCards() *cards { return &cards{drawing: make(chan struct{}, 1), kept: map[string][]byte{}} }

func (c *cards) find(key string) []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.kept[key]
}

func (c *cards) get(ctx context.Context, key string, v card.Card) ([]byte, error) {
	if data := c.find(key); data != nil {
		return data, nil
	}
	select {
	case c.drawing <- struct{}{}:
		defer func() { <-c.drawing }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if data := c.find(key); data != nil {
		return data, nil
	}
	data, err := card.Draw(v)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.kept[key] = data; len(c.order) == keptCards {
		delete(c.kept, c.order[0])
		c.order = c.order[1:]
	}
	c.order = append(c.order, key)
	return data, nil
}

// cardOf is the picture of a page, and a key that changes with anything on it. The map
// behind it is only read to draw it.
func (a *API) cardOf(v preview, draw bool) (card.Card, string) {
	settings := a.siteSettingsOrNone()
	c := card.Card{Site: siteTitle(settings), Kicker: v.kicker, Title: v.title, Text: v.text, Facts: v.facts, Rows: v.rows, Accent: settings.Colour(), Background: settings.Background()}
	home := v.title == ""
	if home {
		c.Site, c.Title = "", c.Site
	}
	var icon, logo site.Image
	if a.site != nil {
		icon, _ = a.site.Image("icon")
		logo, _ = a.site.Image("logo")
	}
	if settings.Name == "" && icon.Data == nil && logo.Data == nil {
		icon, logo = site.Image{Data: web.File("branding/hive-icon.png"), Version: "own"}, site.Image{Data: web.File("branding/hiveops-logo.png"), Version: "own"}
	}
	// A logo usually has the name in it, so it stands alone unless the title says more.
	picture := icon
	if logo.Data != nil && (home || settings.Title == "" || icon.Data == nil) {
		picture, c.LogoOnly = logo, settings.Title == ""
	}
	art := v.mapName
	if v.mapName != "" {
		if f, info := a.ownMapArt(v.mapName); f != nil {
			defer f.Close()
			art += fmt.Sprint(" ", info.Size(), info.ModTime().UnixNano())
			if draw {
				c.Picture, _ = io.ReadAll(io.LimitReader(f, info.Size()))
			}
		} else if draw {
			c.Picture = web.MapPicture(v.mapName)
		}
	}
	mapPicture := c.Picture
	c.Picture = nil
	described, _ := json.Marshal([]any{c, picture.Version, art, config.Version})
	sum := sha256.Sum256(described)
	c.Logo, c.Picture = picture.Data, mapPicture
	return c, hex.EncodeToString(sum[:8])
}

func (a *API) ownMapArt(name string) (*os.File, os.FileInfo) {
	if a.config.MapAssetsDir == "" {
		return nil, nil
	}
	return a.openAsset(mapArtNames(name))
}

func (a *API) cardURL(v preview) string {
	_, key := a.cardOf(v, false)
	return "/preview.jpg?" + url.Values{"page": {v.path}, "v": {key}}.Encode()
}

// previewImage draws the picture of a public page. The address only names the page:
// what is on the picture is read again, so it never shows more than the page does.
func (a *API) previewImage(w http.ResponseWriter, r *http.Request) {
	page, err := url.Parse(r.URL.Query().Get("page"))
	if err != nil || page.Scheme != "" || page.Host != "" || !web.IsPage(page.Path) {
		http.NotFound(w, r)
		return
	}
	asked := r.Clone(r.Context())
	asked.URL = page
	v := a.previewOf(asked)
	if v.hidden || v.missing || v.text == "" {
		http.NotFound(w, r)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
	defer cancel()
	c, key := a.cardOf(v, true)
	data, err := a.cards.get(ctx, key, c)
	if err != nil {
		w.Header().Set("Retry-After", "2")
		http.Error(w, "the picture is not ready", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "public, max-age=300")
	if r.URL.Query().Get("v") == key {
		w.Header().Set("Cache-Control", "public, max-age=86400")
	}
	_, _ = w.Write(data)
}

func pluginFacts(list []plugin.PreviewFact, most int) []card.Fact {
	facts := []card.Fact{}
	for _, v := range list[:min(len(list), most)] {
		facts = append(facts, card.Fact{Label: short(plainName(v.Label), 80), Value: short(plainName(v.Value), 40)})
	}
	return facts
}
