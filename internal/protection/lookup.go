package protection

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/oschwald/maxminddb-golang/v2"
)

// Countries reads a local MaxMind-format country file supplied by the operator.
// Lookups never leave this computer.
type Countries struct{ reader *maxminddb.Reader }

func OpenCountries(path string) (*Countries, error) {
	if path == "" {
		return nil, nil
	}
	reader, err := maxminddb.Open(path)
	if err != nil {
		return nil, errors.New("HIVEOPS_COUNTRY_DATABASE_FILE is not a readable MaxMind-format (.mmdb) file")
	}
	return &Countries{reader}, nil
}

func (c *Countries) Close() {
	if c != nil {
		c.reader.Close()
	}
}

// Name returns the English country name, or "" when it is unknown.
func (c *Countries) Name(address string) string {
	v, err := netip.ParseAddr(address)
	if c == nil || err != nil {
		return ""
	}
	var record struct {
		Country struct {
			ISO   string            `maxminddb:"iso_code"`
			Names map[string]string `maxminddb:"names"`
		} `maxminddb:"country"`
	}
	if c.reader.Lookup(v).Decode(&record) != nil {
		return ""
	}
	if name := record.Country.Names["en"]; name != "" {
		return name
	}
	return record.Country.ISO
}

type span struct{ low, high uint32 }

// Ranges is a sorted, merged list of IPv4 ranges.
type Ranges struct{ spans []span }

const maxRanges = 2_000_000

// OpenRanges reads one IPv4 address or CIDR range per line. Text after # or ; is
// ignored, and so are IPv6 lines, because IW4x reports only IPv4.
func OpenRanges(path string) (*Ranges, error) {
	if path == "" {
		return nil, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, errors.New("cannot open HIVEOPS_VPN_RANGES_FILE")
	}
	defer f.Close()
	return readRanges(f)
}

func readRanges(r io.Reader) (*Ranges, error) {
	spans := []span{}
	scanner := bufio.NewScanner(r)
	for n := 1; scanner.Scan(); n++ {
		text := scanner.Text()
		if i := strings.IndexAny(text, "#;"); i >= 0 {
			text = text[:i]
		}
		if text = strings.TrimSpace(strings.TrimPrefix(text, "\ufeff")); text == "" {
			continue
		}
		if !strings.Contains(text, "/") {
			if v, err := netip.ParseAddr(text); err == nil {
				text = netip.PrefixFrom(v, v.BitLen()).String()
			}
		}
		v, err := netip.ParsePrefix(text)
		if err != nil {
			return nil, fmt.Errorf("HIVEOPS_VPN_RANGES_FILE line %d is not an address or range", n)
		}
		if !v.Addr().Is4() {
			continue
		}
		if len(spans) >= maxRanges {
			return nil, errors.New("HIVEOPS_VPN_RANGES_FILE holds more than 2,000,000 ranges")
		}
		low := number(v.Masked().Addr())
		spans = append(spans, span{low, low | uint32(uint64(1)<<(32-v.Bits())-1)})
	}
	if scanner.Err() != nil {
		return nil, errors.New("cannot read HIVEOPS_VPN_RANGES_FILE")
	}
	slices.SortFunc(spans, func(a, b span) int {
		if a.low < b.low {
			return -1
		} else if a.low > b.low {
			return 1
		}
		return 0
	})
	merged := spans[:0]
	for _, v := range spans {
		if n := len(merged); n > 0 && v.low <= merged[n-1].high {
			merged[n-1].high = max(merged[n-1].high, v.high)
			continue
		}
		merged = append(merged, v)
	}
	return &Ranges{merged}, nil
}

func number(v netip.Addr) uint32 { b := v.As4(); return binary.BigEndian.Uint32(b[:]) }

func (r *Ranges) Contains(v netip.Addr) bool {
	if r == nil || !v.Is4() {
		return false
	}
	n := number(v)
	i, found := slices.BinarySearchFunc(r.spans, n, func(s span, n uint32) int {
		if s.high < n {
			return -1
		} else if s.low > n {
			return 1
		}
		return 0
	})
	return found && i < len(r.spans)
}

var errLookup = errors.New("the VPN service did not give a usable answer")
var errBusy = errors.New("the VPN service refused because of too many requests")

// xdefcon asks the service the inspected IW4MAdmin plugin uses, in the same way.
// Errors never carry the request address, which contains the player's.
func xdefcon(client *http.Client, base string) func(context.Context, netip.Addr) (bool, error) {
	return func(ctx context.Context, address netip.Addr) (bool, error) {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"?ip="+url.QueryEscape(address.String()), nil)
		if err != nil {
			return false, errLookup
		}
		request.Header.Set("User-Agent", "HiveOps")
		response, err := client.Do(request)
		if err != nil {
			return false, errLookup
		}
		defer response.Body.Close()
		if response.StatusCode == http.StatusTooManyRequests {
			return false, errBusy
		}
		var answer struct {
			Success bool `json:"success"`
			Proxy   bool `json:"proxy"`
		}
		if response.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(response.Body, 16<<10)).Decode(&answer) != nil || !answer.Success {
			return false, errLookup
		}
		return answer.Proxy, nil
	}
}
