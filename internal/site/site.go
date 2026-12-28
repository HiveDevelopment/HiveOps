// Package site holds what an owner chooses for the whole website: its name and
// colours, what each role can see, and the few optional requests to the outside.
package site

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/lang"
	"github.com/HiveSoftware/HiveOps/internal/security"
)

var ErrSettings = errors.New("invalid website settings")

type settingsError string

func (e settingsError) Error() string { return string(e) }
func (e settingsError) Unwrap() error { return ErrSettings }

type Link struct {
	Title string `json:"title"`
	URL   string `json:"url"`
}

type Settings struct {
	Name        string `json:"name"`  // empty keeps the HiveOps logo
	Title       string `json:"title"` // for browser tabs, search results and previews; empty uses the name
	Tagline     string `json:"tagline"`
	Description string `json:"description"`
	Links       []Link `json:"links"`
	About       bool   `json:"about"`
	ShowRules   bool   `json:"show_rules"`
	PublicStaff bool   `json:"public_staff"`

	Preset    string `json:"preset"`
	Accent    string `json:"accent"` // empty for the preset's own colour
	Mode      string `json:"mode"`   // what a new visitor sees
	LockTheme bool   `json:"lock_theme"`
	Festive   string `json:"festive"` // empty for none, "auto" or a season

	Language     string `json:"language"`
	GameLanguage string `json:"game_language"`

	RequireTwoFactor bool            `json:"require_two_factor"`
	Roles            security.Policy `json:"roles"`
	HideBots         bool            `json:"hide_bots"`

	Banners          bool   `json:"banners"`
	Pictures         bool   `json:"pictures"`
	UpdateCheck      bool   `json:"update_check"`
	UpdateRepository string `json:"update_repository"`
}

// Everything that shows more, asks more or leaves this computer starts off.
func defaults() Settings {
	return Settings{Links: []Link{}, ShowRules: true, Preset: "hive", Mode: "dark", Language: "en", GameLanguage: "en", Roles: security.Policy{}, UpdateRepository: "HiveSoftware/HiveOps"}
}

// Presets match the colour sets in web/src/style.css.
var Presets = []string{"hive", "midnight", "forest", "crimson", "violet"}

// Colour is the main colour of the website, for places outside its own pages.
func (v Settings) Colour() string {
	if v.Accent != "" {
		return v.Accent
	}
	return map[string]string{"midnight": "#6ea8ff", "forest": "#66cf95", "crimson": "#ff8088", "violet": "#bd9bff", "hive": "#ff9f24"}[v.Preset]
}

// Background is the dark background of the chosen theme.
func (v Settings) Background() string {
	return map[string]string{"midnight": "#080c14", "forest": "#090f0c", "crimson": "#110a0b", "violet": "#0d0a13", "hive": "#0b0d0f"}[v.Preset]
}

