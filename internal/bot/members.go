package bot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/i-execute/GTG/entities"
	"github.com/i-execute/GTG/tl"
)

// ChatMember describes a user's membership status in a Telegram chat/supergroup.
type ChatMember struct {
	UserID   int64  `json:"user_id"`
	Status   string `json:"status"`    // creator | administrator | member | restricted | left | kicked
	IsMember bool   `json:"is_member"` // true for active participants (creator/administrator/member or restricted+is_member)
	Source   string `json:"source"`    // "mtproto" | "botapi"
}

// IsChatMember reports whether userID is currently an active member of chatID.
// chatID may be either a raw MTProto ID or a Bot API chat ID (e.g. -100...).
func (e *Engine) IsChatMember(ctx context.Context, chatID, userID int64) (bool, error) {
	m, err := e.GetChatMember(ctx, chatID, userID)
	if err != nil {
		return false, err
	}
	return m.IsMember, nil
}

// GetChatMember resolves membership for userID in chatID.
//
// Resolution order:
//  1. Native MTProto channels.getParticipant when the channel's non-min
//     access_hash and the user's access_hash are present in the entity cache
//     (populated from incoming updates, persisted vault peers, and DB chats).
//  2. HTTP Bot API getChatMember fallback when access_hash is missing or
//     Telegram returns CHANNEL_INVALID / USER_ID_INVALID (fresh bot sessions
//     cannot resolve private supergroups solely by numeric ID over MTProto
//     because bots cannot call messages.getDialogs).
func (e *Engine) GetChatMember(ctx context.Context, chatID, userID int64) (ChatMember, error) {
	if chatID == 0 || userID <= 0 {
		return ChatMember{UserID: userID, Status: "left", IsMember: false}, nil
	}

	if e.managed != nil {
		if ch, ok := e.entities.ChannelByID(chatID); ok {
			if userPeer, okU := e.entities.PeerByID(userID); okU {
				res, err := e.managed.Call(ctx, tl.Dynamic{
					Name: "channels.getParticipant",
					Fields: map[string]any{
						"channel":     ch,
						"participant": userPeer,
					},
				})
				if err == nil {
					_ = e.entities.Ingest(res)
					return parseChannelParticipant(res, userID), nil
				}
				errMsg := err.Error()
				if strings.Contains(errMsg, "USER_NOT_PARTICIPANT") {
					return ChatMember{UserID: userID, Status: "left", IsMember: false, Source: "mtproto"}, nil
				}
				if strings.Contains(errMsg, "CHANNEL_INVALID") || strings.Contains(errMsg, "CHANNEL_PRIVATE") {
					if ent, found := e.entities.GetID(chatID); found {
						e.entities.Delete(ent.ID)
					}
				}
				// Fall through to Bot API fallback on CHANNEL_INVALID / USER_ID_INVALID / missing hash.
				if !strings.Contains(errMsg, "CHANNEL_INVALID") &&
					!strings.Contains(errMsg, "USER_ID_INVALID") &&
					!strings.Contains(errMsg, "PEER_ID_INVALID") {
					return ChatMember{}, fmt.Errorf("bot: channels.getParticipant: %w", err)
				}
			}
		}
	}

	return e.getChatMemberBotAPI(ctx, chatID, userID)
}

func parseChannelParticipant(res tl.Dynamic, userID int64) ChatMember {
	out := ChatMember{UserID: userID, Status: "left", IsMember: false, Source: "mtproto"}
	part, ok := res.Fields["participant"].(tl.Dynamic)
	if !ok {
		return out
	}
	switch part.Name {
	case "channelParticipantCreator":
		out.Status = "creator"
		out.IsMember = true
	case "channelParticipantAdmin":
		out.Status = "administrator"
		out.IsMember = true
	case "channelParticipant", "channelParticipantSelf":
		out.Status = "member"
		out.IsMember = true
	case "channelParticipantBanned":
		left, _ := part.Fields["left"].(bool)
		if left {
			out.Status = "kicked"
			out.IsMember = false
		} else {
			out.Status = "restricted"
			out.IsMember = true
		}
	case "channelParticipantLeft":
		out.Status = "left"
		out.IsMember = false
	}
	return out
}

func (e *Engine) getChatMemberBotAPI(ctx context.Context, chatID, userID int64) (ChatMember, error) {
	if e.cfg.BotToken == "" {
		return ChatMember{}, errors.New("bot: getChatMember fallback requires BOT_TOKEN")
	}
	botAPIChatID := e.toBotAPIChatID(chatID)
	payload, err := json.Marshal(map[string]any{
		"chat_id": botAPIChatID,
		"user_id": userID,
	})
	if err != nil {
		return ChatMember{}, err
	}

	reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	base := strings.TrimRight(e.botAPIBaseURL, "/")
	if base == "" {
		base = "https://api.telegram.org"
	}
	endpoint := base + "/bot" + e.cfg.BotToken + "/getChatMember"
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return ChatMember{}, errors.New("bot: invalid Bot API request configuration")
	}
	req.Header.Set("Content-Type", "application/json")

	httpClient := e.httpClient
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return ChatMember{}, errors.New("bot: Bot API getChatMember request failed")
	}
	defer resp.Body.Close()

	var env struct {
		OK          bool   `json:"ok"`
		Description string `json:"description"`
		Result      struct {
			Status   string `json:"status"`
			IsMember bool   `json:"is_member"`
		} `json:"result"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
		return ChatMember{}, fmt.Errorf("bot: decode getChatMember response (http %d): %w", resp.StatusCode, err)
	}
	if !env.OK {
		desc := strings.ToLower(env.Description)
		if strings.Contains(desc, "user not found") || strings.Contains(desc, "participant_id_invalid") {
			return ChatMember{UserID: userID, Status: "left", IsMember: false, Source: "botapi"}, nil
		}
		return ChatMember{}, fmt.Errorf("bot: Bot API getChatMember failed (%d): %s", resp.StatusCode, env.Description)
	}

	st := env.Result.Status
	active := st == "creator" || st == "administrator" || st == "member" || (st == "restricted" && env.Result.IsMember)
	return ChatMember{
		UserID:   userID,
		Status:   st,
		IsMember: active,
		Source:   "botapi",
	}, nil
}

// toBotAPIChatID converts a cached raw MTProto channel/chat ID into the Bot API
// format (-100<channel_id> for supergroups/channels, -<chat_id> for basic groups)
// while passing through already-negative Bot API IDs untouched.
func (e *Engine) toBotAPIChatID(chatID int64) int64 {
	if chatID < 0 {
		return chatID
	}
	if ent, ok := e.entities.GetID(chatID); ok {
		switch ent.Kind {
		case entities.Channel:
			return -1000000000000 - ent.ID
		case entities.Chat:
			return -ent.ID
		}
	}
	return chatID
}
