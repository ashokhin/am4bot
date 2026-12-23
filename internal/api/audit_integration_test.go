//go:build integration

package api

import (
	"net/http"
	"strconv"
	"testing"
)

func TestAdminReadsTheAuditLog(t *testing.T) {
	f := newSecurityFixture(t, func(*ServerOptions) {})

	if resp, _ := f.admin.do(t, "POST", "/api/admin/users/"+f.userUUID+"/disable", nil); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("disabling user1 status = %d, want 204", resp.StatusCode)
	}

	resp, body := f.admin.do(t, "GET", "/api/admin/audit?limit=1", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/admin/audit status = %d, want 200", resp.StatusCode)
	}

	events, _ := body["events"].([]any)
	if len(events) != 1 {
		t.Fatalf("events = %v, want exactly 1 with limit=1", body["events"])
	}

	latest, _ := events[0].(map[string]any)
	if latest["action"] != "disable_user" || latest["actor_login"] != "admin" ||
		latest["target"] != f.userUUID || latest["target_login"] != "user1" {
		t.Fatalf("latest event = %v, want admin's disable_user on user1", latest)
	}

	next, _ := body["next_before"].(float64)
	if next == 0 {
		t.Fatal("next_before = 0, want the id to page further back from")
	}

	// Older events: user1's own forced password change and the admin's
	// earlier actions are all there.
	resp, body = f.admin.do(t, "GET", "/api/admin/audit?limit=200&before="+strconv.FormatInt(int64(next), 10), nil)
	older, _ := body["events"].([]any)
	if resp.StatusCode != http.StatusOK || len(older) == 0 || body["next_before"] != float64(0) {
		t.Fatalf("older page = %d %v, want older events and no further page", resp.StatusCode, body)
	}

	for _, bad := range []string{"?limit=0", "?limit=201", "?limit=x", "?before=-1", "?before=x"} {
		if resp, _ := f.admin.do(t, "GET", "/api/admin/audit"+bad, nil); resp.StatusCode != http.StatusBadRequest {
			t.Errorf("GET /api/admin/audit%s status = %d, want 400", bad, resp.StatusCode)
		}
	}

	// user1 is disabled now; a fresh regular user must be refused.
	if resp, _ := f.admin.do(t, "POST", "/api/admin/users/"+f.userUUID+"/enable", nil); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("re-enabling user1 status = %d, want 204", resp.StatusCode)
	}

	user := &client{base: f.base, jar: map[string]string{}}
	loginUser(t, user, "user1", "userpass123")

	if resp, _ := user.do(t, "GET", "/api/admin/audit", nil); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("non-admin GET /api/admin/audit status = %d, want 403", resp.StatusCode)
	}

	// Deleting an account still names it in the trail.
	if resp, _ := f.admin.do(t, "DELETE", "/api/admin/users/"+f.userUUID, nil); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("deleting user1 status = %d, want 204", resp.StatusCode)
	}

	_, body = f.admin.do(t, "GET", "/api/admin/audit?limit=1", nil)
	events, _ = body["events"].([]any)
	deleted, _ := events[0].(map[string]any)
	if deleted["action"] != "delete_user" || deleted["target_login"] != "user1" || deleted["target_exists"] != false {
		t.Fatalf("delete event = %v, want delete_user naming user1, target_exists false", deleted)
	}
}
