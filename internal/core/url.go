package core

import (
	"regexp"
	"strconv"
	"strings"
)

var localURLRE = regexp.MustCompile(`^https?://(127\.0\.0\.1|localhost|\[::1\]|0\.0\.0\.0)(:\d+)?(/|$)`)

// IsLocalURL says whether a URL points at this machine.
func IsLocalURL(u string) bool { return localURLRE.MatchString(strings.TrimSpace(u)) }

var apiSuffixRE = regexp.MustCompile(`(/api)?(/v\d+)?$`)

// URLRoot is the server part of an API URL: a local URL keeps only scheme, host and port;
// others drop a trailing /v1, /api, /api/v0 and the like.
func URLRoot(u string) string {
	u = strings.TrimRight(strings.TrimSpace(u), "/")
	u = strings.Replace(u, "://localhost", "://127.0.0.1", 1)
	u = strings.Replace(u, "://0.0.0.0", "://127.0.0.1", 1)
	if IsLocalURL(u) {
		if i := strings.Index(u[len("https://"):], "/"); i >= 0 {
			u = u[:len("https://")+i]
		}
		return u
	}
	return apiSuffixRE.ReplaceAllString(u, "")
}

// URLPort is the TCP port of a URL.
func URLPort(u string) uint32 {
	m := regexp.MustCompile(`^https?://[^/]*:(\d+)`).FindStringSubmatch(u)
	if m != nil {
		p, _ := strconv.Atoi(m[1])
		return uint32(p)
	}
	if strings.HasPrefix(u, "https") {
		return 443
	}
	return 80
}
