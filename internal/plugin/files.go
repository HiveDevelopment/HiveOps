package plugin

import (
	"archive/zip"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/config"
	"github.com/HiveSoftware/HiveOps/internal/database"
)

// API counts the ways HiveOps and plugin programs talk. A plugin must be made for
// this one and for the same database schema, because it reads HiveOps' tables.
const API = 1

const (
	folderName   = "plugins"
	mostFiles    = 50
	mostArchive  = 512 << 20
	mostProgram  = 256 << 20
	mostWeb      = 64 << 20
	mostManifest = 1 << 20
)

// Manifest is plugin.json, which a plugin file starts with.
type Manifest struct {
	ID      string  `json:"id"`
	Name    string  `json:"name"`
	Version string  `json:"version"`
	Author  string  `json:"author"`
	Text    string  `json:"text"`
	Fields  []Field `json:"fields"`
	API     int     `json:"api"`
	Schema  int     `json:"schema"`
	HiveOps string  `json:"hiveops"` // the version it was made for
	// Programs has a path in the file for each system, such as "linux/amd64".
	Programs map[string]string `json:"programs"`
}

// Describe is the manifest of a plugin that is built with this HiveOps.
func Describe(d Definition, programs map[string]string) Manifest {
	return Manifest{d.ID, d.Name, d.Version, d.Author, d.Text, d.Fields, API, database.CurrentSchemaVersion, config.Version, programs}
}

// FileState is a plugin file that does not run, and why.
type FileState struct {
	File    string `json:"file"`
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version string `json:"version"`
	Author  string `json:"author"`
	Text    string `json:"text"`
	SHA256  string `json:"sha256"`
	Update  bool   `json:"update"`  // an owner approved another file of this plugin
	Problem string `json:"problem"` // it cannot be used at all
}

type asset struct {
	data []byte
	kind string
}
type found struct {
	size     int64
	changed  time.Time
	name     string // in the folder
	hash     string
	manifest Manifest
	problem  string
}
type files struct {
	config config.Config
	folder string
	log    *slog.Logger

	mu    sync.Mutex
	known map[string]found // by file name, so that nothing is read twice
	pages map[string]map[string]asset
	used  map[string]string // hash of the running file, by plugin
}

func newFiles(c config.Config, log *slog.Logger) *files {
	f := &files{config: c, folder: filepath.Join(c.DataDir, folderName), log: log, known: map[string]found{}, pages: map[string]map[string]asset{}, used: map[string]string{}}
	if err := os.MkdirAll(f.folder, 0o700); err != nil {
		log.Warn("the plugins folder cannot be created")
	}
	return f
}

var (
	pluginID = regexp.MustCompile(`^[a-z][a-z0-9-]{0,39}$`)
	filePath = regexp.MustCompile(`^(plugin\.json|(bin|web)/[A-Za-z0-9_][A-Za-z0-9._/-]*)$`)
)

var webTypes = map[string]string{".js": "text/javascript; charset=utf-8", ".css": "text/css; charset=utf-8", ".webp": "image/webp", ".png": "image/png", ".jpg": "image/jpeg", ".woff2": "font/woff2", ".json": "application/json"}

