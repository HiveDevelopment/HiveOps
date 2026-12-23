package ingestion

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/config"
	"github.com/HiveSoftware/HiveOps/internal/database"
)

const relayReadLimit = 64 * 1024

type relayInfo struct {
	Version  int    `json:"version"`
	Identity string `json:"identity"`
	Length   int64  `json:"length"`
	Modified int64  `json:"modified"`
}

type remoteLog struct {
	ctx        context.Context
	client     *http.Client
	url, token string
}

// ReadRelayToken accepts the protected base64 file made by the existing key
// generator. Each relay must have its own token, separate from credential keys.
func ReadRelayToken(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", errors.New("cannot read relay token file")
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 1025))
	token := strings.TrimSpace(string(data))
	if err != nil || len(data) > 1024 || len(token) < 32 || len(token) > 128 {
		return "", errors.New("relay token must contain 32-128 printable ASCII characters")
	}
	for _, c := range token {
		if c < 33 || c > 126 {
			return "", errors.New("invalid relay token")
		}
	}
	return token, nil
}

func NewRemoteTailer(s *database.Store, source config.LogSource) (*Tailer, error) {
	if err := config.ValidateLogURL(source.URL); err != nil {
		return nil, err
	}
	token, err := ReadRelayToken(source.TokenFile)
	if err != nil {
		return nil, err
	}
	transport := &http.Transport{MaxIdleConns: 2, MaxIdleConnsPerHost: 2, IdleConnTimeout: 30 * time.Second, TLSHandshakeTimeout: 3 * time.Second, ResponseHeaderTimeout: 5 * time.Second, MaxResponseHeaderBytes: 8192}
	client := &http.Client{Transport: transport, Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return &Tailer{store: s, serverID: source.ServerID, streamID: digest([]byte("remote\x00" + source.ServerID + "\x00" + source.URL)), drainSize: -1, remote: &remoteLog{client: client, url: strings.TrimRight(source.URL, "/"), token: token}}, nil
}

func (r *remoteLog) get(suffix string, query url.Values, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(r.ctx, "GET", r.url+suffix+"?"+query.Encode(), nil)
	if err != nil {
		return nil, errors.New("invalid relay request")
	}
	req.Header.Set("Authorization", "Bearer "+r.token)
	resp, err := r.client.Do(req)
	if err != nil {
		return nil, errors.New("relay request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, errors.New("relay unavailable or request rejected")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil, errors.New("invalid relay response size")
	}
	return data, nil
}

func (r *remoteLog) metadata(identity string) (relayInfo, error) {
	var info relayInfo
	data, err := r.get("", url.Values{"identity": {identity}}, 2048)
	if err == nil {
		err = json.Unmarshal(data, &info)
	}
	if err != nil || info.Version != 1 || info.Identity == "" || len(info.Identity) > 256 || info.Length < 0 || (identity != "" && identity != info.Identity) {
		return relayInfo{}, errors.New("invalid relay file metadata")
	}
	return info, nil
}

func (r *remoteLog) open(identity string) (logFile, string, error) {
	info, err := r.metadata(identity)
	if err != nil {
		return nil, "", err
	}
	return &remoteFile{source: r, identity: info.Identity}, info.Identity, nil
}

type remoteFile struct {
	source   *remoteLog
	identity string
}

func (f *remoteFile) Close() error { return nil }
func (f *remoteFile) Stat() (os.FileInfo, error) {
	info, err := f.source.metadata(f.identity)
	return remoteStat{info}, err
}
func (f *remoteFile) ReadAt(p []byte, offset int64) (int, error) {
	if offset < 0 || len(p) > relayReadLimit {
		return 0, errors.New("remote read exceeds limit")
	}
	if len(p) == 0 {
		return 0, nil
	}
	data, err := f.source.get("/bytes", url.Values{"identity": {f.identity}, "offset": {strconv.FormatInt(offset, 10)}, "length": {strconv.Itoa(len(p))}}, int64(len(p)))
	if err != nil {
		return 0, err
	}
	n := copy(p, data)
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

type remoteStat struct{ relayInfo }

func (s remoteStat) Name() string       { return "remote-log" }
func (s remoteStat) Size() int64        { return s.Length }
func (s remoteStat) Mode() os.FileMode  { return 0400 }
func (s remoteStat) ModTime() time.Time { return time.UnixMilli(s.Modified) }
func (s remoteStat) IsDir() bool        { return false }
func (s remoteStat) Sys() any           { return nil }
