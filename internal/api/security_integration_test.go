//go:build integration

package api

import (
	"database/sql"
	"net"
	"net/http"
	"os"
	"testing"

	"github.com/ashokhin/am4bot/internal/store"
	"github.com/ashokhin/am4bot/internal/store/storetest"
)

// Each test here replays one attack from the security review against a
// real server and database, and asserts it no longer works.

// securityFixture is an admin and a regular user, both signed in.
type securityFixture struct {
	st       *store.Store
	base     string
	admin    *client
	user     *client
	userUUID string
}

func newSecurityFixture(t *testing.T, adjust func(*ServerOptions)) securityFixture {
	t.Helper()

	srv, admin, st, _ := testServerWithOptions(t, adjust)
	mustCreateAdmin(t, st, "admin", "adminpass123")
	loginUser(t, admin, "admin", "adminpass123")

	resp, created := admin.do(t, "POST", "/api/admin/users", createUserRequest{Login: "user1", Password: "userpass123"})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("creating user1 status = %d, want 201", resp.StatusCode)
	}

	user := &client{base: srv.URL, jar: map[string]string{}}
	loginUser(t, user, "user1", "userpass123")

	return securityFixture{st: st, base: srv.URL, admin: admin, user: user, userUUID: created["uuid"].(string)}
}

// stolenCopy returns a client holding a copy of c's current session
// cookie, as an attacker who lifted it would.
func stolenCopy(c *client) *client {
	return &client{base: c.base, jar: map[string]string{sessionCookieName: c.jar[sessionCookieName]}}
}

func TestStolenSessionStopsWorkingAfterLogout(t *testing.T) {
	f := newSecurityFixture(t, func(*ServerOptions) {})
	thief := stolenCopy(f.user)

	if resp, _ := thief.do(t, "GET", "/api/nodes", nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("stolen cookie before logout status = %d, want 200", resp.StatusCode)
	}

	if resp, _ := f.user.do(t, "POST", "/api/auth/logout", nil); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("logout status = %d, want 204", resp.StatusCode)
	}

	if resp, _ := thief.do(t, "GET", "/api/nodes", nil); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("stolen cookie after logout status = %d, want 401", resp.StatusCode)
	}
}

func TestPasswordChangeSignsOutOtherSessionsOnly(t *testing.T) {
	f := newSecurityFixture(t, func(*ServerOptions) {})

	other := &client{base: f.base, jar: map[string]string{}}
	loginUser(t, other, "user1", "userpass123")

	resp, _ := f.user.do(t, "PUT", "/api/me/password", setPasswordRequest{CurrentPassword: "userpass123", NewPassword: "brand-new-pass"})
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("password change status = %d, want 204", resp.StatusCode)
	}

	if resp, _ := other.do(t, "GET", "/api/nodes", nil); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("other session after password change status = %d, want 401", resp.StatusCode)
	}

	if resp, _ := f.user.do(t, "GET", "/api/nodes", nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("the session that changed the password status = %d, want 200 (it stays signed in)", resp.StatusCode)
	}
}

func TestAdminPasswordResetSignsOutEverySession(t *testing.T) {
	f := newSecurityFixture(t, func(*ServerOptions) {})
	thief := stolenCopy(f.user)

	resp, _ := f.admin.do(t, "POST", "/api/admin/users/"+f.userUUID+"/reset-password", resetUserPasswordRequest{Password: "temporary-pass"})
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("admin reset status = %d, want 204", resp.StatusCode)
	}

	for name, c := range map[string]*client{"owner": f.user, "thief": thief} {
		if resp, _ := c.do(t, "GET", "/api/nodes", nil); resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("%s's session after admin reset status = %d, want 401", name, resp.StatusCode)
		}
	}
}