// look lists the plugin files in the folder. Nothing in them is run.
func (f *files) look() []found {
	entries, err := os.ReadDir(f.folder)
	if err != nil {
		return nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	list, known := []found{}, map[string]found{}
	for _, e := range entries {
		if !strings.HasSuffix(strings.ToLower(e.Name()), ".zip") || !e.Type().IsRegular() || len(list) >= mostFiles {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		v, ok := f.known[e.Name()]
		if !ok || v.size != info.Size() || !v.changed.Equal(info.ModTime()) {
			v = f.examine(e.Name())
			v.size, v.changed = info.Size(), info.ModTime()
		}
		known[e.Name()] = v
		list = append(list, v)
	}
	f.known = known
	return list
}

// archive is an opened plugin file. Everything is read from the one that was hashed.
type archive struct {
	file *os.File
	*zip.Reader
	hash string
}

func (f *files) open(name string) (*archive, error) {
	file, err := os.Open(filepath.Join(f.folder, name))
	if err != nil {
		return nil, errors.New("the file cannot be opened")
	}
	hash := sha256.New()
	n, err := io.Copy(hash, io.LimitReader(file, mostArchive+1))
	if err == nil && n > mostArchive {
		err = errors.New("too large")
	}
	var z *zip.Reader
	if err == nil {
		z, err = zip.NewReader(file, n)
	}
	if err != nil {
		file.Close()
		return nil, errors.New("this is not a complete zip file")
	}
	return &archive{file, z, hex.EncodeToString(hash.Sum(nil))}, nil
}

func (a *archive) read(name string, most int64) ([]byte, error) {
	for _, v := range a.File {
		if v.Name != name {
			continue
		}
		r, err := v.Open()
		if err != nil {
			return nil, err
		}
		defer r.Close()
		data, err := io.ReadAll(io.LimitReader(r, most+1))
		if err == nil && int64(len(data)) > most {
			err = errors.New("a part of the plugin file is too large")
		}
		return data, err
	}
	return nil, errors.New("a part of the plugin file is missing")
}

func (f *files) examine(name string) found {
	v := found{name: name}
	a, err := f.open(name)
	if err != nil {
		v.problem = "This is not a complete plugin file."
		return v
	}
	defer a.file.Close()
	v.hash = a.hash
	raw, err := a.read("plugin.json", mostManifest)
	m := &v.manifest
	if err != nil || json.Unmarshal(raw, m) != nil || !pluginID.MatchString(m.ID) || m.Name == "" || len(m.Name) > 80 || len(m.Version) > 40 || len(m.Author) > 80 || len(m.Text) > 2000 {
		v.manifest, v.problem = Manifest{}, "This is not a plugin for HiveOps."
		return v
	}
	seen := map[string]bool{}
	for _, part := range a.File {
		if strings.HasSuffix(part.Name, "/") {
			continue
		}
		if !filePath.MatchString(part.Name) || path.Clean(part.Name) != part.Name || seen[part.Name] {
			v.problem = "This plugin file has something in it that does not belong there."
			return v
		}
		seen[part.Name] = true
	}
	system := runtime.GOOS + "/" + runtime.GOARCH
	switch _, err := check(m.Fields, nil); {
	case m.API != API || m.Schema != database.CurrentSchemaVersion:
		v.problem = "This file was made for HiveOps " + cmp.Or(m.HiveOps, "of an unknown version") + ", and this is " + config.Version + " with other inner workings. Get the file that goes with this version."
	case m.Programs[system] == "" || !seen[m.Programs[system]]:
		v.problem = "This plugin does not run on this system (" + system + ")."
	case err != nil:
		v.problem = "The settings of this plugin are not described correctly."
	}
	return v
}

// install unpacks the program of an approved file into a folder of its own.
func (f *files) install(v found) (program string, err error) {
	a, err := f.open(v.name)
	if err != nil {
		return "", err
	}
	defer a.file.Close()
	if a.hash != v.hash {
		return "", errors.New("the plugin file changed")
	}
	data, err := a.read(v.manifest.Programs[runtime.GOOS+"/"+runtime.GOARCH], mostProgram)
	if err != nil {
		return "", err
	}
	web, total := map[string]asset{}, 0
	for _, part := range a.File {
		name, ok := strings.CutPrefix(part.Name, "web/")
		kind := webTypes[path.Ext(name)]
		if !ok || kind == "" {
			continue
		}
		body, err := a.read(part.Name, int64(mostWeb-total))
		if err != nil {
			return "", err
		}
		total += len(body)
		web[name] = asset{body, kind}
	}
	home := filepath.Join(f.folder, ".running")
	f.clear(home, v.manifest.ID)
	if err = os.MkdirAll(home, 0o700); err != nil {
		return "", errors.New("the plugin cannot be unpacked; check the rights and free space of the plugins folder")
	}
	folder, err := os.MkdirTemp(home, v.manifest.ID+"_")
	if err != nil {
		return "", errors.New("the plugin cannot be unpacked; check the rights and free space of the plugins folder")
	}
	program = filepath.Join(folder, v.manifest.ID)
	if runtime.GOOS == "windows" {
		program += ".exe"
	}
	if err = os.WriteFile(program, data, 0o700); err != nil {
		return "", errors.New("the plugin cannot be unpacked; check the rights and free space of the plugins folder")
	}
	if program, err = filepath.Abs(program); err != nil {
		return "", err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pages[v.manifest.ID], f.used[v.manifest.ID] = web, v.hash
	return program, nil
}

// clear removes older unpacked programs. One that still runs stays until next time.
func (f *files) clear(home, id string) {
	old, _ := filepath.Glob(filepath.Join(home, id+"_*"))
	for _, name := range old {
		_ = os.RemoveAll(name)
	}
}

func (f *files) definition(v found, program string) Definition {
	m := v.manifest
	return Definition{ID: m.ID, Name: m.Name, Version: m.Version, Author: m.Author, Text: m.Text, Fields: m.Fields, Open: openProgram(program, m.ID, f.config), external: true}
}

// web is the address where the pages of a plugin are, or empty for one without.
func (f *files) web(id string) string {
	if f == nil {
		return ""
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.pages[id]) == 0 {
		return ""
	}
	return "/plugin-files/" + id + "/" + f.used[id][:16] + "/"
}

// builtin reports whether HiveOps itself has a plugin with this name.
func builtin(id string) bool {
	return slices.ContainsFunc(Catalog(), func(d Definition) bool { return d.ID == id })
}

// approved adds the files that an owner approved before, when they are unchanged.
func (s *Service) approved(ctx context.Context) error {
	hashes, err := s.store.ApprovedPlugins(ctx)
	if err != nil {
		return errors.New("cannot read approved plugins")
	}
	if len(hashes) == 0 {
		return nil
	}
	records, err := s.store.Plugins(ctx)
	if err != nil {
		return errors.New("cannot read plugin settings")
	}
	for _, v := range s.files.look() {
		id := v.manifest.ID
		if v.problem != "" || hashes[id] != v.hash || s.active[id] != nil {
			continue
		}
		program, err := s.files.install(v)
		if err != nil {
			s.log.Error("an approved plugin cannot be used", "plugin", id, "error", err)
			continue
		}
		if err = s.add(s.files.definition(v, program), records[id]); err != nil {
			return err
		}
	}
	for id := range hashes {
		if s.active[id] == nil {
			s.log.Warn("an approved plugin does not run, because its file is missing, changed or for another version", "plugin", id)
		}
	}
	return nil
}

// waiting lists the files that do not run, for the owner page.
func (s *Service) waiting(ctx context.Context) (string, []FileState, error) {
	hashes, err := s.store.ApprovedPlugins(ctx)
	if err != nil {
		return "", nil, err
	}
	folder, err := filepath.Abs(s.files.folder)
	if err != nil {
		folder = s.files.folder
	}
	list := []FileState{}
	for _, v := range s.files.look() {
		m := v.manifest
		s.files.mu.Lock()
		running := v.hash != "" && s.files.used[m.ID] == v.hash
		s.files.mu.Unlock()
		if running {
			continue
		}
		state := FileState{v.name, m.ID, m.Name, m.Version, m.Author, m.Text, v.hash, hashes[m.ID] != "", v.problem}
		if v.problem == "" && builtin(m.ID) {
			state.Problem = "HiveOps already has a plugin with this name."
		}
		list = append(list, state)
	}
	return folder, list, nil
}

// Approve runs a file from the plugins folder from now on. hash is that of the file
// the owner was shown, so nothing else is approved by mistake.
func (s *Service) Approve(ctx context.Context, actor, hash string) error {
	s.saving.Lock()
	defer s.saving.Unlock()
	if s.files == nil {
		return ErrUnknown
	}
	list := s.files.look()
	i := slices.IndexFunc(list, func(v found) bool { return v.hash == hash && hash != "" })
	if i < 0 {
		return settingsError("the file changed or is gone; reload the page")
	}
	v := list[i]
	id := v.manifest.ID
	if v.problem != "" || builtin(id) {
		return settingsError("this file cannot be used")
	}
	records, err := s.store.Plugins(ctx)
	if err != nil {
		return err
	}
	if err = s.store.ApprovePlugin(ctx, actor, id, hash); err != nil {
		return err
	}
	s.mu.RLock()
	old := s.active[id]
	s.mu.RUnlock()
	if old != nil {
		s.stop(old)
	}
	program, err := s.files.install(v)
	if err != nil {
		s.log.Error("a plugin cannot be unpacked", "plugin", id, "error", err)
		return settingsError(err.Error())
	}
	if err = s.add(s.files.definition(v, program), records[id]); err != nil {
		return err
	}
	s.start(s.active[id])
	return nil
}

// Remove stops a plugin from a file and deletes the file. What it stored stays.
func (s *Service) Remove(ctx context.Context, actor, id string) error {
	s.saving.Lock()
	defer s.saving.Unlock()
	s.mu.RLock()
	r := s.active[id]
	s.mu.RUnlock()
	if s.files == nil || r == nil || !r.definition.external {
		return ErrUnknown
	}
	if err := s.store.RemovePlugin(ctx, actor, id); err != nil {
		return err
	}
	s.stop(r)
	s.mu.Lock()
	delete(s.active, id)
	s.definitions = slices.DeleteFunc(slices.Clone(s.definitions), func(d Definition) bool { return d.ID == id })
	s.mu.Unlock()
	f := s.files
	f.mu.Lock()
	hash := f.used[id]
	delete(f.pages, id)
	delete(f.used, id)
	f.mu.Unlock()
	f.clear(filepath.Join(f.folder, ".running"), id)
	for _, v := range f.look() {
		if v.hash == hash {
			if err := os.Remove(filepath.Join(f.folder, v.name)); err != nil {
				return settingsError("the plugin is off, but its file could not be deleted; delete " + v.name + " yourself")
			}
		}
	}
	return nil
}

// WebFile is a part of the pages of a running plugin.
func (s *Service) WebFile(id, version, name string) (data []byte, kind string, ok bool) {
	s.mu.RLock()
	r := s.active[id]
	s.mu.RUnlock()
	f := s.files
	if r == nil || !r.on.Load() || f == nil {
		return nil, "", false
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.used[id]) < 16 || f.used[id][:16] != version {
		return nil, "", false
	}
	v, ok := f.pages[id][name]
	return v.data, v.kind, ok
}

// Command runs a command line of an approved plugin while HiveOps is stopped.
func Command(ctx context.Context, store *database.Store, c config.Config, log *slog.Logger, id string, args []string, out io.Writer) error {
	hashes, err := store.ApprovedPlugins(ctx)
	if err != nil {
		return errors.New("cannot read approved plugins")
	}
	f := newFiles(c, log)
	for _, v := range f.look() {
		if v.manifest.ID != id {
			continue
		}
		if v.problem != "" {
			return errors.New(v.problem)
		}
		if hashes[id] != v.hash {
			return errors.New("an owner has to approve this plugin on the Plugins page first")
		}
		path, err := f.install(v)
		if err != nil {
			return err
		}
		first := hello(id, c, Host{Shadow: c.Shadow})
		first.Command, first.Args = true, args
		p, _, err := startProgram(path, first, log, out)
		if err != nil {
			return err
		}
		defer func() { p.close(); f.clear(filepath.Join(f.folder, ".running"), id) }()
		return p.ask(ctx, "run", nil, nil)
	}
	return errors.New("there is no plugin called " + id + " in " + f.folder)
}
