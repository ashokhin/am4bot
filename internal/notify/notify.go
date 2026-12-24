// Package notify tells users about their nodes in Telegram. It is strictly
// opt-in: a user gets messages only after asking for a link in Settings and
// pressing Start in the chat it opens.
package notify

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/ashokhin/am4bot/internal/store"
	"github.com/ashokhin/am4bot/internal/telegram"
)

const (
	// linkTTL is how long a link stays usable.
	linkTTL = 15 * time.Minute
	// maxPendingLinks bounds the links waiting to be used, all users together.
	maxPendingLinks = 1000
	// maxQueuedMessages bounds the messages waiting to be sent.
	maxQueuedMessages = 200
	// sendAttempts is how many times one message is tried.
	sendAttempts = 5
	// maxRetryDelay bounds the wait between attempts.
	maxRetryDelay = time.Minute
	// maxMessageLength is Telegram's own limit, in characters.
	maxMessageLength = 4096
)

// ErrNotReady is returned by Link until Telegram has told the bot's name.
var ErrNotReady = errors.New("notify: telegram can't be reached yet")

// pendingLink is a link nobody has used yet.
type pendingLink struct {
	userID   int64
	login    string
	language string
	expires  time.Time
}

// message is one text on its way to a user.
type message struct {
	link store.TelegramLink
	text string
}

// Notifier sends the notifications and answers people writing to the bot.
type Notifier struct {
	store *store.Store
	bot   *telegram.Client
	// nodeURL returns the address of a node's page, empty if unknown.
	nodeURL func(nodeID int64) string
	queue   chan message
	// retryDelay is the first wait after a failed request.
	retryDelay time.Duration

	mu      sync.Mutex
	botName string
	pending map[string]pendingLink
}

// New returns a Notifier. Nothing is sent or answered until Run.
func New(st *store.Store, bot *telegram.Client, nodeURL func(nodeID int64) string) *Notifier {
	return &Notifier{
		store:      st,
		bot:        bot,
		nodeURL:    nodeURL,
		queue:      make(chan message, maxQueuedMessages),
		retryDelay: 2 * time.Second,
		pending:    make(map[string]pendingLink),
	}
}

// Link returns an address that connects the chat it is opened in to the user.
// It works once, for linkTTL; the user's earlier links stop working.
func (n *Notifier) Link(userID int64, login, language string) (string, error) {
	n.mu.Lock()
	defer n.mu.Unlock()

	if n.botName == "" {
		return "", ErrNotReady
	}

	now := time.Now()

	for code, p := range n.pending {
		if p.userID == userID || now.After(p.expires) {
			delete(n.pending, code)
		}
	}

	if len(n.pending) >= maxPendingLinks {
		return "", errors.New("notify: too many unused links")
	}

	code := rand.Text()
	n.pending[code] = pendingLink{userID: userID, login: login, language: SupportedLanguage(language), expires: now.Add(linkTTL)}

	return fmt.Sprintf("https://t.me/%s?start=%s", n.botName, code), nil
}

// takeLink returns what code stands for and makes it unusable.
func (n *Notifier) takeLink(code string) (pendingLink, bool) {
	n.mu.Lock()
	defer n.mu.Unlock()

	p, ok := n.pending[code]
	delete(n.pending, code)

	return p, ok && time.Now().Before(p.expires)
}

// RunReported looks at a run node has just reported and, if a service has
// started or stopped failing with it, queues a message to the owner.
func (n *Notifier) RunReported(ctx context.Context, node *store.Node) error {
	link, err := n.store.GetTelegramLink(ctx, node.UserID)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}

	if err != nil {
		return err
	}

	runs, err := n.store.ListNodeRuns(ctx, node.ID, 0, historyNeeded)
	if err != nil {
		return err
	}

	list := changes(runs, node.Services)
	if len(list) == 0 {
		return nil
	}

	select {
	case n.queue <- message{link: *link, text: changesMessage(link.Language, node.Name, n.nodeURL(node.ID), list)}:
		return nil
	default:
		return errors.New("notify: too many unsent messages, dropping one")
	}
}

// Run sends queued messages and answers incoming ones until ctx ends.
func (n *Notifier) Run(ctx context.Context) {
	var wg sync.WaitGroup

	wg.Go(func() { n.sendQueued(ctx) })
	wg.Go(func() { n.answer(ctx) })
	wg.Wait()
}

// sendQueued sends the queued messages one by one.
func (n *Notifier) sendQueued(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case m := <-n.queue:
			n.deliver(ctx, m)
		}
	}
}