// An admin-issued (or bootstrap) password must not grant API access
// beyond changing it: the forced change used to be enforced only by the UI.
func TestMustChangePasswordIsEnforcedByTheAPI(t *testing.T) {
	f := newSecurityFixture(t, func(*ServerOptions) {})

	f.admin.do(t, "POST", "/api/admin/users", createUserRequest{Login: "newcomer", Password: "issued-by-admin"})

	c := &client{base: f.base, jar: map[string]string{}}
	resp, body := c.do(t, "POST", "/api/auth/login", loginRequest{Login: "newcomer", Password: "issued-by-admin"})
	if resp.StatusCode != http.StatusOK || body["must_change_password"] != true {
		t.Fatalf("login with issued password = %d %v, want 200 with must_change_password", resp.StatusCode, body)
	}

	for _, r := range []struct{ method, path string }{
		{"GET", "/api/nodes"},
		{"POST", "/api/nodes"},
		{"GET", "/api/me/login-activity"},
		{"POST", "/api/me/passkeys/register/begin"},
	} {
		if resp, _ := c.do(t, r.method, r.path, map[string]any{}); resp.StatusCode != http.StatusForbidden {
			t.Fatalf("%s %s before the forced change status = %d, want 403", r.method, r.path, resp.StatusCode)
		}
	}

	if resp, _ := c.do(t, "GET", "/api/me", nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/me before the forced change status = %d, want 200", resp.StatusCode)
	}

	resp, _ = c.do(t, "PUT", "/api/me/password", setPasswordRequest{CurrentPassword: "issued-by-admin", NewPassword: "chosen-by-me-1"})
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("forced change status = %d, want 204", resp.StatusCode)
	}

	if resp, _ := c.do(t, "GET", "/api/nodes", nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/nodes after the forced change status = %d, want 200", resp.StatusCode)
	}
}

// A stolen session must not be able to take the account over by setting a
// new password.
func TestPasswordChangeRequiresCurrentPassword(t *testing.T) {
	f := newSecurityFixture(t, func(*ServerOptions) {})
	thief := stolenCopy(f.user)

	resp, _ := thief.do(t, "PUT", "/api/me/password", setPasswordRequest{NewPassword: "attacker-owns-it"})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("password change without the current password status = %d, want 403", resp.StatusCode)
	}

	if resp, _ := (&client{base: f.base, jar: map[string]string{}}).do(t, "POST", "/api/auth/login", loginRequest{Login: "user1", Password: "userpass123"}); resp.StatusCode != http.StatusOK {
		t.Fatalf("owner login after the failed takeover status = %d, want 200", resp.StatusCode)
	}
}

// A session older than recentSignInWindow must not be able to add a
// passkey (a credential that would outlive any password reset) without
// the account password.
func TestAddingPasskeyToAnOldSessionNeedsThePassword(t *testing.T) {
	f := newSecurityFixture(t, func(o *ServerOptions) { o.PublicOrigin = "http://localhost" })

	if resp, _ := f.user.do(t, "POST", "/api/me/passkeys/register/begin", nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("passkey begin right after sign-in status = %d, want 200", resp.StatusCode)
	}

	// Age every session past the window.
	if err := ageSessions(t); err != nil {
		t.Fatalf("aging sessions: %v", err)
	}

	thief := stolenCopy(f.user)

	if resp, _ := thief.do(t, "POST", "/api/me/passkeys/register/begin", nil); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("passkey begin on an old session without password status = %d, want 403", resp.StatusCode)
	}

	if resp, _ := thief.do(t, "POST", "/api/me/passkeys/register/begin", passkeyRegisterBeginRequest{Password: "guess"}); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("passkey begin with a wrong password status = %d, want 403", resp.StatusCode)
	}

	if resp, _ := f.user.do(t, "POST", "/api/me/passkeys/register/begin", passkeyRegisterBeginRequest{Password: "userpass123"}); resp.StatusCode != http.StatusOK {
		t.Fatalf("passkey begin with the right password status = %d, want 200", resp.StatusCode)
	}
}

// ageSessions backdates every session's sign-in time past
// recentSignInWindow.
func ageSessions(t *testing.T) error {
	t.Helper()

	db, err := sql.Open("pgx", os.Getenv(storetest.DSNEnvVar))
	if err != nil {
		return err
	}
	defer db.Close()

	_, err = db.Exec(`UPDATE sessions SET created_at = created_at - interval '1 hour'`)

	return err
}

