package site

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/mail"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Everything in this package that leaves this computer is here: pictures from
// Gravatar and the newest release from GitHub. Both start turned off.

func outsideClient() *http.Client {
	return &http.Client{
		Timeout:       8 * time.Second,
		Transport:     &http.Transport{DialContext: (&net.Dialer{Timeout: 4 * time.Second}).DialContext, TLSHandshakeTimeout: 4 * time.Second, MaxIdleConns: 4, IdleConnTimeout: 30 * time.Second, ForceAttemptHTTP2: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func (s *Service) get(ctx context.Context, address string, limit int64) (int, []byte, error) {
	request, err := http.NewRequestWithContext(ctx, "GET", address, nil)
	if err != nil {
		return 0, nil, err
	}
	request.Header.Set("User-Agent", "HiveOps")
	response, err := s.client.Do(request)
	if err != nil {
		return 0, nil, errors.New("no answer")
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil || int64(len(data)) > limit {
		return 0, nil, errors.New("the answer is too large or stopped early")
	}
	return response.StatusCode, data, nil
}

// PictureHash is what Gravatar looks up. The address itself is not kept.
func PictureHash(email string) (string, bool) {
	email = strings.ToLower(strings.TrimSpace(email))
	v, err := mail.ParseAddress(email)
	if err != nil || v.Address != email || len(email) > 254 {
		return "", false
	}
	sum := sha256.Sum256([]byte(email))
	return hex.EncodeToString(sum[:]), true
}

var ErrNoPicture = errors.New("no picture")

type picture struct {
	kind string
	data []byte
	at   time.Time
}

// pictures are fetched here and not by visitors' browsers, so Gravatar never
// learns who looked at a profile.
type pictures struct {
	address string
	slots   chan struct{}
	mu      sync.Mutex
	cache   map[string]picture
}

const (
	pictureLimit = 256 << 10
	pictureCount = 200
	pictureLife  = time.Hour
	missingLife  = 10 * time.Minute
)

var pictureTypes = []string{"image/png", "image/jpeg", "image/gif", "image/webp"}
var hashPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

func (s *Service) Picture(ctx context.Context, hash string) (kind string, data []byte, err error) {
	if !s.Settings().Pictures || !hashPattern.MatchString(hash) {
		return "", nil, ErrNoPicture
	}
	p := &s.pictures
	now := time.Now()
	p.mu.Lock()
	v, ok := p.cache[hash]
	p.mu.Unlock()
	life := pictureLife
	if v.kind == "" {
		life = missingLife
	}
	if !ok || now.Sub(v.at) > life {
		select {
		case p.slots <- struct{}{}:
			defer func() { <-p.slots }()
		default:
			return "", nil, ErrNoPicture
		}
		v = picture{at: now}
		status, data, err := s.get(ctx, p.address+hash+"?s=160&d=404&r=pg", pictureLimit)
		if err != nil && ctx.Err() != nil {
			return "", nil, ErrNoPicture
		}
		if err == nil && status == 200 {
			if kind := http.DetectContentType(data); slices.Contains(pictureTypes, kind) {
				v.kind, v.data = kind, data
			}
		}
		p.mu.Lock()
		if p.cache == nil || len(p.cache) >= pictureCount {
			p.cache = map[string]picture{}
		}
		p.cache[hash] = v
		p.mu.Unlock()
	}
	if v.kind == "" {
		return "", nil, ErrNoPicture
	}
	return v.kind, v.data, nil
}

// Update is what the last check found. Newer is true only for a higher version.
type Update struct {
	Current   string `json:"current"`
	Latest    string `json:"latest"`
	URL       string `json:"url"`
	Newer     bool   `json:"newer"`
	CheckedAt int64  `json:"checked_at"`
	Error     string `json:"error"`
}

type updates struct {
	address    string
	mu         sync.Mutex
	repository string
	last       Update
}

func (u *updates) due(repository string, now time.Time) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.repository != repository || now.Sub(time.UnixMilli(u.last.CheckedAt)) >= 24*time.Hour
}

func (s *Service) LastUpdate() Update {
	s.updates.mu.Lock()
	defer s.updates.mu.Unlock()
	v := s.updates.last
	v.Current = s.version
	if s.updates.repository != s.Settings().UpdateRepository {
		return Update{Current: s.version}
	}
	return v
}

func (s *Service) CheckUpdate(ctx context.Context) Update {
	repository := s.Settings().UpdateRepository
	v := Update{Current: s.version, CheckedAt: time.Now().UnixMilli()}
	status, data, err := s.get(ctx, s.updates.address+repository+"/releases/latest", 1<<20)
	var release struct {
		Tag string `json:"tag_name"`
		URL string `json:"html_url"`
	}
	switch {
	case err != nil:
		v.Error = "GitHub did not answer"
	case status == 404:
		v.Error = "That repository has no published release that HiveOps can see"
	case status != 200 || json.Unmarshal(data, &release) != nil:
		v.Error = "GitHub answered with status " + strconv.Itoa(status)
	default:
		if _, ok := parseVersion(release.Tag); !ok {
			v.Error = "The newest release has no version number that HiveOps can compare"
			break
		}
		v.Latest, v.Newer = strings.TrimPrefix(release.Tag, "v"), newer(release.Tag, s.version)
		// Only a page of the chosen repository may become a link.
		if strings.HasPrefix(strings.ToLower(release.URL), "https://github.com/"+strings.ToLower(repository)+"/releases/") {
			v.URL = release.URL
		}
	}
	if ctx.Err() != nil {
		return v
	}
	s.updates.mu.Lock()
	defer s.updates.mu.Unlock()
	s.updates.repository, s.updates.last = repository, v
	return v
}

var versionPattern = regexp.MustCompile(`^v?([0-9]{1,6})\.([0-9]{1,6})\.([0-9]{1,6})(-[0-9A-Za-z.-]{1,40})?$`)

type version struct {
	number [3]int
	final  bool
}

func parseVersion(text string) (v version, ok bool) {
	m := versionPattern.FindStringSubmatch(text)
	if m == nil {
		return v, false
	}
	for i := range v.number {
		v.number[i], _ = strconv.Atoi(m[i+1])
	}
	v.final = m[4] == ""
	return v, true
}

func newer(latest, current string) bool {
	a, ok := parseVersion(latest)
	b, known := parseVersion(current)
	if !ok || !known {
		return false
	}
	if order := slices.Compare(a.number[:], b.number[:]); order != 0 {
		return order > 0
	}
	return a.final && !b.final
}
