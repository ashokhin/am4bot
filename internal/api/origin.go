package api

import (
	"fmt"
	"net/url"
	"strings"
)

// normalizeOrigin reduces a configured public URL to the origin a browser
// would send for it: lower-case scheme and host, no default port, and
// nothing after the host. "https://example.com/", as copied from an address
// bar, therefore works the same as "https://example.com".
func normalizeOrigin(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", fmt.Errorf("--web.public-origin %q is not an http(s) URL like https://example.com", raw)
	}

	host := strings.ToLower(u.Host)
	if (u.Scheme == "https" && u.Port() == "443") || (u.Scheme == "http" && u.Port() == "80") {
		host = strings.TrimSuffix(host, ":"+u.Port())
	}

	return u.Scheme + "://" + strings.TrimSuffix(host, ":"), nil
}
