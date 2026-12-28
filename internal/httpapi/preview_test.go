package httpapi

import (
	"html"
	"image/jpeg"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/HiveSoftware/HiveOps/internal/config"
	"github.com/HiveSoftware/HiveOps/internal/identity"
	"github.com/HiveSoftware/HiveOps/internal/site"
)

func (f *siteFixture) open(t *testing.T, path string, want int) string {
	t.Helper()
	r := httptest.NewRequest("GET", path, nil)
	r.Host = "stats.example.com"
	r.Header.Set("X-Forwarded-Proto", "https")
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, r)
	if w.Code != want {
		t.Fatalf("%s: status %d, want %d", path, w.Code, want)
	}
	return w.Body.String()
}

func TestPagesOpenDirectly(t *testing.T) {
	f := newSiteFixture(t, func(c *config.Config) { c.PublicWeb = true })
	script := regexp.MustCompile(`src="/assets/index-[^"]+\.js"`)
	for _, path := range []string{"/", "/servers", "/servers?server=nope", "/players", "/players/", "/leaderboard", "/leaderboard/match/12", "/commands", "/about", "/login", "/admin", "/admin/servers/a/edit"} {
		if body := f.open(t, path, 200); !script.MatchString(body) || strings.Count(body, "<title>") != 1 {
			t.Fatal(path, body)
		}
	}
	for _, path := range []string{"/nope", "/administrator", "/assets/nope.js", "/leaderboard/nope.js", "/api/nope", "/favicon.ico", "/live/nope", "/live/", "/servers/nope", "/servers/a", "/players/nope", "/players/" + strings.Repeat("a", 64)} {
		f.open(t, path, 404)
	}
	for path, hidden := range map[string]bool{"/admin/players": true, "/login": true, "/players?q=x": true, "/players?page=2": false, "/leaderboard": false} {
		if body := f.open(t, path, 200); strings.Contains(body, "noindex") != hidden {
			t.Fatal(path, body)
		}
	}
	if body := f.open(t, "/admin/players", 200); strings.Contains(body, "og:") {
		t.Fatal("a staff page has a preview", body)
	}
}

func TestPreviewsUseTheNameOfTheSite(t *testing.T) {
	f := newSiteFixture(t, func(c *config.Config) { c.PublicWeb = true })
	v := f.site.Settings()
	v.Name, v.Tagline, v.Accent, v.Language, v.Description = `Bee "&" <Co>`, "Come and play", "#123456", "de", "private until shown"
	save := func(v site.Settings) {
		t.Helper()
		if err := f.site.Save(t.Context(), "owner", v); err != nil {
			t.Fatal(err)
		}
	}
	save(v)
	has := func(path string, parts ...string) {
		t.Helper()
		body := f.open(t, path, 200)
		for _, part := range parts {
			if !strings.Contains(body, part) {
				t.Fatalf("%s misses %s: %s", path, part, body)
			}
		}
		if strings.Contains(body, "<Co>") || strings.Contains(body, "HiveOps") {
			t.Fatal(path, body)
		}
	}
	name := "Bee &#34;&amp;&#34; &lt;Co&gt;"
	has("/", `<html lang="de">`, `property="og:title" content="`+name+`"`, `property="og:description" content="Come and play"`, `content="#123456"`, `rel="canonical" href="https://stats.example.com/"`)
	has("/leaderboard", "<title>Bestenliste · "+name+"</title>", `property="og:site_name" content="`+name+`"`, `property="og:url" content="https://stats.example.com/leaderboard"`)
	has("/players?page=3", `href="https://stats.example.com/players?page=3"`)
	if strings.Contains(f.open(t, "/about", 200), "private until shown") {
		t.Fatal("the text of a hidden page is shown")
	}
	v.About = true
	save(v)
	has("/about", "private until shown")
	if body := f.open(t, "/sitemap.xml", 200); !strings.Contains(body, "<loc>https://stats.example.com/about</loc>") || strings.Contains(body, "admin") {
		t.Fatal(body)
	}
	if body := f.open(t, "/robots.txt", 200); !strings.Contains(body, "Sitemap: https://stats.example.com/sitemap.xml") {
		t.Fatal(body)
	}
}

func TestClosedWebsiteTellsNothing(t *testing.T) {
	f := newSiteFixture(t, func(c *config.Config) { c.PublicWeb = false })
	for _, path := range []string{"/", "/leaderboard", "/players/" + strings.Repeat("a", 64)} {
		if body := f.open(t, path, 200); !strings.Contains(body, "noindex") || strings.Contains(body, "og:") {
			t.Fatal(path, body)
		}
	}
	f.open(t, "/sitemap.xml", 404)
	if body := f.open(t, "/robots.txt", 200); !strings.Contains(body, "Disallow: /\n") {
		t.Fatal(body)
	}
}

