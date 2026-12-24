package store

import (
	"context"
	"fmt"
	"time"
)

// TelegramLink is the chat a user chose to be notified in.
type TelegramLink struct {
	UserID int64 `db:"user_id"`
	ChatID int64 `db:"chat_id"`
	// Language is the interface language the user had when linking.
	Language  string    `db:"language"`
	CreatedAt time.Time `db:"created_at"`
}

// SetTelegramLink links userID to a chat, replacing any earlier one.
func (s *Store) SetTelegramLink(ctx context.Context, userID, chatID int64, language string) error {
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO telegram_links (user_id, chat_id, language) VALUES ($1, $2, $3)
		ON CONFLICT (user_id) DO UPDATE SET chat_id = $2, language = $3, created_at = now()
	`, userID, chatID, language); err != nil {
		return fmt.Errorf("linking user %d to telegram: %w", userID, err)
	}

	return nil
}

// GetTelegramLink returns userID's link, ErrNotFound if there is none.
func (s *Store) GetTelegramLink(ctx context.Context, userID int64) (*TelegramLink, error) {
	var l TelegramLink

	if err := s.db.GetContext(ctx, &l,
		`SELECT user_id, chat_id, language, created_at FROM telegram_links WHERE user_id = $1`, userID); err != nil {
		return nil, wrapNotFound(err, "telegram link")
	}

	return &l, nil
}

// DeleteTelegramLink removes userID's link, if any.
func (s *Store) DeleteTelegramLink(ctx context.Context, userID int64) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM telegram_links WHERE user_id = $1`, userID); err != nil {
		return fmt.Errorf("unlinking user %d from telegram: %w", userID, err)
	}

	return nil
}

// DeleteTelegramLinksByChat removes every link to chatID and returns how many
// there were.
func (s *Store) DeleteTelegramLinksByChat(ctx context.Context, chatID int64) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM telegram_links WHERE chat_id = $1`, chatID)
	if err != nil {
		return 0, fmt.Errorf("unlinking a telegram chat: %w", err)
	}

	return res.RowsAffected()
}
