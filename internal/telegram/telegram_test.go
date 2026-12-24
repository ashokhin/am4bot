package telegram

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestClientCallsTheAPI(t *testing.T) {
	var path, body string

	answer := `{"ok":true,"result":[{"update_id":5,"message":{"chat":{"id":7,"type":"private"},"text":"hi"}}]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		path, body = r.URL.Path, string(raw)
		_, _ = io.WriteString(w, answer)
	}))
	defer srv.Close()

	c := NewClient(srv.URL+"/", "1:token")

	updates, err := c.GetUpdates(context.Background(), 5)
	if err != nil || len(updates) != 1 || updates[0].Message.Chat.ID != 7 {
		t.Fatalf("GetUpdates() = %+v, %v", updates, err)
	}

	if path != "/bot1:token/getUpdates" || !strings.Contains(body, `"offset":5`) {
		t.Errorf("request was %s %s", path, body)
	}

	answer = `{"ok":false,"error_code":429,"description":"Too Many Requests","parameters":{"retry_after":3}}`

	var apiErr *Error
	if err := c.SendMessage(context.Background(), 7, "hi"); !errors.As(err, &apiErr) || apiErr.RetryAfter != 3*time.Second || ChatGone(err) {
		t.Errorf("SendMessage() error = %v, want a 429 to retry after 3 s", err)
	}

	answer = `{"ok":false,"error_code":403,"description":"Forbidden: bot was blocked by the user"}`
	if err := c.SendMessage(context.Background(), 7, "hi"); !ChatGone(err) {
		t.Errorf("ChatGone(%v) = false, want true", err)
	}
}

func TestErrorsDoNotRevealTheToken(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	notJSON := NewClient(srv.URL, "1:secret")

	_, err := notJSON.GetMe(context.Background())
	if err == nil || strings.Contains(err.Error(), "secret") {
		t.Errorf("not a JSON answer: error = %v", err)
	}

	srv.Close()

	for _, c := range []*Client{notJSON, NewClient("://bad", "1:secret"), NewClient(srv.URL, "1:secret\n")} {
		if _, err := c.GetMe(context.Background()); err == nil || strings.Contains(err.Error(), "secret") {
			t.Errorf("error = %v, want one without the token", err)
		}
	}
}