func TestPreviewsShowOnlyWhatIsPublished(t *testing.T) {
	f := newSiteFixture(t, func(c *config.Config) { c.PublicWeb = true })
	player := "/players/" + identity.ID("iw4x", "abc12345")
	f.open(t, player, 404)
	f.exec(`INSERT INTO server_publication(server_id,published,chat,roster,profiles,join_link) VALUES ('b',1,0,0,1,0)`)
	if body := f.open(t, player, 200); !strings.Contains(body, `property="og:title" content="Alice on b"`) || !strings.Contains(body, `content="profile"`) {
		t.Fatal(body)
	}
	f.exec(`UPDATE game_servers SET name='^1Server^: b' WHERE id='b'`)
	if body := f.open(t, "/servers?server=b", 200); !strings.Contains(body, `property="og:title" content="Server b"`) {
		t.Fatal(body)
	}
	if body := f.open(t, "/servers?server=a", 200); strings.Contains(body, "Server a") {
		t.Fatal("a private server is named", body)
	}
	for _, path := range []string{"/servers/b", "/servers/b/activity", "/live/b"} {
		if body := f.open(t, path, 200); !strings.Contains(body, `property="og:title" content="Server b"`) || !strings.Contains(body, `rel="canonical" href="https://stats.example.com/servers/b"`) {
			t.Fatal(path, body)
		}
	}
	if body := f.open(t, "/servers/a", 404); strings.Contains(body, "Server a") {
		t.Fatal("a private server is named", body)
	}
	if body := f.open(t, "/sitemap.xml", 200); !strings.Contains(body, "/servers/b</loc>") || strings.Contains(body, "/servers/a</loc>") {
		t.Fatal(body)
	}
	f.exec(`UPDATE server_publication SET profiles=0`)
	if body := f.open(t, player, 404); strings.Contains(body, "Alice") {
		t.Fatal("a private player is named", body)
	}
}

var pictureAddress = regexp.MustCompile(`property="og:image" content="https://stats\.example\.com(/preview\.jpg[^"]+)"`)

func (f *siteFixture) picture(t *testing.T, page string) string {
	t.Helper()
	found := pictureAddress.FindStringSubmatch(f.open(t, page, 200))
	if found == nil {
		t.Fatal(page, "has no picture")
	}
	address := html.UnescapeString(found[1])
	c, err := jpeg.DecodeConfig(strings.NewReader(f.open(t, address, 200)))
	if err != nil || c.Width != 1200 || c.Height != 630 {
		t.Fatal(page, c, err)
	}
	return address
}

func TestSiteTitle(t *testing.T) {
	f := newSiteFixture(t, func(c *config.Config) { c.PublicWeb = true })
	before := f.picture(t, "/leaderboard")
	v := f.site.Settings()
	v.Name, v.Title = "Bees", "Bee Stats | HiveOps"
	if err := f.site.Save(t.Context(), "owner", v); err != nil {
		t.Fatal(err)
	}
	for path, part := range map[string]string{"/": "<title>Bee Stats | HiveOps</title>", "/leaderboard": "<title>Leaderboard · Bee Stats | HiveOps</title>", "/players": `property="og:site_name" content="Bee Stats | HiveOps"`, "/about": `name="application-name" content="Bees"`} {
		if body := f.open(t, path, 200); !strings.Contains(body, part) {
			t.Fatal(path, body)
		}
	}
	if f.picture(t, "/leaderboard") == before {
		t.Fatal("the picture keeps its address with another title")
	}
	v.Title = strings.Repeat("x", 81)
	if f.site.Save(t.Context(), "owner", v) == nil {
		t.Fatal("a very long title is saved")
	}
}

func TestPreviewPicturesShowOnlyWhatIsPublished(t *testing.T) {
	f := newSiteFixture(t, func(c *config.Config) { c.PublicWeb = true })
	player := "/players/" + identity.ID("iw4x", "abc12345")
	f.exec(`INSERT INTO server_publication(server_id,published,chat,roster,profiles,join_link) VALUES ('b',1,0,0,1,0)`)
	for _, page := range []string{"/", "/servers", "/servers/b", "/live/b", "/players?page=2", player, "/commands"} {
		f.picture(t, page)
	}
	address := f.picture(t, player)
	f.exec(`UPDATE server_publication SET profiles=0`)
	f.open(t, address, 404)
	for _, page := range []string{"", "/admin", "/login", "/nope", "/servers/a", "/players?q=x", "//evil.example/", "https://evil.example/players", "/api/public", "%zz"} {
		f.open(t, "/preview.jpg?page="+url.QueryEscape(page), 404)
	}
	closed := newSiteFixture(t, func(c *config.Config) { c.PublicWeb = false })
	closed.open(t, "/preview.jpg?page=/", 404)
}