// deliver sends one message, repeating it while Telegram can't take it. A
// chat that is gone is unlinked: its owner has blocked the bot.
func (n *Notifier) deliver(ctx context.Context, m message) {
	text := []rune(m.text)
	if len(text) > maxMessageLength {
		text = text[:maxMessageLength]
	}

	delay := n.retryDelay

	for attempt := 1; ; attempt++ {
		err := n.bot.SendMessage(ctx, m.link.ChatID, string(text))
		if err == nil || ctx.Err() != nil {
			return
		}

		if telegram.ChatGone(err) {
			slog.Info("telegram chat is gone, unlinking it", "user_id", m.link.UserID)

			if _, err := n.store.DeleteTelegramLinksByChat(ctx, m.link.ChatID); err != nil {
				slog.Error("unlinking telegram chat", "error", err)
			}

			return
		}

		if attempt == sendAttempts {
			slog.Error("telegram message not sent", "user_id", m.link.UserID, "error", err)

			return
		}

		if !n.waitToRetry(ctx, err, &delay) {
			return
		}
	}
}

// waitToRetry waits as long as err asks for, or delay, which it doubles. It
// returns false when ctx ended.
func (n *Notifier) waitToRetry(ctx context.Context, err error, delay *time.Duration) bool {
	wait := *delay
	*delay = min(2**delay, maxRetryDelay)

	var apiErr *telegram.Error
	if errors.As(err, &apiErr) && apiErr.RetryAfter > 0 {
		wait = min(apiErr.RetryAfter, maxRetryDelay)
	}

	select {
	case <-ctx.Done():
		return false
	case <-time.After(wait):
		return true
	}
}

// answer learns the bot's name, then handles what people write to it.
func (n *Notifier) answer(ctx context.Context) {
	delay := n.retryDelay

	for {
		me, err := n.bot.GetMe(ctx)
		if err == nil {
			n.mu.Lock()
			n.botName = me.Username
			n.mu.Unlock()

			slog.Info("telegram notifications are on", "bot", me.Username)

			break
		}

		if ctx.Err() != nil {
			return
		}

		slog.Error("telegram bot not reachable", "error", err)

		if !n.waitToRetry(ctx, err, &delay) {
			return
		}
	}

	delay = n.retryDelay

	var offset int64

	for ctx.Err() == nil {
		updates, err := n.bot.GetUpdates(ctx, offset)
		if err != nil {
			if ctx.Err() != nil {
				return
			}

			slog.Warn("reading telegram messages", "error", err)

			if !n.waitToRetry(ctx, err, &delay) {
				return
			}

			continue
		}

		delay = n.retryDelay

		for _, u := range updates {
			offset = max(offset, u.ID+1)

			// only a private chat: a link opened in a group would tell all of it
			if u.Message != nil && u.Message.Chat.Type == "private" {
				n.handleMessage(ctx, u.Message)
			}
		}
	}
}

// handleMessage answers one message.
func (n *Notifier) handleMessage(ctx context.Context, m *telegram.Message) {
	command, argument, _ := strings.Cut(strings.TrimSpace(m.Text), " ")

	var reply string

	switch {
	case command == "/start" && argument != "":
		p, ok := n.takeLink(strings.TrimSpace(argument))
		if !ok {
			reply = bothLanguages(func(t texts) string { return t.linkExpired })

			break
		}

		if err := n.store.SetTelegramLink(ctx, p.userID, m.Chat.ID, p.language); err != nil {
			slog.Error("linking telegram chat", "user_id", p.userID, "error", err)

			return
		}

		slog.Info("telegram chat linked", "user_id", p.userID)

		reply = fmt.Sprintf(languages[p.language].linked, p.login)
	case command == "/stop":
		count, err := n.store.DeleteTelegramLinksByChat(ctx, m.Chat.ID)
		if err != nil {
			slog.Error("unlinking telegram chat", "error", err)

			return
		}

		reply = bothLanguages(func(t texts) string {
			if count == 0 {
				return t.notLinked
			}

			return t.unlinked
		})
	default:
		reply = bothLanguages(func(t texts) string { return t.help })
	}

	if err := n.bot.SendMessage(ctx, m.Chat.ID, reply); err != nil {
		slog.Warn("answering in telegram", "error", err)
	}
}

// bothLanguages is a text for somebody whose language isn't known.
func bothLanguages(text func(texts) string) string {
	return text(languages["en"]) + "\n\n" + text(languages["ru"])
}
