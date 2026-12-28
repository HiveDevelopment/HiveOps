package httpapi

import (
	"github.com/HiveSoftware/HiveOps/web"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var safeMapName = regexp.MustCompile(`^[a-z0-9_]{1,64}$`)

func (a *API) publicMapArt(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("map")
	if !safeMapName.MatchString(name) {
		http.NotFound(w, r)
		return
	}
	if a.config.MapAssetsDir != "" && a.configuredMapArt(w, r, name) {
		return
	}
	web.MapArtwork(w, r, name)
}

// weaponArt prefers a picture the owner put into the map folder over the bundled icon.
func (a *API) weaponArt(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("weapon")
	if !safeMapName.MatchString(name) {
		http.NotFound(w, r)
		return
	}
	if a.config.MapAssetsDir != "" && a.mapAsset(w, r, []string{"weapon_" + name + ".png", "weapon_" + name + ".webp", "weapon_" + name + ".jpg"}) {
		return
	}
	web.WeaponIcon(w, r, name)
}
func (a *API) configuredMapArt(w http.ResponseWriter, r *http.Request, name string) bool {
	return a.mapAsset(w, r, mapArtNames(name))
}

func mapArtNames(name string) []string {
	candidates := []string{"art_" + name + ".jpg", name + ".jpg", name + ".png", name + ".webp"}
	if info, ok := web.MapInfo(name); ok {
		candidates = append(candidates, info.Artwork)
	}
	return candidates
}

// mapAsset serves the first of these files from the owner's own map folder.
func (a *API) mapAsset(w http.ResponseWriter, r *http.Request, candidates []string) bool {
	f, info := a.openAsset(candidates)
	if f == nil {
		return false
	}
	defer f.Close()
	mime := "image/jpeg"
	switch filepath.Ext(f.Name()) {
	case ".png":
		mime = "image/png"
	case ".webp":
		mime = "image/webp"
	}
	w.Header().Set("Content-Type", mime)
	http.ServeContent(w, r, info.Name(), info.ModTime(), f)
	return true
}

func (a *API) openAsset(candidates []string) (*os.File, os.FileInfo) {
	root, err := filepath.EvalSymlinks(a.config.MapAssetsDir)
	if err != nil {
		return nil, nil
	}
	root, err = filepath.Abs(root)
	if err != nil {
		return nil, nil
	}
	for _, candidate := range candidates {
		path, err := filepath.EvalSymlinks(filepath.Join(root, candidate))
		if err != nil {
			continue
		}
		relative, err := filepath.Rel(root, path)
		if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) || filepath.IsAbs(relative) {
			continue
		}
		f, err := os.Open(path)
		if err != nil {
			continue
		}
		info, err := f.Stat()
		if err != nil || !info.Mode().IsRegular() || info.Size() > 8*1024*1024 {
			f.Close()
			continue
		}
		return f, info
	}
	return nil, nil
}
