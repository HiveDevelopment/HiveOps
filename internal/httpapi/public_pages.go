package httpapi

import (
	"net/http"
	"net/url"
	"regexp"
	"strconv"

	"github.com/HiveSoftware/HiveOps/internal/database"
)

var pageDigits = regexp.MustCompile(`^[1-9][0-9]{0,5}$`)

// Explicit pagination opts into an envelope; older no-parameter clients retain
// their bounded array response. Reject duplicate/empty/overflowed parameters.
func publicPageRequest(w http.ResponseWriter, r *http.Request, defaultSize, maxSize int) (page, size int, paged, ok bool) {
	q, parseErr := url.ParseQuery(r.URL.RawQuery)
	if parseErr != nil {
		fail(w, 400, "invalid directory query")
		return 0, 0, true, false
	}
	page = 1
	size = defaultSize
	ok = true
	for _, key := range []string{"page", "page_size"} {
		values, exists := q[key]
		if !exists {
			continue
		}
		paged = true
		if len(values) != 1 || !pageDigits.MatchString(values[0]) {
			fail(w, 400, "page and page_size must be positive integers")
			return 0, 0, true, false
		}
		n, err := strconv.Atoi(values[0])
		maximum := maxSize
		if key == "page" {
			maximum = database.MaxPublicPage
		}
		if err != nil || n > maximum {
			fail(w, 400, "page or page_size exceeds its limit")
			return 0, 0, true, false
		}
		if key == "page" {
			page = n
		} else {
			size = n
		}
	}
	return
}
