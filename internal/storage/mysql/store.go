package mysql

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/SkrudjReal/robzi-robux-bot/internal/domain"
	_ "github.com/go-sql-driver/mysql"
)

var initStmts = []string{
	`CREATE TABLE IF NOT EXISTS users (
		id            BIGINT PRIMARY KEY,
		access_hash   BIGINT NOT NULL DEFAULT 0,
		username      VARCHAR(128) NOT NULL DEFAULT '',
		first_name    VARCHAR(255) NOT NULL DEFAULT '',
		last_name     VARCHAR(255) NOT NULL DEFAULT '',
		language_code VARCHAR(16) NOT NULL DEFAULT '',
		is_premium    BOOLEAN NOT NULL DEFAULT FALSE,
		is_admin      BOOLEAN NOT NULL DEFAULT FALSE,
		created_at    TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		updated_at    TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
	`CREATE TABLE IF NOT EXISTS chats (
		id          BIGINT PRIMARY KEY,
		access_hash BIGINT NOT NULL DEFAULT 0,
		kind        VARCHAR(32) NOT NULL,
		title       VARCHAR(255) NOT NULL DEFAULT '',
		username    VARCHAR(128) NOT NULL DEFAULT '',
		status      VARCHAR(32) NOT NULL DEFAULT 'active',
		added_by    BIGINT NOT NULL DEFAULT 0,
		joined_at   TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		updated_at  TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
		INDEX idx_chats_status (status)
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
}

type Store struct {
	db *sql.DB
}

func New(ctx context.Context, dsn string) (*Store, error) {
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		return nil, fmt.Errorf("mysql: open: %w", err)
	}
	db.SetMaxOpenConns(16)
	db.SetMaxIdleConns(4)
	db.SetConnMaxLifetime(10 * time.Minute)
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("mysql: ping: %w", err)
	}
	for _, stmt := range initStmts {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("mysql: migrate: %w", err)
		}
	}
	return &Store{db: db}, nil
}

func (s *Store) UpsertUser(ctx context.Context, u domain.User) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO users (id, access_hash, username, first_name, last_name, language_code, is_premium, is_admin)
		VALUES (?,?,?,?,?,?,?,?)
		ON DUPLICATE KEY UPDATE
			access_hash   = IF(VALUES(access_hash) <> 0, VALUES(access_hash), access_hash),
			username      = VALUES(username),
			first_name    = VALUES(first_name),
			last_name     = VALUES(last_name),
			language_code = IF(VALUES(language_code) <> '', VALUES(language_code), language_code),
			is_premium    = VALUES(is_premium),
			is_admin      = VALUES(is_admin),
			updated_at    = CURRENT_TIMESTAMP
	`, u.ID, u.AccessHash, u.Username, u.FirstName, u.LastName, u.LanguageCode, u.IsPremium, u.IsAdmin)
	return err
}

func (s *Store) GetUser(ctx context.Context, id int64) (domain.User, bool, error) {
	var u domain.User
	err := s.db.QueryRowContext(ctx, `
		SELECT id, access_hash, username, first_name, last_name, language_code, is_premium, is_admin, created_at, updated_at
		FROM users WHERE id = ?
	`, id).Scan(&u.ID, &u.AccessHash, &u.Username, &u.FirstName, &u.LastName, &u.LanguageCode, &u.IsPremium, &u.IsAdmin, &u.CreatedAt, &u.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.User{}, false, nil
	}
	return u, err == nil, err
}

func (s *Store) UpsertChat(ctx context.Context, c domain.Chat) error {
	if c.Status == "" {
		c.Status = domain.ChatStatusActive
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO chats (id, access_hash, kind, title, username, status, added_by)
		VALUES (?,?,?,?,?,?,?)
		ON DUPLICATE KEY UPDATE
			access_hash = IF(VALUES(access_hash) <> 0, VALUES(access_hash), access_hash),
			kind        = VALUES(kind),
			title       = IF(VALUES(title) <> '', VALUES(title), title),
			username    = IF(VALUES(username) <> '', VALUES(username), username),
			status      = VALUES(status),
			added_by    = IF(VALUES(added_by) <> 0, VALUES(added_by), added_by),
			updated_at  = CURRENT_TIMESTAMP
	`, c.ID, c.AccessHash, string(c.Kind), c.Title, c.Username, string(c.Status), c.AddedBy)
	return err
}

func (s *Store) SetChatStatus(ctx context.Context, chatID int64, status domain.ChatStatus) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO chats (id, kind, status)
		VALUES (?, 'group', ?)
		ON DUPLICATE KEY UPDATE status = VALUES(status), updated_at = CURRENT_TIMESTAMP
	`, chatID, string(status))
	return err
}

func (s *Store) GetChat(ctx context.Context, id int64) (domain.Chat, bool, error) {
	var c domain.Chat
	var kind, status string
	err := s.db.QueryRowContext(ctx, `
		SELECT id, access_hash, kind, title, username, status, added_by, joined_at, updated_at
		FROM chats WHERE id = ?
	`, id).Scan(&c.ID, &c.AccessHash, &kind, &c.Title, &c.Username, &status, &c.AddedBy, &c.JoinedAt, &c.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Chat{}, false, nil
	}
	c.Kind = domain.ChatKind(kind)
	c.Status = domain.ChatStatus(status)
	return c, err == nil, err
}

func (s *Store) ListActiveChats(ctx context.Context, limit int) ([]domain.Chat, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, access_hash, kind, title, username, status, added_by, joined_at, updated_at
		FROM chats WHERE status = 'active' ORDER BY updated_at DESC LIMIT ?
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Chat
	for rows.Next() {
		var c domain.Chat
		var kind, status string
		if err := rows.Scan(&c.ID, &c.AccessHash, &kind, &c.Title, &c.Username, &status, &c.AddedBy, &c.JoinedAt, &c.UpdatedAt); err != nil {
			return nil, err
		}
		c.Kind = domain.ChatKind(kind)
		c.Status = domain.ChatStatus(status)
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) Stats(ctx context.Context) (domain.Stats, error) {
	var st domain.Stats
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&st.Users); err != nil {
		return st, err
	}
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM chats WHERE status = 'active'`).Scan(&st.ActiveChats)
	return st, err
}

func (s *Store) Ping(ctx context.Context) error { return s.db.PingContext(ctx) }
func (s *Store) Close(context.Context) error    { return s.db.Close() }
