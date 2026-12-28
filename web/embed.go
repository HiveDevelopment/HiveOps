package web

import (
	"embed"
	"io/fs"
	"net/http"
	"regexp"
	"strings"
)

//go:embed all:dist
var content embed.FS

// File is one file of the website, or nothing.
func File(name string) []byte {
	data, _ := content.ReadFile("dist/" + name)
	return data
}

func Handler() http.Handler {
	sub, err := fs.Sub(content, "dist")
	if err != nil {
		panic(err)
	}
	return http.FileServer(http.FS(sub))
}

// Keep these the same as in web/src/address.ts.
var page = regexp.MustCompile(`^/(?:(?:servers|players|leaderboard|commands|about|live|login|admin)(?:/[^.]*)?)?$`)

// IsPage reports whether the browser draws this address itself, from the index.
// Anything else is a file, or does not exist.
func IsPage(path string) bool { return len(path) <= 512 && page.MatchString(path) }

// Index is the document every page starts from. Its parts are where a page puts
// its language, and its own title and description.
var Index = func() (v struct{ Before, Head, After string }) {
	data, err := content.ReadFile("dist/index.html")
	if err != nil {
		panic(err)
	}
	head, rest, ok := strings.Cut(string(data), "<title>")
	_, after, closed := strings.Cut(rest, "</title>")
	before, head, language := strings.Cut(head, `<html lang="en">`)
	if !ok || !closed || !language {
		panic("the website has no title or language to replace")
	}
	v.Before, v.Head, v.After = before, head, after
	return v
}()
