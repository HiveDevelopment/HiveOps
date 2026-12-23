package ingestion

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/config"
	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/security"
)

// NewLogRelay exposes only explicitly configured regular log files. No request
// can supply a filesystem path. All handles are read-only and request-owned.
func NewLogRelay(sources []config.LogSource, token string) (http.Handler, error) {
	if len(token) < 32 || len(token) > 128 || len(sources) == 0 || len(sources) > 128 {
		return nil, errors.New("relay requires a token and 1-128 local sources")
	}
	paths := make(map[string]string, len(sources))
	for _, source := range sources {
		key := "logs/" + source.ServerID
		if source.Stats {
			key = "stats/" + source.ServerID
		}
		if source.Path == "" || source.URL != "" || source.ServerID == "" || strings.ContainsAny(source.ServerID, "/\\") || paths[key] != "" {
			return nil, errors.New("relay sources require unique IDs and local file paths")
		}
		paths[key] = source.Path
	}
	slots := make(chan struct{}, 8)
	expected := security.HashToken(token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if len(r.Header.Get("Authorization")) > 256 || subtle.ConstantTimeCompare([]byte(security.HashToken(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))), []byte(expected)) != 1 || !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.Method != "GET" {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		r = r.WithContext(ctx)
		if ctx.Err() != nil {
			w.WriteHeader(http.StatusRequestTimeout)
			return
		}
		parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/v1/"), "/")
		if !strings.HasPrefix(r.URL.Path, "/v1/") || len(parts) < 2 || len(parts) > 3 || (len(parts) == 3 && parts[2] != "bytes") || paths[parts[0]+"/"+parts[1]] == "" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		path := paths[parts[0]+"/"+parts[1]]
		identity := r.URL.Query().Get("identity")
		if len(identity) > 256 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		f, currentID, err := openLog(path)
		if err == nil && identity != "" && currentID != identity {
			f.Close()
			previous := &Tailer{path: path, stream: database.Stream{FileIdentity: identity}, restrictedRecovery: true}
			recovered, e := previous.recoverPrevious(ctx)
			if e != nil {
				w.WriteHeader(http.StatusConflict)
				return
			}
			defer recovered.Close()
			serveRelayFile(w, r, recovered, identity, len(parts) == 3)
			return
		}
		if err != nil {
			// Recovery still works while the active path is temporarily absent.
			if identity != "" {
				previous := &Tailer{path: path, stream: database.Stream{FileIdentity: identity}, restrictedRecovery: true}
				recovered, e := previous.recoverPrevious(ctx)
				if e == nil {
					defer recovered.Close()
					serveRelayFile(w, r, recovered, identity, len(parts) == 3)
					return
				}
			}
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		defer f.Close()
		serveRelayFile(w, r, f, currentID, len(parts) == 3)
	}), nil
}

func serveRelayFile(w http.ResponseWriter, r *http.Request, f logFile, identity string, bytes bool) {
	if r.Context().Err() != nil {
		w.WriteHeader(http.StatusRequestTimeout)
		return
	}
	if !bytes {
		info, err := f.Stat()
		if err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(relayInfo{Version: 1, Identity: identity, Length: info.Size(), Modified: info.ModTime().UnixMilli()})
		return
	}
	if r.URL.Query().Get("identity") == "" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	offset, e1 := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
	length, e2 := strconv.Atoi(r.URL.Query().Get("length"))
	if e1 != nil || e2 != nil || offset < 0 || length < 1 || length > relayReadLimit {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	buffer := make([]byte, length)
	n, err := f.ReadAt(buffer, offset)
	if r.Context().Err() != nil {
		w.WriteHeader(http.StatusRequestTimeout)
		return
	}
	if err != nil && !errors.Is(err, io.EOF) {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.Itoa(n))
	_, _ = w.Write(buffer[:n])
}
