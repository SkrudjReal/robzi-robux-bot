package domain

import (
	"context"
	"time"
)

// ChatKind classifies Telegram peer types persisted in the database.
type ChatKind string

const (
	ChatPrivate    ChatKind = "private"
	ChatGroup      ChatKind = "group"
	ChatSupergroup ChatKind = "supergroup"
	ChatChannel    ChatKind = "channel"
)

// ChatStatus tracks bot membership lifecycle inside groups and channels.
type ChatStatus string

const (
	ChatStatusActive ChatStatus = "active"
	ChatStatusLeft   ChatStatus = "left"
	ChatStatusKicked ChatStatus = "kicked"
)

// User represents a Telegram user registered on first interaction.
type User struct {
	ID           int64     `bson:"_id" json:"id"`
	AccessHash   int64     `bson:"access_hash" json:"access_hash,omitempty"`
	Username     string    `bson:"username" json:"username,omitempty"`
	FirstName    string    `bson:"first_name" json:"first_name,omitempty"`
	LastName     string    `bson:"last_name" json:"last_name,omitempty"`
	LanguageCode string    `bson:"language_code" json:"language_code,omitempty"`
	IsPremium    bool      `bson:"is_premium" json:"is_premium"`
	IsAdmin      bool      `bson:"is_admin" json:"is_admin"`
	CreatedAt    time.Time `bson:"created_at" json:"created_at"`
	UpdatedAt    time.Time `bson:"updated_at" json:"updated_at"`
}

// Chat represents a Telegram group, supergroup, channel, or private chat.
// Whenever the bot is added to a group/channel, UpsertChat persists it.
type Chat struct {
	ID         int64      `bson:"_id" json:"id"`
	AccessHash int64      `bson:"access_hash" json:"access_hash,omitempty"`
	Kind       ChatKind   `bson:"kind" json:"kind"`
	Title      string     `bson:"title" json:"title"`
	Username   string     `bson:"username" json:"username,omitempty"`
	Status     ChatStatus `bson:"status" json:"status"`
	AddedBy    int64      `bson:"added_by" json:"added_by,omitempty"`
	JoinedAt   time.Time  `bson:"joined_at" json:"joined_at"`
	UpdatedAt  time.Time  `bson:"updated_at" json:"updated_at"`
}

// AuditEvent is emitted to Kafka (or Noop broker) on key lifecycle actions.
type AuditEvent struct {
	Type      string         `json:"type"`
	UserID    int64          `json:"user_id,omitempty"`
	ChatID    int64          `json:"chat_id,omitempty"`
	Payload   map[string]any `json:"payload,omitempty"`
	Timestamp time.Time      `json:"timestamp"`
}

// Stats holds high-level entity counts for /help, /start, and Mini App API.
type Stats struct {
	Users       int64 `json:"users"`
	ActiveChats int64 `json:"active_chats"`
}

// Repository abstracts PostgreSQL, MySQL, MongoDB, and in-memory persistence.
type Repository interface {
	UpsertUser(ctx context.Context, user User) error
	GetUser(ctx context.Context, id int64) (User, bool, error)

	UpsertChat(ctx context.Context, chat Chat) error
	SetChatStatus(ctx context.Context, chatID int64, status ChatStatus) error
	GetChat(ctx context.Context, id int64) (Chat, bool, error)
	ListActiveChats(ctx context.Context, limit int) ([]Chat, error)

	Stats(ctx context.Context) (Stats, error)
	Ping(ctx context.Context) error
	Close(ctx context.Context) error
}