var (
	accentPattern     = regexp.MustCompile(`^#[0-9a-f]{6}$`)
	repositoryPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,38}/[A-Za-z0-9_.-]{1,100}$`)
)

func text(value *string, what string, limit int, lines bool) error {
	*value = strings.TrimSpace(strings.ReplaceAll(*value, "\r\n", "\n"))
	if !utf8.ValidString(*value) || utf8.RuneCountInString(*value) > limit || strings.ContainsFunc(*value, func(r rune) bool { return unicode.IsControl(r) && !(lines && r == '\n') }) {
		return settingsError("the " + what + " is too long or holds characters that are not allowed")
	}
	return nil
}

func check(v Settings) (Settings, error) {
	for _, field := range []struct {
		value *string
		what  string
		limit int
		lines bool
	}{{&v.Name, "name", 40, false}, {&v.Title, "title", 80, false}, {&v.Tagline, "tagline", 120, false}, {&v.Description, "description", 4000, true}} {
		if err := text(field.value, field.what, field.limit, field.lines); err != nil {
			return v, err
		}
	}
	if len(v.Links) > 12 {
		return v, settingsError("use at most 12 links")
	}
	links := []Link{}
	for _, link := range v.Links {
		if err := text(&link.Title, "link title", 40, false); err != nil {
			return v, err
		}
		link.URL = strings.TrimSpace(link.URL)
		u, err := url.Parse(link.URL)
		if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || len(link.URL) > 300 || link.Title == "" {
			return v, settingsError("each link needs a title and an address that starts with https://")
		}
		links = append(links, link)
	}
	v.Links = links
	v.Accent = strings.ToLower(strings.TrimSpace(v.Accent))
	if v.Accent != "" && !accentPattern.MatchString(v.Accent) || !slices.Contains(Presets, v.Preset) || v.Mode != "dark" && v.Mode != "light" {
		return v, settingsError("choose a listed theme, dark or light, and a colour such as #3b82f6")
	}
	if !festiveKnown(v.Festive) {
		return v, settingsError("choose a listed festive look")
	}
	if !lang.Known(v.Language) || !lang.Known(v.GameLanguage) {
		return v, settingsError("choose a listed language")
	}
	v.UpdateRepository = strings.TrimSpace(v.UpdateRepository)
	if !repositoryPattern.MatchString(v.UpdateRepository) {
		return v, settingsError("the update source is a GitHub repository such as owner/name")
	}
	// Keep only real changes, so a later default can still reach other roles.
	roles := security.Policy{}
	for role, changes := range v.Roles {
		if !slices.Contains(security.Roles, role) {
			return v, settingsError("only viewer, moderator and admin can be adjusted")
		}
		for permission, on := range changes {
			choice, ok := security.FindChoice(permission)
			if !ok || on && !slices.Contains(choice.Ceiling, role) {
				return v, settingsError("the " + role + " role cannot be given " + permission)
			}
			if on != slices.Contains(choice.Default, role) {
				if roles[role] == nil {
					roles[role] = map[string]bool{}
				}
				roles[role][permission] = on
			}
		}
	}
	v.Roles = roles
	return v, nil
}

type Service struct {
	store   *database.Store
	log     *slog.Logger
	version string
	current atomic.Pointer[Settings]
	images  atomic.Pointer[map[string]Image]
	saving  sync.Mutex
	wake    chan struct{}

	client   *http.Client
	pictures pictures
	updates  updates
}

func New(ctx context.Context, store *database.Store, version string, log *slog.Logger) (*Service, error) {
	s := &Service{store: store, log: log, version: version, wake: make(chan struct{}, 1), client: outsideClient()}
	s.pictures.address, s.updates.address = "https://gravatar.com/avatar/", "https://api.github.com/repos/"
	s.pictures.slots = make(chan struct{}, 4)
	payload, err := store.SiteSettings(ctx)
	if err != nil {
		return nil, errors.New("cannot read website settings")
	}
	v := defaults()
	if payload != "" {
		if err = json.Unmarshal([]byte(payload), &v); err != nil {
			return nil, errors.New("stored website settings are unreadable")
		}
	}
	if v, err = check(v); err != nil {
		return nil, errors.New("stored website settings are not valid")
	}
	if err = s.loadImages(ctx); err != nil {
		return nil, errors.New("cannot read the website logo")
	}
	s.apply(v)
	return s, nil
}

func (s *Service) apply(v Settings) {
	s.store.SetRules(database.Rules{Policy: v.Roles, HideBots: v.HideBots})
	lang.SetGame(v.GameLanguage)
	s.current.Store(&v)
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *Service) Settings() Settings { return *s.current.Load() }

// Save validates and stores a complete replacement, then applies it at once.
func (s *Service) Save(ctx context.Context, actor string, v Settings) error {
	s.saving.Lock()
	defer s.saving.Unlock()
	v, err := check(v)
	if err != nil {
		return err
	}
	payload, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if err = s.store.SaveSiteSettings(ctx, actor, string(payload)); err != nil {
		return err
	}
	s.apply(v)
	return nil
}

// Run checks for updates once a day while the owner wants that.
func (s *Service) Run(ctx context.Context) {
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.wake:
		case <-timer.C:
		}
		if s.Settings().UpdateCheck && s.updates.due(s.Settings().UpdateRepository, time.Now()) {
			s.CheckUpdate(ctx)
		}
		timer.Reset(time.Hour)
	}
}