// Knowing a login must not be enough to lock its owner out: failures from
// the attacker's IP ban that login only from that IP.
func TestFailedLoginsFromOneIPDontLockTheOwnerOut(t *testing.T) {
	_, loopback, _ := net.ParseCIDR("127.0.0.1/32")
	f := newSecurityFixture(t, func(o *ServerOptions) { o.TrustedProxies = []*net.IPNet{loopback} })

	attacker := &client{base: f.base, jar: map[string]string{}, headers: map[string]string{"X-Forwarded-For": "203.0.113.66"}}
	for range maxFailedLoginAttempts {
		attacker.do(t, "POST", "/api/auth/login", loginRequest{Login: "admin", Password: "guess"})
	}

	resp, _ := attacker.do(t, "POST", "/api/auth/login", loginRequest{Login: "admin", Password: "adminpass123"})
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("attacker's IP after %d failures status = %d, want 429", maxFailedLoginAttempts, resp.StatusCode)
	}

	owner := &client{base: f.base, jar: map[string]string{}, headers: map[string]string{"X-Forwarded-For": "198.51.100.7"}}
	resp, _ = owner.do(t, "POST", "/api/auth/login", loginRequest{Login: "admin", Password: "adminpass123"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("owner from another IP status = %d, want 200 (not locked out by the attacker)", resp.StatusCode)
	}
}

func TestCrossSiteRequestsAreRejected(t *testing.T) {
	f := newSecurityFixture(t, func(*ServerOptions) {})

	crossSite := map[string]map[string]string{
		"Sec-Fetch-Site cross-site": {"Sec-Fetch-Site": "cross-site"},
		"Sec-Fetch-Site same-site":  {"Sec-Fetch-Site": "same-site"},
		"foreign Origin":            {"Origin": "https://attacker.example"},
	}
	for name, headers := range crossSite {
		f.user.headers = headers

		resp, body := f.user.do(t, "PUT", "/api/me/password", setPasswordRequest{CurrentPassword: "userpass123", NewPassword: "attackerpass1"})
		if resp.StatusCode != http.StatusForbidden || body["error"] != "cross-origin request rejected" {
			t.Errorf("%s: password change status = %d %v, want 403 cross-origin request rejected", name, resp.StatusCode, body)
		}

		if resp, _ := f.user.do(t, "POST", "/api/auth/logout", nil); resp.StatusCode != http.StatusForbidden {
			t.Errorf("%s: logout status = %d, want 403", name, resp.StatusCode)
		}

		// Reads stay allowed: they change nothing.
		if resp, _ := f.user.do(t, "GET", "/api/me", nil); resp.StatusCode != http.StatusOK {
			t.Errorf("%s: GET /api/me status = %d, want 200", name, resp.StatusCode)
		}
	}

	// The app's own pages send same-origin requests, which pass.
	f.user.headers = map[string]string{"Sec-Fetch-Site": "same-origin", "Origin": f.base}

	resp, _ := f.user.do(t, "PUT", "/api/me/password", setPasswordRequest{CurrentPassword: "userpass123", NewPassword: "userpass456"})
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("same-origin password change status = %d, want 204", resp.StatusCode)
	}
}

func TestPublicOriginIsTrustedBehindAHostRewritingProxy(t *testing.T) {
	// The trailing slash is what copying the address from a browser gives.
	f := newSecurityFixture(t, func(o *ServerOptions) { o.PublicOrigin = "https://bot.example/" })

	// A reverse proxy that rewrites Host leaves the browser's Origin
	// pointing at the public hostname, not the one the server sees.
	f.user.headers = map[string]string{"Origin": "https://bot.example"}

	if resp, _ := f.user.do(t, "PUT", "/api/me/display-name", map[string]string{"display_name": "Someone"}); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("request from the configured public origin status = %d, want 204", resp.StatusCode)
	}
}

// Sign-in is usernameless, so a passkey is only usable if the
// authenticator stores it as a discoverable credential; registration has
// to ask for that, or a security key registers a passkey that can never
// sign in.
func TestPasskeyRegistrationRequiresADiscoverableCredential(t *testing.T) {
	f := newSecurityFixture(t, func(o *ServerOptions) { o.PublicOrigin = "http://localhost" })

	resp, body := f.user.do(t, "POST", "/api/me/passkeys/register/begin", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("passkey begin status = %d, want 200", resp.StatusCode)
	}

	publicKey, _ := body["publicKey"].(map[string]any)
	selection, _ := publicKey["authenticatorSelection"].(map[string]any)

	if selection["residentKey"] != "required" || selection["requireResidentKey"] != true {
		t.Fatalf("authenticatorSelection = %v, want residentKey required", selection)
	}
}
