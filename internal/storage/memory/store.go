package memory

import (
	"context"
	"sync"
	"time"

	"github.com/SkrudjReal/robzi-robux-bot/internal/domain"
)

type Store struct {
	mu    sync.RWMutex
	users map[int64]domain.User
	chats map[int64]domain.Chat
}

func New() *Store {
	return &Store{
		users: make(map[int64]domain.User),
		chats: make(map[int64]domain.Chat),
	}
}

func (s *Store) UpsertUser(_ context.Context, user domain.User) error {
	now := time.Now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	if prev, ok := s.users[user.ID]; ok {
		if user.CreatedAt.IsZero() {
			user.CreatedAt = prev.CreatedAt
		}
		if user.AccessHash == 0 {
			user.AccessHash = prev.AccessHash
		}
		if user.Username == "" {
			user.Username = prev.Username
		}
		if user.FirstName == "" {
			user.FirstName = prev.FirstName
		}
		if user.LastName == "" {
			user.LastName = prev.LastName
		}
		if user.LanguageCode == "" {
			user.LanguageCode = prev.LanguageCode
		}
	} else if user.CreatedAt.IsZero() {
		user.CreatedAt = now
	}
	user.UpdatedAt = now
	s.users[user.ID] = user
	return nil
}

func (s *Store) GetUser(_ context.Context, id int64) (domain.User, bool, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	u, ok := s.users[id]
	return u, ok, nil
}

func (s *Store) UpsertChat(_ context.Context, chat domain.Chat) error {
	now := time.Now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	if prev, ok := s.chats[chat.ID]; ok {
		if chat.JoinedAt.IsZero() {
			chat.JoinedAt = prev.JoinedAt
		}
		if chat.AccessHash == 0 {
			chat.AccessHash = prev.AccessHash
		}
		if chat.AddedBy == 0 {
			chat.AddedBy = prev.AddedBy
		}
	} else if chat.JoinedAt.IsZero() {
		chat.JoinedAt = now
	}
	if chat.Status == "" {
		chat.Status = domain.ChatStatusActive
	}
	chat.UpdatedAt = now
	s.chats[chat.ID] = chat
	return nil
}

func (s *Store) SetChatStatus(_ context.Context, chatID int64, status domain.ChatStatus) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.chats[chatID]
	if !ok {
		c = domain.Chat{ID: chatID, Kind: domain.ChatGroup, JoinedAt: time.Now().UTC()}
	}
	c.Status = status
	c.UpdatedAt = time.Now().UTC()
	s.chats[chatID] = c
	return nil
}

func (s *Store) GetChat(_ context.Context, id int64) (domain.Chat, bool, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	c, ok := s.chats[id]
	return c, ok, nil
}

func (s *Store) ListActiveChats(_ context.Context, limit int) ([]domain.Chat, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]domain.Chat, 0, len(s.chats))
	for _, c := range s.chats {
		if c.Status == domain.ChatStatusActive {
			out = append(out, c)
			if limit > 0 && len(out) >= limit {
				break
			}
		}
	}
	return out, nil
}

func (s *Store) Stats(_ context.Context) (domain.Stats, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var active int64
	for _, c := range s.chats {
		if c.Status == domain.ChatStatusActive {
			active++
		}
	}
	return domain.Stats{Users: int64(len(s.users)), ActiveChats: active}, nil
}

func (s *Store) Ping(context.Context) error  { return nil }
func (s *Store) Close(context.Context) error { return nil }
