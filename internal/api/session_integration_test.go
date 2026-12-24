//go:build integration

package api

import (
	"net/http"
	"strings"
	"testing"
)

func TestOwnSessionList(t *testing.T) {
	srv, admin, st, _ := testServerWithDeps(t)

	mustCreateAdmin(t, st, "admin1", "adminpass123")
	loginUser(t, admin, "admin1", "adminpass123")

	laptop := mustSignInNewUser(t, srv.URL, admin, "user1")
	phone := &client{base: srv.URL, jar: map[string]string{}, headers: map[string]string{
		"User-Agent": "phone" + strings.Repeat("x", 1000),
	}}
	loginUser(t, phone, "user1", "userpass5678")

	sessions := laptop.doList(t, http.MethodGet, "/api/me/sessions")
	if len(sessions) != 2 {
		t.Fatalf("sessions = %v, want both browsers", sessions)
	}

	other, own := sessions[0], sessions[1]
	if other["current"] != false || own["current"] != true {
		t.Errorf("sessions = %v, want the newest first and the laptop's marked current", sessions)
	}

	ua := other["user_agent"].(string)
	if !strings.HasPrefix(ua, "phone") || len(ua) != maxUserAgentLength || other["ip"] != "127.0.0.1" {
		t.Errorf("the phone's session = %v, want its address and its shortened user agent", other)
	}

	path := "/api/me/sessions/" + other["id"].(string)

	if resp, _ := admin.do(t, http.MethodDelete, path, nil); resp.StatusCode != http.StatusNotFound {
		t.Errorf("ending somebody else's session = %d, want 404", resp.StatusCode)
	}

	if resp, _ := phone.do(t, http.MethodGet, "/api/me", nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("the phone after that = %d, want it still signed in", resp.StatusCode)
	}

	if resp, _ := laptop.do(t, http.MethodDelete, path, nil); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("ending the phone's session = %d, want 204", resp.StatusCode)
	}

	if resp, _ := phone.do(t, http.MethodGet, "/api/me", nil); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("the phone after its session ended = %d, want 401", resp.StatusCode)
	}

	if resp, _ := laptop.do(t, http.MethodDelete, path, nil); resp.StatusCode != http.StatusNotFound {
		t.Errorf("ending it again = %d, want 404", resp.StatusCode)
	}

	if left := laptop.doList(t, http.MethodGet, "/api/me/sessions"); len(left) != 1 || left[0]["current"] != true {
		t.Errorf("sessions left = %v, want only the laptop's", left)
	}
}
