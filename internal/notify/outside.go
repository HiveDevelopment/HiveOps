package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/roster"
	"github.com/HiveSoftware/HiveOps/internal/security"
)

// Everything that leaves this computer is here: one news feed the owner chose
// and the Discord webhooks the owner added.

const feedLimit = 1 << 20

// public refuses addresses on this computer or its own network, whatever a feed's
// name or redirect points to.
func public(_, address string, _ syscall.RawConn) error {
	v, err := netip.ParseAddrPort(address)
	if err != nil {
		return err
	}
	if a := v.Addr().Unmap(); !a.IsGlobalUnicast() || a.IsPrivate() || netip.MustParsePrefix("100.64.0.0/10").Contains(a) {
		return errors.New("not a public address")
	}
	return nil
}

func client(control func(string, string, syscall.RawConn) error, redirects int) *http.Client {
	return &http.Client{
		Timeout:   10 * time.Second,
		Transport: &http.Transport{DialContext: (&net.Dialer{Timeout: 5 * time.Second, Control: control}).DialContext, TLSHandshakeTimeout: 5 * time.Second, MaxIdleConns: 4, IdleConnTimeout: 30 * time.Second, ForceAttemptHTTP2: true},
		CheckRedirect: func(r *http.Request, via []*http.Request) error {
			if len(via) > redirects || r.URL.Scheme != "https" && r.URL.Scheme != "http" {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}
}

var markup = regexp.MustCompile(`<[^>]*>`)

// headlines reads the titles of an RSS or Atom feed.
func headlines(ctx context.Context, client *http.Client, address string) ([]string, error) {
	request, err := http.NewRequestWithContext(ctx, "GET", address, nil)
	if err != nil {
		return nil, errors.New("the address cannot be used")
	}
	request.Header.Set("User-Agent", "HiveOps")
	response, err := client.Do(request)
	if err != nil {
		return nil, errors.New("the feed did not answer")
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		return nil, errors.New("the feed answered with status " + strconv.Itoa(response.StatusCode))
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, feedLimit+1))
	if err != nil || len(data) > feedLimit {
		return nil, errors.New("the feed is too large or stopped early")
	}
	var document struct {
		Items []struct {
			Title string `xml:"title"`
		} `xml:"channel>item"`
		Entries []struct {
			Title string `xml:"title"`
		} `xml:"entry"`
	}
	if xml.Unmarshal(data, &document) != nil {
		return nil, errors.New("the address does not hold a readable RSS or Atom feed")
	}
	titles := []string{}
	for _, item := range append(document.Items, document.Entries...) {
		title := strings.Join(strings.Fields(roster.PlainText(markup.ReplaceAllString(item.Title, " "))), " ")
		if runes := []rune(title); len(runes) > 150 {
			title = strings.TrimSpace(string(runes[:147])) + "..."
		}
		if title != "" && len(titles) < 100 {
			titles = append(titles, title)
		}
	}
	if len(titles) == 0 {
		return nil, errors.New("the feed has no items")
	}
	return titles, nil
}

// Discord.

var webhookPath = regexp.MustCompile(`^/api/(?:v[0-9]{1,2}/)?webhooks/[0-9]{5,25}/[A-Za-z0-9_-]{20,200}$`)
var webhookHosts = []string{"discord.com", "discordapp.com", "ptb.discord.com", "canary.discord.com"}

// webhook accepts only Discord's own addresses, so a channel can never be used to
// send news anywhere else.
func webhook(address string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(address))
	if err != nil || u.Scheme != "https" || u.User != nil || !slices.Contains(webhookHosts, strings.ToLower(u.Host)) || !webhookPath.MatchString(u.Path) || u.RawQuery != "" || u.Fragment != "" {
		return "", settingsError("paste a complete Discord webhook address, such as https://discord.com/api/webhooks/...")
	}
	return "https://" + strings.ToLower(u.Host) + u.Path, nil
}

func binding(id string) string { return "HiveOps/Discord/v1\x00" + id }

