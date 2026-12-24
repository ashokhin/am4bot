package api

import "testing"

func TestNormalizeOrigin(t *testing.T) {
	valid := map[string]string{
		"https://example.com":              "https://example.com",
		"https://example.com/":             "https://example.com",
		"https://example.com/ambot/?a=b#c": "https://example.com",
		" HTTPS://Example.COM ":            "https://example.com",
		"https://example.com:443/":         "https://example.com",
		"http://example.com:80":            "http://example.com",
		"https://example.com:8443/":        "https://example.com:8443",
		"http://localhost:8080":            "http://localhost:8080",
		"http://[::1]:8080/":               "http://[::1]:8080",
	}
	for raw, want := range valid {
		got, err := normalizeOrigin(raw)
		if err != nil || got != want {
			t.Errorf("normalizeOrigin(%q) = %q, %v; want %q", raw, got, err, want)
			continue
		}

		if _, err := newCrossOriginProtection(got); err != nil {
			t.Errorf("origin from %q is not accepted: %v", raw, err)
		}
	}

	for _, raw := range []string{"example.com", "example.com:8080", "https://", "ftp://example.com", "/ambot"} {
		if got, err := normalizeOrigin(raw); err == nil {
			t.Errorf("normalizeOrigin(%q) = %q, want an error", raw, got)
		}
	}
}
