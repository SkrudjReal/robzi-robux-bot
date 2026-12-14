package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/SkrudjReal/robzi-robux-bot/internal/domain"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const initSchemaSQL = `
CREATE TABLE IF NOT EXISTS users (
    id            BIGINT PRIMARY KEY,
    access_hash   BIGINT NOT NULL DEFAULT 0,
    username      TEXT NOT NULL DEFAULT '',
    first_name    TEXT NOT NULL DEFAULT '',
    last_name     TEXT NOT NULL DEFAULT '',
    language_code TEXT NOT NULL DEFAULT '',
    is_premium    BOOLEAN NOT NULL DEFAULT FALSE,
    is_admin      BOOLEAN NOT NULL DEFAULT FALSE,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS chats (
    id          BIGINT PRIMARY KEY,
    access_hash BIGINT NOT NULL DEFAULT 0,
    kind        TEXT NOT NULL,
    title       TEXT NOT NULL DEFAULT '',
    username    TEXT NOT NULL DEFAULT '',
    status      TEXT NOT NULL DEFAULT 'active',
    added_by    BIGINT NOT NULL DEFAULT 0,
    joined_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_chats_status ON chats(status);
`

type Store struct {
	pool *pgxpool.Pool
}

func New(ctx context.Context, dsn string) (*Store, error) {
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("postgres: parse config: %w", err)
	}
	cfg.MaxConns = 16
	cfg.MinConns = 2
	cfg.MaxConnIdleTime = 5 * time.Minute

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("postgres: connect: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("postgres: ping: %w", err)
	}
	if _, err := pool.Exec(ctx, initSchemaSQL); err != nil {
		pool.Close()
		return nil, fmt.Errorf("postgres: migrate: %w", err)
	}
	return &Store{pool: pool}, nil
}

func (s *Store) UpsertUser(ctx context.Context, u domain.User) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO users (id, access_hash, username, first_name, last_name, language_code, is_premium, is_admin, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,NOW(),NOW())
		ON CONFLICT (id) DO UPDATE SET
			access_hash   = CASE WHEN EXCLUDED.access_hash <> 0 THEN EXCLUDED.access_hash ELSE users.access_hash END,
			username      = EXCLUDED.username,
			first_name    = EXCLUDED.first_name,
			last_name     = EXCLUDED.last_name,
			language_code = CASE WHEN EXCLUDED.language_code <> '' THEN EXCLUDED.language_code ELSE users.language_code END,
			is_premium    = EXCLUDED.is_premium,
			is_admin      = EXCLUDED.is_admin,
			updated_at    = NOW()
	`, u.ID, u.AccessHash, u.Username, u.FirstName, u.LastName, u.LanguageCode, u.IsPremium, u.IsAdmin)
	return err
}

func (s *Store) GetUser(ctx context.Context, id int64) (domain.User, bool, error) {
	var u domain.User
	err := s.pool.QueryRow(ctx, `
		SELECT id, access_hash, username, first_name, last_name, language_code, is_premium, is_admin, created_at, updated_at
		FROM users WHERE id = $1
	`, id).Scan(&u.ID, &u.AccessHash, &u.Username, &u.FirstName, &u.LastName, &u.LanguageCode, &u.IsPremium, &u.IsAdmin, &u.CreatedAt, &u.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.User{}, false, nil
	}
	return u, err == nil, err
}

func (s *Store) UpsertChat(ctx context.Context, c domain.Chat) error {
	if c.Status == "" {
		c.Status = domain.ChatStatusActive
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO chats (id, access_hash, kind, title, username, status, added_by, joined_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,NOW(),NOW())
		ON CONFLICT (id) DO UPDATE SET
			access_hash = CASE WHEN EXCLUDED.access_hash <> 0 THEN EXCLUDED.access_hash ELSE chats.access_hash END,
			kind        = EXCLUDED.kind,
			title       = CASE WHEN EXCLUDED.title <> '' THEN EXCLUDED.title ELSE chats.title END,
			username    = CASE WHEN EXCLUDED.username <> '' THEN EXCLUDED.username ELSE chats.username END,
			status      = EXCLUDED.status,
			added_by    = CASE WHEN EXCLUDED.added_by <> 0 THEN EXCLUDED.added_by ELSE chats.added_by END,
			updated_at  = NOW()
	`, c.ID, c.AccessHash, string(c.Kind), c.Title, c.Username, string(c.Status), c.AddedBy)
	return err
}

func (s *Store) SetChatStatus(ctx context.Context, chatID int64, status domain.ChatStatus) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO chats (id, kind, status, joined_at, updated_at)
		VALUES ($1, 'group', $2, NOW(), NOW())
		ON CONFLICT (id) DO UPDATE SET status = EXCLUDED.status, updated_at = NOW()
	`, chatID, string(status))
	return err
}

func (s *Store) GetChat(ctx context.Context, id int64) (domain.Chat, bool, error) {
	var c domain.Chat
	var kind, status string
	err := s.pool.QueryRow(ctx, `
		SELECT id, access_hash, kind, title, username, status, added_by, joined_at, updated_at
		FROM chats WHERE id = $1
	`, id).Scan(&c.ID, &c.AccessHash, &kind, &c.Title, &c.Username, &status, &c.AddedBy, &c.JoinedAt, &c.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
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
	rows, err := s.pool.Query(ctx, `
		SELECT id, access_hash, kind, title, username, status, added_by, joined_at, updated_at
		FROM chats WHERE status = 'active' ORDER BY updated_at DESC LIMIT $1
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
	err := s.pool.QueryRow(ctx, `
		SELECT
			(SELECT COUNT(*) FROM users),
			(SELECT COUNT(*) FROM chats WHERE status = 'active')
	`).Scan(&st.Users, &st.ActiveChats)
	return st, err
}

func (s *Store) Ping(ctx context.Context) error { return s.pool.Ping(ctx) }
func (s *Store) Close(context.Context) error    { s.pool.Close(); return nil }
