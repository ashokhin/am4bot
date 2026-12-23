package api

import "testing"

func TestNormalizePrometheusURL(t *testing.T) {
	valid := map[string]string{
		"http://prometheus:9090":          "http://prometheus:9090",
		"http://prometheus:9090/":         "http://prometheus:9090",
		"https://example.com/prometheus/": "https://example.com/prometheus",
		"https://example.com/prometheus":  "https://example.com/prometheus",
	}
	for raw, want := range valid {
		got, err := normalizePrometheusURL(raw)
		if err != nil || got != want {
			t.Errorf("normalizePrometheusURL(%q) = %q, %v; want %q, nil", raw, got, err, want)
		}
	}

	for _, raw := range []string{
		"",
		"not a url",
		"prometheus:9090",
		"/prometheus",
		"ftp://prometheus:9090",
		"file:///etc/passwd",
		"http://",
		"http://prometheus:9090/?x=1",
		"http://prometheus:9090/?",
		"http://prometheus:9090/#frag",
	} {
		if got, err := normalizePrometheusURL(raw); err == nil {
			t.Errorf("normalizePrometheusURL(%q) = %q, nil; want an error", raw, got)
		}
	}
}
