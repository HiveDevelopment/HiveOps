package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

type LogSource struct {
	ServerID  string `json:"server_id"`
	Path      string `json:"path,omitempty"`
	URL       string `json:"url,omitempty"`
	TokenFile string `json:"token_file,omitempty"`
	// Stats marks the statistics file of the game script, read beside the game log.
	Stats bool `json:"stats,omitempty"`
}

func LoadLogSources(path string) ([]LogSource, error) { return loadLogSources(path) }

func ValidateLogURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || strings.Contains(raw, "#") || len(raw) > 2048 {
		return errors.New("invalid remote log URL")
	}
	ip := net.ParseIP(u.Hostname())
	if u.Scheme != "https" && !(u.Scheme == "http" && ip != nil && ip.IsLoopback()) {
		return errors.New("remote logs require HTTPS; HTTP is allowed only for loopback")
	}
	return nil
}

func loadLogSources(path string) ([]LogSource, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, errors.New("cannot open HIVEOPS_LOG_SOURCES_FILE")
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 65537))
	if err != nil || len(data) > 65536 {
		return nil, errors.New("log source configuration exceeds 64 KiB or cannot be read")
	}
	var config struct {
		Sources []LogSource `json:"sources"`
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(&config); err != nil {
		return nil, errors.New("invalid log source configuration")
	}
	if d.Decode(&struct{}{}) != io.EOF {
		return nil, errors.New("log source configuration must contain one JSON object")
	}
	if len(config.Sources) > 128 {
		return nil, errors.New("at most 128 live log sources are supported")
	}
	type followed struct {
		server string
		stats  bool
	}
	servers := make(map[followed]bool)
	paths := make(map[string]bool)
	for i := range config.Sources {
		v := &config.Sources[i]
		if len(v.ServerID) == 0 || len(v.ServerID) > 64 || (strings.TrimSpace(v.Path) == "") == (v.URL == "") {
			return nil, errors.New("each live log source requires server_id and exactly one of path or url")
		}
		if v.URL != "" {
			if err := ValidateLogURL(v.URL); err != nil {
				return nil, err
			}
			v.URL = strings.TrimRight(v.URL, "/")
			if v.TokenFile == "" {
				return nil, errors.New("remote logs require token_file")
			}
			if !filepath.IsAbs(v.TokenFile) {
				v.TokenFile = filepath.Join(filepath.Dir(path), v.TokenFile)
			}
			v.TokenFile, err = filepath.Abs(v.TokenFile)
			if err != nil {
				return nil, errors.New("invalid token file path")
			}
			if servers[followed{v.ServerID, v.Stats}] || paths[v.URL] {
				return nil, errors.New("live log sources must be unique")
			}
			servers[followed{v.ServerID, v.Stats}] = true
			paths[v.URL] = true
			continue
		}
		if v.TokenFile != "" {
			return nil, errors.New("token_file requires a remote URL")
		}
		if !filepath.IsAbs(v.Path) {
			v.Path = filepath.Join(filepath.Dir(path), v.Path)
		}
		v.Path, err = filepath.Abs(v.Path)
		if err != nil {
			return nil, errors.New("invalid log path")
		}
		key := v.Path
		if runtime.GOOS == "windows" {
			key = strings.ToLower(key)
		}
		if servers[followed{v.ServerID, v.Stats}] || paths[key] {
			return nil, errors.New("live log sources must have unique server IDs and paths")
		}
		servers[followed{v.ServerID, v.Stats}] = true
		paths[key] = true
	}
	for v := range servers {
		if v.stats && !servers[followed{v.server, false}] {
			return nil, errors.New("a statistics file needs the game log of the same server beside it")
		}
	}
	return config.Sources, nil
}