// quote makes untrusted text plain: no formatting, mentions or working links.
func quote(text string) string {
	var b strings.Builder
	for _, r := range strings.ReplaceAll(roster.PlainText(text), "://", ": //") {
		if strings.ContainsRune("\\*_~`|>[]()#@<:-", r) {
			b.WriteByte('\\')
		}
		if !unicode.In(r, unicode.Cf) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

type post struct{ channel, text string }

// ChannelState tells the owner whether Discord takes the messages. It never
// holds the address.
type ChannelState struct {
	At    int64  `json:"at"`
	Error string `json:"error"`
}

// News queues one message for every channel that asked for it. It never waits.
func (s *Service) News(topic, server, text string) {
	for _, v := range *s.channels.Load() {
		if (v.ServerID == "" || v.ServerID == server) && slices.Contains(v.Topics, topic) {
			select {
			case s.posts <- post{v.ID, text}:
			default:
				s.channelState(v.ID, "Too many messages were waiting, so some were not sent")
			}
		}
	}
}

func (s *Service) channelState(id, problem string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sent[id] = ChannelState{time.Now().UnixMilli(), problem}
}

func (s *Service) deliver(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case v := <-s.posts:
			err := s.post(ctx, v)
			if ctx.Err() != nil {
				return
			}
			problem := ""
			if err != nil {
				problem = err.Error()
				s.log.Warn("a Discord message was not sent", "channel_id", v.channel)
			}
			s.channelState(v.channel, problem)
			if !pause(ctx, s.spacing) {
				return
			}
		}
	}
}

func pause(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// post sends one message. Errors never contain the address.
func (s *Service) post(ctx context.Context, v post) error {
	list := *s.channels.Load()
	i := slices.IndexFunc(list, func(c database.DiscordChannel) bool { return c.ID == v.channel })
	if i < 0 {
		return errors.New("the channel was removed")
	}
	address, err := s.vault.Open(list[i].Credential, binding(v.channel))
	if err != nil {
		return errors.New("The webhook cannot be read with the current credential key. Add the channel again")
	}
	text := []rune(v.text)
	body, err := json.Marshal(map[string]any{"content": string(text[:min(len(text), 1900)]), "allowed_mentions": map[string]any{"parse": []string{}}, "flags": 4})
	if err != nil {
		return errors.New("The message could not be prepared")
	}
	for attempt := 0; ; attempt++ {
		request, err := http.NewRequestWithContext(ctx, "POST", s.discordAddress(string(address)), bytes.NewReader(body))
		if err != nil {
			return errors.New("The webhook address cannot be used")
		}
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("User-Agent", "HiveOps")
		response, err := s.discord.Do(request)
		if err != nil {
			// A second attempt could post the same message twice.
			return errors.New("Discord did not answer, so the message may be missing")
		}
		io.Copy(io.Discard, io.LimitReader(response.Body, 64<<10))
		response.Body.Close()
		switch code := response.StatusCode; {
		case code == 200 || code == 204:
			return nil
		case code == 429 && attempt == 0:
			wait, err := strconv.ParseFloat(response.Header.Get("Retry-After"), 64)
			if err != nil || wait < 0 || wait > 60 {
				return errors.New("Discord asked HiveOps to slow down, so a message was not sent")
			}
			if !pause(ctx, time.Duration(wait*float64(time.Second))) {
				return ctx.Err()
			}
		case code == 401 || code == 403 || code == 404:
			return errors.New("Discord no longer accepts this webhook. Add the channel again")
		default:
			return errors.New("Discord refused the message with status " + strconv.Itoa(code))
		}
	}
}

// Channels lists the channels without their addresses.
func (s *Service) loadChannels(ctx context.Context) error {
	list, err := s.store.DiscordChannels(ctx)
	if err == nil {
		s.channels.Store(&list)
	}
	return err
}

func (s *Service) AddChannel(ctx context.Context, actor string, v database.DiscordChannel, address string) error {
	address, err := webhook(address)
	if err != nil {
		return err
	}
	if s.vault == nil {
		return settingsError("set HIVEOPS_CREDENTIAL_KEY_FILE and restart HiveOps before adding a channel, so the address can be stored encrypted")
	}
	s.saving.Lock()
	defer s.saving.Unlock()
	v.ID = security.Token()
	if v.Credential, err = s.vault.Seal([]byte(address), binding(v.ID)); err != nil {
		return err
	}
	if err = s.store.AddDiscordChannel(ctx, actor, v, time.Now().UnixMilli()); err != nil {
		return err
	}
	return s.loadChannels(ctx)
}

func (s *Service) RemoveChannel(ctx context.Context, actor, id string) error {
	s.saving.Lock()
	defer s.saving.Unlock()
	if err := s.store.DeleteDiscordChannel(ctx, actor, id); err != nil {
		return err
	}
	return s.loadChannels(ctx)
}

// TestChannel sends one harmless message and reports the real answer.
func (s *Service) TestChannel(ctx context.Context, id string) error {
	err := s.post(ctx, post{id, "HiveOps can post in this channel."})
	if err != nil {
		s.channelState(id, err.Error())
		return settingsError(err.Error())
	}
	s.channelState(id, "")
	return nil
}
