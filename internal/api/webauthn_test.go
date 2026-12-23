package api

import (
	"strconv"
	"testing"
	"time"

	"github.com/go-webauthn/webauthn/webauthn"
)

func TestWebAuthnSessionsTakeIsOneShot(t *testing.T) {
	s := newWebAuthnSessions()

	if !s.put("flow", &webauthn.SessionData{Challenge: "c"}) {
		t.Fatal("put() = false on an empty store")
	}

	got, ok := s.take("flow")
	if !ok || got.Challenge != "c" {
		t.Fatalf("take() = %+v, %v; want the stored session", got, ok)
	}

	if _, ok := s.take("flow"); ok {
		t.Fatal("second take() found the session again; a ceremony must be one-shot")
	}
}

func TestWebAuthnSessionsExpire(t *testing.T) {
	s := newWebAuthnSessions()
	s.put("flow", &webauthn.SessionData{})

	s.byKey["flow"] = webAuthnSessionEntry{expires: time.Now().Add(-time.Second)}

	if _, ok := s.take("flow"); ok {
		t.Fatal("take() returned an expired session")
	}
}

// Discoverable login's Begin step is unauthenticated, so the store must
// refuse to grow past its cap instead of letting a request loop exhaust
// memory.
func TestWebAuthnSessionsAreCapped(t *testing.T) {
	s := newWebAuthnSessions()

	for i := range maxWebAuthnSessions {
		if !s.put(strconv.Itoa(i), &webauthn.SessionData{}) {
			t.Fatalf("put() refused entry %d, below the cap of %d", i, maxWebAuthnSessions)
		}
	}

	if s.put("one-too-many", &webauthn.SessionData{}) {
		t.Fatal("put() accepted a new key past maxWebAuthnSessions")
	}

	if !s.put("0", &webauthn.SessionData{Challenge: "replaced"}) {
		t.Fatal("put() refused to replace an existing key at the cap")
	}

	// Once entries expire, room frees up again.
	for k, e := range s.byKey {
		e.expires = time.Now().Add(-time.Second)
		s.byKey[k] = e
	}

	if !s.put("after-expiry", &webauthn.SessionData{}) {
		t.Fatal("put() still refused after every entry expired")
	}
}
