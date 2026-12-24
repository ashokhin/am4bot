//go:build integration

package api

import (
	"net/http"
	"testing"
)

func TestScheduleCheck(t *testing.T) {
	srv, admin, st, _ := testServerWithDeps(t)

	mustCreateAdmin(t, st, "admin1", "adminpass123")
	loginUser(t, admin, "admin1", "adminpass123")

	user := mustSignInNewUser(t, srv.URL, admin, "user1")

	const path = "/api/schedule-check?timezone=America/New_York&schedule="

	if resp, body := user.do(t, http.MethodGet, path+"0+9+*+*+*&schedule=30+9+*+*+*", nil); resp.StatusCode != http.StatusOK ||
		body["shortest_gap_seconds"] != 1800.0 {
		t.Errorf("two schedules = %d %v, want a gap of half an hour", resp.StatusCode, body)
	}

	if _, body := user.do(t, http.MethodGet, path+"0+9+30+2+*", nil); body["shortest_gap_seconds"] != nil {
		t.Errorf("a schedule that never comes = %v, want null", body)
	}

	for name, bad := range map[string]string{
		"invalid schedule": path + "nonsense",
		"no schedule":      "/api/schedule-check?timezone=UTC",
		"unknown timezone": "/api/schedule-check?timezone=Nowhere&schedule=0+9+*+*+*",
	} {
		if resp, _ := user.do(t, http.MethodGet, bad, nil); resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s = %d, want 400", name, resp.StatusCode)
		}
	}

	if resp, _ := (&client{base: srv.URL, jar: map[string]string{}}).do(t, http.MethodGet, path+"0+9+*+*+*", nil); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("without a session = %d, want 401", resp.StatusCode)
	}
}
