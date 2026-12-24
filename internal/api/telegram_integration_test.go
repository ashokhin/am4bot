//go:build integration

package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ashokhin/am4bot/internal/notify"
	"github.com/ashokhin/am4bot/internal/runreport"
	"github.com/ashokhin/am4bot/internal/store"
	"github.com/ashokhin/am4bot/internal/telegram"
)

// sentMessage is what fakeTelegram was asked to send.
type sentMessage struct {
	ChatID int64  `json:"chat_id"`
	Text   string `json:"text"`
}

// fakeTelegram is a Bot API server with one bot named test_bot.
type fakeTelegram struct {
	*httptest.Server
	// incoming holds texts people write to the bot, from chat 42.
	incoming chan string
	sent     chan sentMessage
	// blocked makes sending fail as if the person had blocked the bot.
	blocked chan bool
}

// newFakeTelegram starts a fakeTelegram for the length of the test.
func newFakeTelegram(t *testing.T) *fakeTelegram {
	t.Helper()

	f := &fakeTelegram{incoming: make(chan string, 10), sent: make(chan sentMessage, 10), blocked: make(chan bool, 1)}
	id := 0

	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/getMe"):
			fmt.Fprint(w, `{"ok":true,"result":{"username":"test_bot"}}`)
		case strings.HasSuffix(r.URL.Path, "/getUpdates"):
			select {
			case text := <-f.incoming:
				id++
				chatType := "private"

				if strings.HasPrefix(text, "group:") {
					chatType, text = "group", strings.TrimPrefix(text, "group:")
				}

				fmt.Fprintf(w, `{"ok":true,"result":[{"update_id":%d,"message":{"chat":{"id":42,"type":%q},"text":%q}}]}`, id, chatType, text)
			case <-r.Context().Done():
			case <-time.After(50 * time.Millisecond):
				fmt.Fprint(w, `{"ok":true,"result":[]}`)
			}
		case strings.HasSuffix(r.URL.Path, "/sendMessage"):
			select {
			case <-f.blocked:
				fmt.Fprint(w, `{"ok":false,"error_code":403,"description":"Forbidden: bot was blocked by the user"}`)

				return
			default:
			}

			var m sentMessage
			_ = json.NewDecoder(r.Body).Decode(&m)
			f.sent <- m

			fmt.Fprint(w, `{"ok":true,"result":{}}`)
		}
	}))
	t.Cleanup(f.Close)

	return f
}

