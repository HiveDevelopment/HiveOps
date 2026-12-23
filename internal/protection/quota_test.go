package protection

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"
)

// Any hour stays within the free limit, whatever the demand and however often
// HiveOps restarts, and an unused quota comes back.
func TestLookupQuotaStaysWithinTheFreeLimit(t *testing.T) {
	for _, restart := range []time.Duration{0, time.Minute, 20 * time.Minute, 61 * time.Minute} {
		start := time.Now()
		q, last, sent := quota{at: start}, start, []time.Time{}
		for now := start; now.Before(start.Add(6 * time.Hour)); now = now.Add(5 * time.Second) {
			if restart > 0 && now.Sub(last) >= restart {
				q, last = quota{at: now}, now
			}
			// Quiet hours in between save up as much as possible.
			if hour := int(now.Sub(start).Hours()); hour%2 == 1 {
				for q.take(now) {
					sent = append(sent, now)
				}
			}
		}
		most := 0
		for i, first := range sent {
			n := i
			for n < len(sent) && sent[n].Sub(first) < time.Hour {
				n++
			}
			most = max(most, n-i)
		}
		if most > 140 || restart == 0 && most < 130 {
			t.Fatal("restart every ", restart, " sent ", most, " in one hour")
		}
	}
}

func TestLookupPausesWhenTheServiceIsBusy(t *testing.T) {
	now := time.Now()
	q := quota{tokens: 5, at: now}
	q.pause(now)
	if q.take(now.Add(59*time.Minute)) || !q.take(now.Add(61*time.Minute)) {
		t.Fatal("wrong pause")
	}
	asked := make(chan struct{}, 10)
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked <- struct{}{}
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer service.Close()
	if _, err := xdefcon(service.Client(), service.URL)(context.Background(), netip.MustParseAddr("203.0.113.5")); !errors.Is(err, errBusy) {
		t.Fatal(err)
	}
	<-asked
	f := setup(t, false, func(d *Document) { d.VPN = VPNXDefcon })
	f.lookup = xdefcon(service.Client(), service.URL)
	f.quota.tokens = lookupBurst
	f.start()
	f.joins(1, "aa11", "First", "203.0.113.5")
	<-asked
	time.Sleep(3 * f.poll)
	f.joins(2, "bb22", "Second", "203.0.113.6")
	time.Sleep(5 * f.poll)
	f.quiet(0)
	if len(asked) != 0 {
		t.Fatal("the service was asked again during the pause")
	}
}

func TestPlayersStayWhenTheQuotaIsUsedUp(t *testing.T) {
	f := setup(t, false, func(d *Document) { d.VPN = VPNXDefcon })
	f.lookup = func(context.Context, netip.Addr) (bool, error) {
		t.Error("asked without quota")
		return true, nil
	}
	f.start() // a fresh quota is empty
	f.joins(1, "aa11", "First", "203.0.113.5")
	time.Sleep(5 * f.poll)
	f.quiet(0)
}
