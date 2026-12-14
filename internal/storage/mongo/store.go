package mongo

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/SkrudjReal/robzi-robux-bot/internal/domain"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

type Store struct {
	client *mongo.Client
	users  *mongo.Collection
	chats  *mongo.Collection
}

func New(ctx context.Context, uri, dbName string) (*Store, error) {
	client, err := mongo.Connect(options.Client().ApplyURI(uri))
	if err != nil {
		return nil, fmt.Errorf("mongo: connect: %w", err)
	}
	if err := client.Ping(ctx, nil); err != nil {
		_ = client.Disconnect(ctx)
		return nil, fmt.Errorf("mongo: ping: %w", err)
	}
	db := client.Database(dbName)
	chats := db.Collection("chats")
	_, _ = chats.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys: bson.D{{Key: "status", Value: 1}, {Key: "updated_at", Value: -1}},
	})
	return &Store{
		client: client,
		users:  db.Collection("users"),
		chats:  chats,
	}, nil
}

func (s *Store) UpsertUser(ctx context.Context, u domain.User) error {
	now := time.Now().UTC()
	set := bson.M{
		"username":   u.Username,
		"first_name": u.FirstName,
		"last_name":  u.LastName,
		"is_premium": u.IsPremium,
		"is_admin":   u.IsAdmin,
		"updated_at": now,
	}
	if u.AccessHash != 0 {
		set["access_hash"] = u.AccessHash
	}
	if u.LanguageCode != "" {
		set["language_code"] = u.LanguageCode
	}
	_, err := s.users.UpdateByID(ctx, u.ID, bson.M{
		"$set":         set,
		"$setOnInsert": bson.M{"created_at": now},
	}, options.UpdateOne().SetUpsert(true))
	return err
}

func (s *Store) GetUser(ctx context.Context, id int64) (domain.User, bool, error) {
	var u domain.User
	err := s.users.FindOne(ctx, bson.M{"_id": id}).Decode(&u)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return domain.User{}, false, nil
	}
	return u, err == nil, err
}

func (s *Store) UpsertChat(ctx context.Context, c domain.Chat) error {
	now := time.Now().UTC()
	if c.Status == "" {
		c.Status = domain.ChatStatusActive
	}
	set := bson.M{
		"kind":       c.Kind,
		"status":     c.Status,
		"updated_at": now,
	}
	if c.AccessHash != 0 {
		set["access_hash"] = c.AccessHash
	}
	if c.Title != "" {
		set["title"] = c.Title
	}
	if c.Username != "" {
		set["username"] = c.Username
	}
	if c.AddedBy != 0 {
		set["added_by"] = c.AddedBy
	}
	_, err := s.chats.UpdateByID(ctx, c.ID, bson.M{
		"$set":         set,
		"$setOnInsert": bson.M{"joined_at": now},
	}, options.UpdateOne().SetUpsert(true))
	return err
}

func (s *Store) SetChatStatus(ctx context.Context, chatID int64, status domain.ChatStatus) error {
	now := time.Now().UTC()
	_, err := s.chats.UpdateByID(ctx, chatID, bson.M{
		"$set":         bson.M{"status": status, "updated_at": now},
		"$setOnInsert": bson.M{"kind": domain.ChatGroup, "joined_at": now},
	}, options.UpdateOne().SetUpsert(true))
	return err
}

func (s *Store) GetChat(ctx context.Context, id int64) (domain.Chat, bool, error) {
	var c domain.Chat
	err := s.chats.FindOne(ctx, bson.M{"_id": id}).Decode(&c)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return domain.Chat{}, false, nil
	}
	return c, err == nil, err
}

func (s *Store) ListActiveChats(ctx context.Context, limit int) ([]domain.Chat, error) {
	if limit <= 0 {
		limit = 100
	}
	cur, err := s.chats.Find(ctx, bson.M{"status": domain.ChatStatusActive},
		options.Find().SetSort(bson.D{{Key: "updated_at", Value: -1}}).SetLimit(int64(limit)))
	if err != nil {
		return nil, err
	}
	defer cur.Close(ctx)
	var out []domain.Chat
	if err := cur.All(ctx, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Store) Stats(ctx context.Context) (domain.Stats, error) {
	users, err := s.users.CountDocuments(ctx, bson.M{})
	if err != nil {
		return domain.Stats{}, err
	}
	chats, err := s.chats.CountDocuments(ctx, bson.M{"status": domain.ChatStatusActive})
	return domain.Stats{Users: users, ActiveChats: chats}, err
}

func (s *Store) Ping(ctx context.Context) error  { return s.client.Ping(ctx, nil) }
func (s *Store) Close(ctx context.Context) error { return s.client.Disconnect(ctx) }