// wantMessage waits for the next message and checks it holds every text.
func (f *fakeTelegram) wantMessage(t *testing.T, texts ...string) {
	t.Helper()

	select {
	case m := <-f.sent:
		for _, text := range texts {
			if m.ChatID != 42 || !strings.Contains(m.Text, text) {
				t.Fatalf("message to %d = %q, want one with %q to 42", m.ChatID, m.Text, text)
			}
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("no message with %q", texts)
	}
}

func TestTelegramNotificationsAreOptIn(t *testing.T) {
	tg := newFakeTelegram(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})

	srv, admin, st, enc := testServerWithStoreOptions(t, func(st *store.Store, opts *ServerOptions) {
		opts.Notifier = notify.New(st, telegram.NewClient(tg.URL, "1:token"), func(id int64) string {
			return fmt.Sprintf("https://example.com/nodes/%d", id)
		})

		go func() {
			defer close(done)

			opts.Notifier.Run(ctx)
		}()
	})
	defer func() { cancel(); <-done }()

	mustCreateAdmin(t, st, "admin1", "adminpass123")
	loginUser(t, admin, "admin1", "adminpass123")

	owner := mustSignInNewUser(t, srv.URL, admin, "owner1")
	id := mustGiveFirstNodeToken(t, st, enc, "owner1", "node-token")

	user, err := st.GetUserByLogin(context.Background(), "owner1")
	if err != nil {
		t.Fatal(err)
	}

	services := []string{"hubs"}
	if _, err := st.UpdateNode(context.Background(), user.ID, id, store.UpdateNodeParams{Services: &services}); err != nil {
		t.Fatal(err)
	}

	report := func(times int, failures ...runreport.Failure) {
		t.Helper()

		for range times {
			if status := postRun(t, srv.URL, id, "node-token", runreport.Report{StartedAt: time.Now(), Failures: failures}); status != http.StatusNoContent {
				t.Fatalf("reporting a run = %d", status)
			}
		}
	}

	linked := func(want bool) {
		t.Helper()

		// the bot answers before or after the test looks
		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			_, body := owner.do(t, http.MethodGet, "/api/me/telegram", nil)
			if body["available"] == true && body["linked"] == want {
				return
			}

			if time.Now().After(deadline) {
				t.Fatalf("telegram status = %v, want linked %v", body, want)
			}
		}
	}

	linked(false)

	// nobody asked for messages: a broken service sends none
	hubsFailed := runreport.Failure{Service: "hubs", Error: "timed out"}
	report(3, hubsFailed)
	report(1)

	if len(tg.sent) != 0 {
		t.Fatal("a user who never linked Telegram got a message")
	}

	link := func() string {
		t.Helper()

		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			resp, body := owner.do(t, http.MethodPost, "/api/me/telegram/link", map[string]any{"language": "ru"})
			if resp.StatusCode == http.StatusOK {
				code, ok := strings.CutPrefix(body["url"].(string), "https://t.me/test_bot?start=")
				if !ok || len(code) < 20 {
					t.Fatalf("link = %v", body)
				}

				return code
			}

			if time.Now().After(deadline) {
				t.Fatalf("no link: %d %v", resp.StatusCode, body)
			}
		}
	}

	old, code := link(), link()

	linked(false)

	tg.incoming <- "/start " + old
	tg.wantMessage(t, "expired")

	tg.incoming <- "group:/start " + code
	tg.incoming <- "hello"
	tg.wantMessage(t, "Settings")
	linked(false)

	tg.incoming <- "/start " + code
	tg.wantMessage(t, "owner1", "подключён")
	linked(true)

	tg.incoming <- "/start " + code
	tg.wantMessage(t, "expired")

	report(3, hubsFailed)
	tg.wantMessage(t, "hubs", "3 прогона подряд", "timed out", fmt.Sprintf("https://example.com/nodes/%d", id))
	report(1)
	tg.wantMessage(t, "hubs", "снова работает")
	report(2, runreport.Failure{Service: "sign_in", Error: "auth failed"})
	tg.wantMessage(t, "не смог войти", "auth failed")

	tg.incoming <- "/stop"
	tg.wantMessage(t, "won't write")
	linked(false)

	// blocking the bot unlinks the chat as well
	tg.incoming <- "/start " + link()
	tg.wantMessage(t, "подключён")

	tg.blocked <- true

	report(1)
	linked(false)

	tg.incoming <- "/start " + link()
	tg.wantMessage(t, "подключён")

	if resp, _ := owner.do(t, http.MethodDelete, "/api/me/telegram", nil); resp.StatusCode != http.StatusNoContent {
		t.Errorf("disconnecting = %d, want 204", resp.StatusCode)
	}

	linked(false)

	if resp, _ := admin.do(t, http.MethodPost, "/api/me/telegram/link", map[string]any{"language": "en"}); resp.StatusCode != http.StatusForbidden {
		t.Errorf("an admin's link = %d, want 403: they have no nodes", resp.StatusCode)
	}
}

func TestTelegramWithoutABot(t *testing.T) {
	srv, admin, st, _ := testServerWithDeps(t)

	mustCreateAdmin(t, st, "admin1", "adminpass123")
	loginUser(t, admin, "admin1", "adminpass123")

	user := mustSignInNewUser(t, srv.URL, admin, "user1")

	if _, body := user.do(t, http.MethodGet, "/api/me/telegram", nil); body["available"] != false {
		t.Errorf("status = %v, want unavailable", body)
	}

	if resp, _ := user.do(t, http.MethodPost, "/api/me/telegram/link", map[string]any{"language": "en"}); resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("link = %d, want 503", resp.StatusCode)
	}
}
