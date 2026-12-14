package bot

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SkrudjReal/robzi-robux-bot/internal/ai"
	"github.com/SkrudjReal/robzi-robux-bot/internal/broker"
	"github.com/SkrudjReal/robzi-robux-bot/internal/cache"
	"github.com/SkrudjReal/robzi-robux-bot/internal/config"
	"github.com/SkrudjReal/robzi-robux-bot/internal/domain"
	"github.com/SkrudjReal/robzi-robux-bot/internal/middleware"
	"github.com/SkrudjReal/robzi-robux-bot/internal/observability"
	"github.com/SkrudjReal/robzi-robux-bot/internal/rich"
	"github.com/SkrudjReal/robzi-robux-bot/internal/robux"
	"github.com/SkrudjReal/robzi-robux-bot/internal/vault"
	"github.com/i-execute/GTG/client"
	"github.com/i-execute/GTG/entities"
	"github.com/i-execute/GTG/schema"
	"github.com/i-execute/GTG/session"
	"github.com/i-execute/GTG/tl"
	"github.com/i-execute/GTG/tlpack"
)

const (
	maxChatMeta       = 65536
	maxPersistedPeers = 50000
)

var (
	errVaultTokenMismatch = errors.New("bot: vault session does not match configured BOT_TOKEN")
	errVaultCorrupt       = errors.New("bot: existing vault could not be loaded")
)

// Engine wraps a GTG MTProto Managed client, entity cache, middleware pipeline,
// and command/inline/callback/group handlers.
type Engine struct {
	cfg           config.Config
	log           *slog.Logger
	repo          domain.Repository
	cache         cache.Store
	broker        broker.Publisher
	metrics       *observability.Metrics
	robuxSvc      *robux.Service
	aiRunner      *ai.AgentRunner
	decider       *ai.DecisionClient
	embeddings    *ai.GeminiEmbeddings
	managed       *client.Managed
	schemaLoader  *schema.Loader
	entities      *entities.Cache
	dispatch      middleware.HandlerFunc
	botAPIBaseURL string
	httpClient    *http.Client

	mu               sync.RWMutex
	selfID           int64
	botUsername      string
	inlineEnabled    bool
	guestChatEnabled bool
	guardEnabled     bool
	bootstrapped     bool
	chatMeta         map[int64]chatSummary
	joinWelcomed     map[int64]time.Time
	userTGLang       map[int64]string
	userPrefLang     map[int64]string
	adminInputState  map[int64]string
	lastRobziGoods   []robux.SellerGood
}

type chatSummary struct {
	Kind       domain.ChatKind
	Title      string
	Username   string
	AccessHash int64
}

func NewEngine(
	cfg config.Config,
	log *slog.Logger,
	repo domain.Repository,
	cacheStore cache.Store,
	pub broker.Publisher,
	metrics *observability.Metrics,
) *Engine {
	e := &Engine{
		cfg:     cfg,
		log:     log,
		repo:    repo,
		cache:   cacheStore,
		broker:  pub,
		metrics: metrics,
		aiRunner: ai.NewAgentRunner(ai.RunnerConfig{
			HomesBaseDir:    cfg.AIHomesDir,
			CodexBin:        cfg.CodexBin,
			CodexModel:      cfg.CodexModel,
			CodexEffort:     cfg.CodexEffort,
			AGYBin:          cfg.AGYBin,
			AGYModel:        cfg.AGYModel,
			AGYEffort:       cfg.AGYEffort,
			MaxLiveSessions: cfg.AIMaxLiveSessions,
			Timeout:         cfg.AITimeout,
		}),
		decider: ai.NewDecisionClient(ai.DecisionConfig{
			Provider:      ai.DecisionProvider(cfg.AIDecisionProvider),
			OpenAIAPIKey:  cfg.OpenAIAPIKey,
			JevBaseURL:    cfg.JevBaseURL,
			JevAPIKey:     cfg.JevAPIKey,
			JevKillSwitch: cfg.JevKillSwitch,
			LayaBaseURL:   cfg.LayaBaseURL,
			LayaModel:     cfg.LayaModel,
			LayaAPIKey:    cfg.LayaAPIKey,
			GeminiAPIKey:  cfg.GeminiAPIKey,
			GeminiModel:   cfg.GeminiModel,
		}),
		embeddings: ai.NewGeminiEmbeddings(ai.EmbeddingsConfig{
			APIKey:     cfg.GeminiAPIKey,
			Model:      cfg.GeminiEmbedModel,
			Dimensions: cfg.GeminiEmbedDim,
		}),
		schemaLoader: buildSchemaLoader(cfg.SchemaMode, cfg.SchemaCacheDir, log),
		entities:     entities.New(),
		chatMeta:     make(map[int64]chatSummary),
		joinWelcomed: make(map[int64]time.Time),
		userTGLang:      make(map[int64]string),
		userPrefLang:    make(map[int64]string),
		adminInputState: make(map[int64]string),
	}

	serializer := middleware.NewPerUserSerializer()
	e.dispatch = middleware.Chain(
		e.routeEvent,
		middleware.Recover(log, metrics),
		middleware.Observe(log, metrics),
		middleware.Throttle(middleware.ThrottleOptions{
			Store:   cacheStore,
			Window:  cfg.ThrottleWindow,
			Burst:   cfg.ThrottleBurst,
			IsAdmin: cfg.IsAdmin,
			Logger:  log,
			Metrics: metrics,
			OnThrottled: func(ctx context.Context, ev *middleware.Event, retryAfter time.Duration) {
				if ev.Kind == middleware.KindCallback && ev.QueryID != 0 {
					_ = e.AnswerCallback(ctx, ev.QueryID, fmt.Sprintf("Slow down! Try again in %s", retryAfter.Round(100*time.Millisecond)), true)
				} else if cfg.ThrottleDelete && ev.Kind == middleware.KindMessage && ev.ChatID != 0 && ev.MessageID != 0 {
					_ = e.DeleteMessages(ctx, ev.ChatID, []int32{ev.MessageID})
				}
			},
		}),
		serializer.Middleware(),
	)
	return e
}

// Run supervises the MTProto bot session with an exclusive vault lock and
// exponential-backoff reconnection on transient disconnects / EOF until ctx is
// canceled. Fatal vault/token mismatches stop immediately without clobbering
// the vault.
func (e *Engine) Run(ctx context.Context) error {
	lock, err := vault.Acquire(e.cfg.VaultPath)
	if err != nil {
		return err
	}
	defer func() {
		_ = lock.Release()
	}()

	backoff := time.Second
	const maxBackoff = 30 * time.Second
	for {
		started := time.Now()
		err := e.runSession(ctx)
		if ctx.Err() != nil || err == nil {
			return nil
		}
		if errors.Is(err, errVaultTokenMismatch) || errors.Is(err, errVaultCorrupt) {
			return err
		}
		if time.Since(started) > 30*time.Second {
			backoff = time.Second
		}
		wait := backoff
		if fw := parseFloodWait(err); fw > wait {
			wait = fw
		}
		e.log.Warn("mtproto session interrupted, reconnecting", "backoff", wait, "err", err)
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return nil
		case <-t.C:
		}
		if backoff < maxBackoff {
			backoff *= 2
			if backoff > maxBackoff {
				backoff = maxBackoff
			}
		}
	}
}

func (e *Engine) runSession(ctx context.Context) error {
	cliCfg, loadedFromVault, err := e.loadOrBootstrapConfig(ctx)
	if err != nil {
		return err
	}
	cliCfg.UpdateBuffer = 4096
	cliCfg.SchemaLoader = e.schemaLoader
	if e.cfg.ProxyAddr != "" && e.cfg.ProxySec != "" {
		secretBytes, err := hex.DecodeString(e.cfg.ProxySec)
		if err != nil {
			return fmt.Errorf("bot: decode TG_MTPROXY_SECRET: %w", err)
		}
		cliCfg.Proxy = &client.ProxyConfig{
			Address: e.cfg.ProxyAddr,
			Secret:  secretBytes,
		}
	}

	resolver := client.DCMapResolver(nil, client.Intermediate, e.cfg.TestDC)
	managed, err := client.DialManaged(cliCfg, resolver, client.RetryPolicy{
		MaxAttempts:  5,
		Backoff:      250 * time.Millisecond,
		MaxFloodWait: 30 * time.Second,
	})
	if err != nil {
		return fmt.Errorf("bot: dial managed: %w", err)
	}
	e.managed = managed
	authorized := false
	defer func() {
		if authorized {
			_ = e.saveVaultState()
		}
		_ = managed.Close()
		e.managed = nil
	}()

	// Authorize only on a fresh session (or when a stored vault key is explicitly
	// rejected as unauthorized). Transient network errors on an existing vault
	// must NOT call auth.importBotAuthorization again (prevents FLOOD_WAIT and
	// preserves the valid vault).
	if !loadedFromVault {
		if _, authErr := managed.AuthorizeBot(ctx, []byte(e.cfg.BotToken)); authErr != nil {
			return fmt.Errorf("bot: auth.importBotAuthorization: %w", authErr)
		}
		if err := e.loadSelf(ctx); err != nil {
			return fmt.Errorf("bot: load self: %w", err)
		}
	} else if err := e.loadSelf(ctx); err != nil {
		if !isUnauthorizedError(err) {
			return fmt.Errorf("bot: verify stored session: %w", err)
		}
		if _, authErr := managed.AuthorizeBot(ctx, []byte(e.cfg.BotToken)); authErr != nil {
			return fmt.Errorf("bot: re-authorize bot: %w", authErr)
		}
		if err := e.loadSelf(ctx); err != nil {
			return fmt.Errorf("bot: load self after re-auth: %w", err)
		}
	}

	if expectedID, ok := botIDFromToken(e.cfg.BotToken); ok && e.SelfID() != expectedID {
		return fmt.Errorf("%w: vault bot_id=%d, token bot_id=%d", errVaultTokenMismatch, e.SelfID(), expectedID)
	}
	authorized = true
	e.seedEntitiesFromRepo(ctx)
	if err := e.saveVaultState(); err != nil {
		e.log.Warn("vault save failed", "err", err)
	}

	e.mu.RLock()
	alreadyBootstrapped := e.bootstrapped
	e.mu.RUnlock()
	if !alreadyBootstrapped {
		if e.cfg.AutoConfigureBot {
			on := true
			ph := "card <text> · chat · help"
			if err := e.ConfigureBotSettings(ctx, BotSettingsParams{
				InlineMode:        &on,
				InlinePlaceholder: &ph,
				GuestChat:         &on,
			}); err != nil {
				e.log.Warn("bots.setBotSettings auto-configure skipped", "err", err)
			} else {
				_ = e.loadSelf(ctx)
			}
		}
		if !e.InlineEnabled() {
			e.log.Warn("inline mode is DISABLED on this bot — enable /setinline in @BotFather (or set BOT_AUTO_CONFIGURE_SETTINGS=true)")
		}
		if !e.GuestChatEnabled() {
			e.log.Warn("guest mode (Bot API 10.0) is DISABLED on this bot — enable Guest Mode in @BotFather -> Bot Settings (or set BOT_AUTO_CONFIGURE_SETTINGS=true)")
		}
		if err := e.RegisterCommands(ctx); err != nil {
			e.log.Warn("setBotCommands failed", "err", err)
		}
		if e.cfg.BotProfileAutoSync {
			if err := e.SyncBotProfile(ctx); err != nil {
				e.log.Warn("bot profile auto-sync failed", "err", err)
			}
		}
		e.mu.Lock()
		e.bootstrapped = true
		e.mu.Unlock()
	}
	if _, err := managed.Call(ctx, tl.Dynamic{Name: "updates.getState", Fields: map[string]any{}}); err != nil {
		e.log.Warn("updates.getState failed", "err", err)
	}

	e.log.Info("mtproto bot online",
		"bot_id", e.SelfID(),
		"username", e.BotUsername(),
		"layer", managed.ActiveLayer(),
		"schema_mode", e.cfg.SchemaMode,
		"inline_mode", e.InlineEnabled(),
		"guest_mode", e.GuestChatEnabled(),
		"dc", managed.Config().DC,
		"workers", e.cfg.EventWorkers,
		"db", e.cfg.DBDriver,
		"cache", e.cfg.CacheDriver,
		"broker", e.cfg.BrokerDriver,
	)

	qSize := e.cfg.EventQueueSize
	if qSize <= 0 {
		qSize = 4096
	}
	workers := e.cfg.EventWorkers
	if workers <= 0 {
		workers = 8
	}
	queue := make(chan *middleware.Event, qSize)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for ev := range queue {
				if err := e.dispatch(ctx, ev); err != nil {
					e.log.Error("dispatch error", "kind", ev.Kind, "err", err)
				}
			}
		}()
	}

	err = runUpdates(ctx, managed, func(uCtx context.Context, res *client.ObjectResult) error {
		if res == nil || res.Object() == nil {
			return nil
		}
		obj := res.Object()
		// Zero-Dynamic fast-path: ingest peers directly from tlpack.Object and
		// skip non-actionable updates (typing, read receipts, user status) with 0 map allocs.
		_ = e.entities.IngestObject(obj)
		e.ingestUsersFromObject(obj)
		e.ingestChatsFromObject(obj)
		return e.visitUpdates(obj, func(ev *middleware.Event) error {
			select {
			case queue <- ev:
				return nil
			case <-uCtx.Done():
				return uCtx.Err()
			}
		})
	})
	close(queue)
	wg.Wait()
	return err
}

func (e *Engine) SelfID() int64 {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.selfID
}

func (e *Engine) BotUsername() string {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.botUsername
}

func (e *Engine) InlineEnabled() bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.inlineEnabled
}

func (e *Engine) GuestChatEnabled() bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.guestChatEnabled
}

func (e *Engine) loadOrBootstrapConfig(ctx context.Context) (client.Config, bool, error) {
	if e.cfg.VaultPath != "" {
		cred, err := e.vaultCredential()
		if err != nil {
			return client.Config{}, false, err
		}
		defer cred.Destroy()

		if store, err := session.LoadFile(e.cfg.VaultPath, cred); err == nil {
			acc, getErr := store.Get("bot")
			store.Destroy()
			if getErr != nil {
				return client.Config{}, false, fmt.Errorf("%w: missing bot account entry: %v", errVaultCorrupt, getErr)
			}
			cfg, cfgErr := client.ConfigFromAccount(acc, e.cfg.APIID, []byte(e.cfg.APIHash))
			peers := append([]session.Peer(nil), acc.Peers...)
			acc.Destroy()
			if cfgErr != nil {
				return client.Config{}, false, fmt.Errorf("%w: invalid bot account config: %v", errVaultCorrupt, cfgErr)
			}
			e.restorePeers(peers)
			e.log.Info("restored MTProto session from vault", "path", e.cfg.VaultPath, "dc", cfg.DC, "cached_peers", len(peers))
			return cfg, true, nil
		} else if _, statErr := os.Stat(e.cfg.VaultPath); !errors.Is(statErr, os.ErrNotExist) {
			// Never silently overwrite an existing vault that failed to decrypt or load.
			return client.Config{}, false, fmt.Errorf("%w (%s): %v", errVaultCorrupt, e.cfg.VaultPath, err)
		}
	}

	endpoint := dcEndpoint(e.cfg.DC)
	res, err := client.CreateAuthKey(ctx, endpoint, client.Intermediate, e.cfg.TestDC, e.cfg.DC)
	if err != nil {
		return client.Config{}, false, fmt.Errorf("bot: create auth key on dc%d: %w", e.cfg.DC, err)
	}
	return client.Config{
		Endpoint:      res.Endpoint,
		Transport:     res.Transport,
		AuthKey:       res.AuthKey,
		ServerSalt:    res.ServerSalt,
		TimeOffset:    res.TimeOffset,
		APIID:         e.cfg.APIID,
		APIHash:       []byte(e.cfg.APIHash),
		DeviceModel:   e.cfg.AppName,
		SystemVersion: "Linux",
		AppVersion:    "1.0.0",
		Language:      "en",
		DC:            res.DC,
	}, false, nil
}

func (e *Engine) saveVaultState() error {
	if e.managed == nil || e.cfg.VaultPath == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(e.cfg.VaultPath), 0o700); err != nil {
		return err
	}
	cred, err := e.vaultCredential()
	if err != nil {
		return err
	}
	defer cred.Destroy()

	cfg := e.managed.Config()
	if salt, offset, ok := e.managed.SessionState(); ok {
		cfg.ServerSalt = salt
		cfg.TimeOffset = offset
	}
	store := session.NewStore()
	defer store.Destroy()
	acc := session.Account{
		Kind:       session.BotAccount,
		DCID:       int32(cfg.DC),
		DCs:        session.ProductionDCs(),
		AuthKey:    append([]byte(nil), cfg.AuthKey...),
		ServerSalt: cfg.ServerSalt,
		TimeOffset: cfg.TimeOffset,
		UserID:     e.SelfID(),
		Peers:      e.snapshotPeers(),
		Updates:    session.Updates{Channels: make(map[int64]int32)},
	}
	defer acc.Destroy()
	if err := store.Put("bot", acc); err != nil {
		return err
	}
	return session.SaveFile(e.cfg.VaultPath, store, cred)
}

func (e *Engine) snapshotPeers() []session.Peer {
	snap := e.entities.Snapshot()
	peers := make([]session.Peer, 0, min(len(snap), maxPersistedPeers))
	for _, ent := range snap {
		if len(peers) >= maxPersistedPeers {
			break
		}
		if ent.Min {
			continue
		}
		var kind string
		switch ent.Kind {
		case entities.User:
			if ent.AccessHash == 0 {
				continue
			}
			kind = "user"
		case entities.Chat:
			kind = "chat"
		case entities.Channel:
			if ent.AccessHash == 0 {
				continue
			}
			kind = "channel"
		default:
			continue
		}
		peers = append(peers, session.Peer{
			ID:         ent.ID,
			AccessHash: ent.AccessHash,
			Kind:       kind,
		})
	}
	return peers
}

func (e *Engine) restorePeers(peers []session.Peer) {
	for _, p := range peers {
		if p.ID == 0 {
			continue
		}
		var kind entities.Kind
		switch p.Kind {
		case "user":
			kind = entities.User
		case "chat":
			kind = entities.Chat
		case "channel":
			kind = entities.Channel
		default:
			continue
		}
		_ = e.entities.Put(entities.Entity{
			ID:         p.ID,
			AccessHash: p.AccessHash,
			Kind:       kind,
		})
	}
}

func (e *Engine) seedEntitiesFromRepo(ctx context.Context) {
	if e.repo == nil {
		return
	}
	chats, err := e.repo.ListActiveChats(ctx, 10000)
	if err != nil {
		return
	}
	for _, c := range chats {
		if c.ID == 0 {
			continue
		}
		if c.Kind == domain.ChatGroup {
			_ = e.entities.Put(entities.Entity{ID: c.ID, Kind: entities.Chat})
		} else if c.AccessHash != 0 {
			_ = e.entities.Put(entities.Entity{
				ID:         c.ID,
				AccessHash: c.AccessHash,
				Username:   c.Username,
				Kind:       entities.Channel,
			})
		}
	}
}

func botIDFromToken(token string) (int64, bool) {
	prefix, _, ok := strings.Cut(strings.TrimSpace(token), ":")
	if !ok || prefix == "" {
		return 0, false
	}
	id, err := strconv.ParseInt(prefix, 10, 64)
	return id, err == nil && id > 0
}

func isUnauthorizedError(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "AUTH_KEY_UNREGISTERED") ||
		strings.Contains(msg, "SESSION_REVOKED") ||
		strings.Contains(msg, "UNAUTHORIZED") ||
		strings.Contains(msg, "USER_DEACTIVATED")
}

func (e *Engine) vaultCredential() (session.Credential, error) {
	seed := e.cfg.VaultKey
	if seed == "" {
		seed = e.cfg.APIHash
	}
	sum := sha256.Sum256([]byte("gtg-bot-template-vault\x00" + seed))
	return session.NewMachineCredential(sum[:], []byte(e.cfg.AppName))
}

func (e *Engine) loadSelf(ctx context.Context) error {
	val, err := e.managed.Call(ctx, tl.Dynamic{
		Name: "users.getUsers",
		Fields: map[string]any{
			"id": []any{tl.Dynamic{Name: "inputUserSelf", Fields: map[string]any{}}},
		},
	})
	if err != nil {
		return err
	}
	items, _ := val.Fields["items"].([]any)
	for _, raw := range items {
		u, ok := raw.(tl.Dynamic)
		if !ok {
			continue
		}
		id, _ := asInt64(u.Fields["id"])
		username, _ := u.Fields["username"].(string)
		_, hasInlinePlaceholder := u.Fields["bot_inline_placeholder"]
		guestChat, _ := u.Fields["bot_guestchat"].(bool)
		guardMode, _ := u.Fields["bot_guard"].(bool)
		if id != 0 {
			e.mu.Lock()
			e.selfID = id
			e.botUsername = username
			e.inlineEnabled = hasInlinePlaceholder
			e.guestChatEnabled = guestChat
			e.guardEnabled = guardMode
			e.mu.Unlock()
			return nil
		}
	}
	return errors.New("bot self user not found in users.getUsers")
}

func (e *Engine) routeEvent(ctx context.Context, ev *middleware.Event) error {
	switch ev.Kind {
	case middleware.KindMessage:
		return e.handleMessage(ctx, ev)
	case middleware.KindCallback:
		return e.handleCallback(ctx, ev)
	case middleware.KindInlineQuery:
		return e.handleInlineQuery(ctx, ev)
	case middleware.KindChatMember:
		return e.handleChatMember(ctx, ev)
	case middleware.KindWidgetQuery:
		return e.handleWidgetQuery(ctx, ev)
	case middleware.KindGuestQuery:
		return e.handleGuestQuery(ctx, ev)
	case middleware.KindJoinRequest:
		return e.handleJoinRequest(ctx, ev)
	case middleware.KindPrecheckout:
		return e.handlePrecheckout(ctx, ev)
	default:
		return nil
	}
}

func (e *Engine) handleMessage(ctx context.Context, ev *middleware.Event) error {
	// Service action inside message (group add/join/kick fallback)
	if action, ok := ev.Raw.Fields["action"].(tl.Dynamic); ok {
		return e.handleServiceAction(ctx, ev, action)
	}

	cmd, args := parseCommand(ev.Text, e.BotUsername())
	if cmd == "" && ev.ChatID == ev.UserID && e.robuxSvc != nil && e.hasAdminInputState(ev.UserID) {
		return e.handleAdminTextInput(ctx, ev)
	}
	switch cmd {
	case "start", "panel", "admin":
		return e.handleStart(ctx, ev, args)
	case "id":
		return e.SendHTML(ctx, ev.ChatID, fmt.Sprintf("%s Ваш Telegram ID: <code>%d</code>", rich.DefaultIcons.User.HTML(), ev.UserID), nil)
	case "probe":
		return e.handleAdminProbeCmd(ctx, ev)
	case "help":
		return e.handleHelp(ctx, ev)
	case "chatinfo":
		return e.handleChatInfo(ctx, ev)
	case "miniapp":
		return e.handleMiniAppShortcut(ctx, ev)
	case "ephemeral":
		return e.handleEphemeralDemo(ctx, ev)
	case "checklist":
		return e.handleChecklistDemo(ctx, ev)
	case "ai":
		return e.handleAI(ctx, ev, args)
	case "models":
		return e.handleModels(ctx, ev, args)
	case "decide":
		return e.handleDecide(ctx, ev, args)
	case "guest":
		return e.handleGuestInfo(ctx, ev)
	case "lang":
		return e.handleLang(ctx, ev)
	default:
		return nil
	}
}

// --- High-level MTProto send/edit helpers ---

func (e *Engine) SendRichMessage(ctx context.Context, chatID int64, rm *rich.Message, kb *rich.Keyboard) error {
	peer, ok := e.entities.PeerByID(chatID)
	if !ok {
		return fmt.Errorf("bot: unknown peer %d", chatID)
	}
	flags := int32(1 << 23) // rich_message
	fields := map[string]any{
		"peer":         peer,
		"message":      "",
		"random_id":    randomInt64(),
		"rich_message": rm.BuildTL(),
	}
	if kb != nil {
		flags |= 1 << 2
		fields["reply_markup"] = kb.BuildTL()
	}
	fields["flags"] = flags
	_, err := e.managed.Call(ctx, tl.Dynamic{Name: "messages.sendMessage", Fields: fields})
	if err != nil && strings.Contains(err.Error(), "RICH_MESSAGE_") {
		if fb := rm.RawFallbackHTML(); fb != "" {
			e.log.Warn("rich message rejected by server, falling back to HTML", "err", err)
			return e.SendHTML(ctx, chatID, fb, kb)
		}
	}
	return err
}

func (e *Engine) SendHTML(ctx context.Context, chatID int64, htmlText string, kb *rich.Keyboard) error {
	peer, ok := e.entities.PeerByID(chatID)
	if !ok {
		return fmt.Errorf("bot: unknown peer %d", chatID)
	}
	text, ents, err := rich.ParseHTML(htmlText)
	if err != nil {
		return err
	}
	ents = e.upgradeMentionEntities(ents)
	flags := int32(0)
	fields := map[string]any{
		"peer":      peer,
		"message":   text,
		"random_id": randomInt64(),
	}
	if len(ents) > 0 {
		flags |= 1 << 3
		fields["entities"] = ents
	}
	if kb != nil {
		flags |= 1 << 2
		fields["reply_markup"] = kb.BuildTL()
	}
	fields["flags"] = flags
	_, err = e.managed.Call(ctx, tl.Dynamic{Name: "messages.sendMessage", Fields: fields})
	return err
}

// WebPreviewOptions configures an MTProto link-preview media attachment
// (inputMediaWebPage#c21b8849 + invert_media for preview-above-text).
type WebPreviewOptions struct {
	URL        string
	AboveText  bool // invert_media:flags.16?true (show preview above message text)
	SmallMedia bool // force_small_media:flags.1?true
	LargeMedia bool // force_large_media:flags.0?true
}

func buildWebPageMedia(opt WebPreviewOptions) tl.Dynamic {
	flags := int32(1 << 2) // optional:true (do not fail hard if preview fetch lags)
	fields := map[string]any{
		"optional": true,
		"url":      opt.URL,
	}
	if opt.SmallMedia {
		flags |= 1 << 1
		fields["force_small_media"] = true
	} else if opt.LargeMedia {
		flags |= 1 << 0
		fields["force_large_media"] = true
	}
	fields["flags"] = flags
	return tl.Dynamic{Name: "inputMediaWebPage", Fields: fields}
}

// SendHTMLWithPreview sends an HTML + Premium Emoji message with an attached
// web-page preview (without requiring the raw URL inside the message body),
// supporting preview-above-text (invert_media) and compact small preview (force_small_media).
func (e *Engine) SendHTMLWithPreview(ctx context.Context, chatID int64, htmlText string, opt WebPreviewOptions, kb *rich.Keyboard) error {
	if strings.TrimSpace(opt.URL) == "" {
		return e.SendHTML(ctx, chatID, htmlText, kb)
	}
	peer, ok := e.entities.PeerByID(chatID)
	if !ok {
		return fmt.Errorf("bot: unknown peer %d", chatID)
	}
	text, ents, err := rich.ParseHTML(htmlText)
	if err != nil {
		return err
	}
	ents = e.upgradeMentionEntities(ents)
	flags := int32(0)
	fields := map[string]any{
		"peer":      peer,
		"media":     buildWebPageMedia(opt),
		"message":   text,
		"random_id": randomInt64(),
	}
	if opt.AboveText {
		flags |= 1 << 16 // invert_media
		fields["invert_media"] = true
	}
	if len(ents) > 0 {
		flags |= 1 << 3
		fields["entities"] = ents
	}
	if kb != nil {
		flags |= 1 << 2
		fields["reply_markup"] = kb.BuildTL()
	}
	fields["flags"] = flags
	_, err = e.managed.Call(ctx, tl.Dynamic{Name: "messages.sendMedia", Fields: fields})
	return err
}

// EditHTMLWithPreview edits an existing message to display an HTML + Premium Emoji
// body with a web-page preview (above text / small media).
func (e *Engine) EditHTMLWithPreview(ctx context.Context, chatID int64, msgID int32, htmlText string, opt WebPreviewOptions, kb *rich.Keyboard) error {
	peer, ok := e.entities.PeerByID(chatID)
	if !ok {
		return fmt.Errorf("bot: unknown peer %d", chatID)
	}
	text, ents, err := rich.ParseHTML(htmlText)
	if err != nil {
		return err
	}
	ents = e.upgradeMentionEntities(ents)
	flags := int32(1 << 11) // message
	fields := map[string]any{
		"peer":    peer,
		"id":      msgID,
		"message": text,
	}
	if strings.TrimSpace(opt.URL) != "" {
		flags |= 1 << 14 // media
		fields["media"] = buildWebPageMedia(opt)
		if opt.AboveText {
			flags |= 1 << 16 // invert_media
			fields["invert_media"] = true
		}
	}
	if len(ents) > 0 {
		flags |= 1 << 3
		fields["entities"] = ents
	}
	if kb != nil {
		flags |= 1 << 2
		fields["reply_markup"] = kb.BuildTL()
	}
	fields["flags"] = flags
	_, err = e.managed.Call(ctx, tl.Dynamic{Name: "messages.editMessage", Fields: fields})
	return err
}

// SetRobuxService attaches the robzi.store + rbxgate auto-delivery service.
func (e *Engine) SetRobuxService(svc *robux.Service) {
	e.robuxSvc = svc
}

func (e *Engine) EditHTML(ctx context.Context, chatID int64, msgID int32, htmlText string, kb *rich.Keyboard) error {
	return e.EditHTMLWithPreview(ctx, chatID, msgID, htmlText, WebPreviewOptions{}, kb)
}

// upgradeMentionEntities converts read-only messageEntityMentionName emitted by
// GTG/html for <a href="tg://user?id=..."> into sendable
// inputMessageEntityMentionName when the target user's access_hash is cached.
func (e *Engine) upgradeMentionEntities(ents []any) []any {
	if len(ents) == 0 {
		return ents
	}
	out := make([]any, 0, len(ents))
	for _, raw := range ents {
		ent, ok := raw.(tl.Dynamic)
		if !ok || ent.Name != "messageEntityMentionName" {
			out = append(out, raw)
			continue
		}
		uid, _ := asInt64(ent.Fields["user_id"])
		if uid == 0 {
			continue
		}
		if cached, found := e.entities.GetID(uid); found && cached.Kind == entities.User && cached.AccessHash != 0 {
			out = append(out, tl.Dynamic{
				Name: "inputMessageEntityMentionName",
				Fields: map[string]any{
					"offset": ent.Fields["offset"],
					"length": ent.Fields["length"],
					"user_id": tl.Dynamic{
						Name:   "inputUser",
						Fields: map[string]any{"user_id": cached.ID, "access_hash": cached.AccessHash},
					},
				},
			})
		}
	}
	return out
}

func (e *Engine) EditRichMessage(ctx context.Context, chatID int64, msgID int32, rm *rich.Message, kb *rich.Keyboard) error {
	peer, ok := e.entities.PeerByID(chatID)
	if !ok {
		return fmt.Errorf("bot: unknown peer %d", chatID)
	}
	flags := int32((1 << 11) | (1 << 23))
	fields := map[string]any{
		"peer":         peer,
		"id":           msgID,
		"message":      "",
		"rich_message": rm.BuildTL(),
	}
	if kb != nil {
		flags |= 1 << 2
		fields["reply_markup"] = kb.BuildTL()
	}
	fields["flags"] = flags
	_, err := e.managed.Call(ctx, tl.Dynamic{Name: "messages.editMessage", Fields: fields})
	return err
}

func (e *Engine) AnswerCallback(ctx context.Context, queryID int64, text string, alert bool) error {
	flags := int32(0)
	fields := map[string]any{
		"query_id":   queryID,
		"cache_time": int32(0),
	}
	if text != "" {
		flags |= 1 << 0
		fields["message"] = text
	}
	if alert {
		flags |= 1 << 1
		fields["alert"] = true
	}
	fields["flags"] = flags
	_, err := e.managed.Call(ctx, tl.Dynamic{Name: "messages.setBotCallbackAnswer", Fields: fields})
	return err
}

func (e *Engine) DeleteMessages(ctx context.Context, chatID int64, ids []int32) error {
	idList := make([]any, 0, len(ids))
	for _, id := range ids {
		idList = append(idList, id)
	}
	if peer, ok := e.entities.PeerByID(chatID); ok && peer.Name == "inputPeerChannel" {
		_, err := e.managed.Call(ctx, tl.Dynamic{
			Name: "channels.deleteMessages",
			Fields: map[string]any{
				"channel": tl.Dynamic{
					Name: "inputChannel",
					Fields: map[string]any{
						"channel_id":  peer.Fields["channel_id"],
						"access_hash": peer.Fields["access_hash"],
					},
				},
				"id": idList,
			},
		})
		return err
	}
	_, err := e.managed.Call(ctx, tl.Dynamic{
		Name: "messages.deleteMessages",
		Fields: map[string]any{
			"flags":  int32(1 << 0),
			"revoke": true,
			"id":     idList,
		},
	})
	return err
}

// --- Entity ingestion & zero-Dynamic object fast-filter ---

func (e *Engine) ingestUsersFromObject(obj *tlpack.Object) {
	if obj == nil {
		return
	}
	usersVal, ok := obj.Field("users")
	if !ok {
		return
	}
	items, ok := usersVal.List()
	if !ok || len(items) == 0 {
		return
	}
	e.mu.Lock()
	if len(e.userTGLang) >= maxChatMeta {
		clear(e.userTGLang)
	}
	for _, item := range items {
		u, ok := item.Object()
		if !ok || u == nil || u.Plan() == nil || u.Plan().Name != "user" {
			continue
		}
		idVal, ok := u.Field("id")
		if !ok {
			continue
		}
		id, ok := idVal.Int64()
		if !ok || id == 0 {
			continue
		}
		if lv, ok := u.Field("lang_code"); ok {
			if lc, ok := lv.String(); ok && lc != "" {
				e.userTGLang[id] = lc
			}
		}
	}
	e.mu.Unlock()
}

func (e *Engine) ingestChatsFromObject(obj *tlpack.Object) {
	if obj == nil {
		return
	}
	chatsVal, ok := obj.Field("chats")
	if !ok {
		return
	}
	items, ok := chatsVal.List()
	if !ok || len(items) == 0 {
		return
	}
	e.mu.Lock()
	if len(e.chatMeta) >= maxChatMeta {
		clear(e.chatMeta)
	}
	for _, item := range items {
		c, ok := item.Object()
		if !ok || c == nil || c.Plan() == nil {
			continue
		}
		idVal, ok := c.Field("id")
		if !ok {
			continue
		}
		id, ok := idVal.Int64()
		if !ok || id == 0 {
			continue
		}
		var title, username string
		var hash int64
		if v, ok := c.Field("title"); ok {
			title, _ = v.String()
		}
		if v, ok := c.Field("username"); ok {
			username, _ = v.String()
		}
		if v, ok := c.Field("access_hash"); ok {
			hash, _ = v.Int64()
		}
		kind := domain.ChatGroup
		if c.Plan().Name == "channel" {
			if v, ok := c.Field("megagroup"); ok {
				if mega, _ := v.True(); mega {
					kind = domain.ChatSupergroup
				} else {
					kind = domain.ChatChannel
				}
			} else {
				kind = domain.ChatChannel
			}
		}
		e.chatMeta[id] = chatSummary{Kind: kind, Title: title, Username: username, AccessHash: hash}
	}
	e.mu.Unlock()
}

// visitUpdates walks the decoded container once. Peer lists were already
// ingested above. Only materialize the raw updates that handlers can use.
func (e *Engine) visitUpdates(obj *tlpack.Object, emit func(*middleware.Event) error) error {
	if obj == nil || obj.Plan() == nil {
		return nil
	}
	switch obj.Plan().Name {
	case "updateShort":
		v, _ := obj.Field("update")
		obj, _ = v.Object()
	case "updates", "updatesCombined":
		v, _ := obj.Field("updates")
		items, _ := v.List()
		for _, item := range items {
			sub, _ := item.Object()
			if ev := e.extractEvent(sub); ev != nil {
				if err := emit(ev); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if ev := e.extractEvent(obj); ev != nil {
		return emit(ev)
	}
	return nil
}

func (e *Engine) extractEvent(obj *tlpack.Object) *middleware.Event {
	if obj.Plan() == nil {
		return nil
	}
	switch obj.Plan().Name {
	case "updateShortMessage", "updateShortChatMessage":
		val := tlpack.ObjectToDynamic(obj)
		if out, _ := val.Fields["out"].(bool); out {
			return nil
		}
		uid, _ := asInt64(val.Fields["user_id"])
		chatID := uid
		if val.Name == "updateShortChatMessage" {
			uid, _ = asInt64(val.Fields["from_id"])
			chatID, _ = asInt64(val.Fields["chat_id"])
		}
		msgID, _ := asInt32(val.Fields["id"])
		text, _ := val.Fields["message"].(string)
		return &middleware.Event{
			Kind:      middleware.KindMessage,
			UserID:    uid,
			ChatID:    chatID,
			MessageID: msgID,
			Text:      text,
			Raw:       val,
		}
	case "updateNewMessage", "updateNewChannelMessage", "updateNewEphemeralMessage":
		field, _ := obj.Field("message")
		child, ok := field.Object()
		if !ok || child == nil {
			return nil
		}
		msg := tlpack.ObjectToDynamic(child)
		if outFlag, _ := msg.Fields["out"].(bool); outFlag {
			return nil
		}
		chatID := peerID(msg.Fields["peer_id"])
		userID := peerID(msg.Fields["from_id"])
		if userID == 0 {
			userID, _ = asInt64(msg.Fields["receiver_id"])
		}
		if userID == 0 {
			userID = chatID
		}
		if chatID == 0 {
			chatID = userID
		}
		msgID, _ := asInt32(msg.Fields["id"])
		text, _ := msg.Fields["message"].(string)
		return &middleware.Event{
			Kind:      middleware.KindMessage,
			UserID:    userID,
			ChatID:    chatID,
			MessageID: msgID,
			Text:      text,
			Raw:       msg,
		}
	case "updateBotCallbackQuery", "updateEphemeralBotCallbackQuery":
		val := tlpack.ObjectToDynamic(obj)
		qid, _ := asInt64(val.Fields["query_id"])
		uid, _ := asInt64(val.Fields["user_id"])
		chatID := peerID(val.Fields["peer"])
		msgID, _ := asInt32(val.Fields["msg_id"])
		dataBytes, _ := val.Fields["data"].([]byte)
		return &middleware.Event{
			Kind:      middleware.KindCallback,
			QueryID:   qid,
			UserID:    uid,
			ChatID:    chatID,
			MessageID: msgID,
			Data:      string(dataBytes),
			Raw:       val,
		}
	case "updateBotInlineQuery":
		val := tlpack.ObjectToDynamic(obj)
		qid, _ := asInt64(val.Fields["query_id"])
		uid, _ := asInt64(val.Fields["user_id"])
		q, _ := val.Fields["query"].(string)
		return &middleware.Event{
			Kind:    middleware.KindInlineQuery,
			QueryID: qid,
			UserID:  uid,
			Text:    q,
			Raw:     val,
		}
	case "updateChatParticipant", "updateChannelParticipant":
		val := tlpack.ObjectToDynamic(obj)
		chatID, _ := asInt64(val.Fields["chat_id"])
		if chatID == 0 {
			chatID, _ = asInt64(val.Fields["channel_id"])
		}
		uid, _ := asInt64(val.Fields["user_id"])
		return &middleware.Event{
			Kind:   middleware.KindChatMember,
			UserID: uid,
			ChatID: chatID,
			Raw:    val,
		}
	case "updateBotWidgetQuery":
		val := tlpack.ObjectToDynamic(obj)
		qid, _ := asInt64(val.Fields["query_id"])
		uid, _ := asInt64(val.Fields["user_id"])
		chatID := peerID(val.Fields["peer"])
		msgID, _ := asInt32(val.Fields["msg_id"])
		dataBytes, _ := val.Fields["data"].([]byte)
		return &middleware.Event{
			Kind:      middleware.KindWidgetQuery,
			QueryID:   qid,
			UserID:    uid,
			ChatID:    chatID,
			MessageID: msgID,
			Data:      string(dataBytes),
			Raw:       val,
		}
	case "updateBotGuestChatQuery":
		val := tlpack.ObjectToDynamic(obj)
		qid, _ := asInt64(val.Fields["query_id"])
		var (
			uid    int64
			chatID int64
			msgID  int32
			text   string
		)
		if msg, ok := val.Fields["message"].(tl.Dynamic); ok {
			chatID = peerID(msg.Fields["peer_id"])
			uid = peerID(msg.Fields["from_id"])
			if uid == 0 {
				uid = peerID(msg.Fields["guestchat_via_from"])
			}
			msgID, _ = asInt32(msg.Fields["id"])
			text, _ = msg.Fields["message"].(string)
		}
		return &middleware.Event{
			Kind:      middleware.KindGuestQuery,
			QueryID:   qid,
			UserID:    uid,
			ChatID:    chatID,
			MessageID: msgID,
			Text:      text,
			Raw:       val,
		}
	case "updateBotChatInviteRequester":
		val := tlpack.ObjectToDynamic(obj)
		qid, _ := asInt64(val.Fields["query_id"])
		uid, _ := asInt64(val.Fields["user_id"])
		chatID := peerID(val.Fields["peer"])
		return &middleware.Event{
			Kind:    middleware.KindJoinRequest,
			QueryID: qid,
			UserID:  uid,
			ChatID:  chatID,
			Raw:     val,
		}
	case "updateBotPrecheckoutQuery":
		val := tlpack.ObjectToDynamic(obj)
		qid, _ := asInt64(val.Fields["query_id"])
		uid, _ := asInt64(val.Fields["user_id"])
		return &middleware.Event{
			Kind:    middleware.KindPrecheckout,
			QueryID: qid,
			UserID:  uid,
			Raw:     val,
		}
	}
	return nil
}

func parseCommand(text, botUsername string) (string, string) {
	text = strings.TrimSpace(text)
	if !strings.HasPrefix(text, "/") {
		return "", ""
	}
	head, args := text[1:], ""
	if i := strings.IndexAny(head, " \t\r\n"); i >= 0 {
		head, args = head[:i], head[i+1:]
	}
	if at := strings.IndexByte(head, '@'); at >= 0 {
		target := head[at+1:]
		if botUsername != "" && !strings.EqualFold(target, botUsername) {
			return "", ""
		}
		head = head[:at]
	}
	return strings.ToLower(head), strings.TrimSpace(args)
}

func peerID(raw any) int64 {
	p, ok := raw.(tl.Dynamic)
	if !ok {
		return 0
	}
	for _, k := range []string{"user_id", "chat_id", "channel_id"} {
		if v, ok := asInt64(p.Fields[k]); ok && v != 0 {
			return v
		}
	}
	return 0
}

func asInt64(v any) (int64, bool) {
	switch n := v.(type) {
	case int64:
		return n, true
	case int32:
		return int64(n), true
	case int:
		return int64(n), true
	default:
		return 0, false
	}
}

func asInt32(v any) (int32, bool) {
	switch n := v.(type) {
	case int32:
		return n, true
	case int64:
		return int32(n), true
	case int:
		return int32(n), true
	default:
		return 0, false
	}
}

func buildSchemaLoader(modeStr, cacheDir string, log *slog.Logger) *schema.Loader {
	mode, err := schema.ParseMode(modeStr)
	if err != nil {
		log.Warn("invalid TG_SCHEMA_MODE, falling back to track", "mode", modeStr, "err", err)
		mode = schema.ModeTrack
	}
	var store *schema.DesktopStore
	if mode != schema.ModePinned {
		if cacheDir == "" {
			cacheDir = "./data/schema"
		}
		store, err = schema.NewDesktop(schema.DesktopOptions{Dir: cacheDir})
		if err != nil {
			log.Warn("schema cache init failed, falling back to pinned builtin layer", "dir", cacheDir, "err", err)
			mode = schema.ModePinned
		}
	}
	loader, err := schema.NewLoader(schema.LoaderOptions{Mode: mode, Store: store})
	if err != nil {
		log.Warn("schema loader init failed, using builtin layer", "err", err)
		return nil
	}
	return loader
}

func randomInt64() int64 {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return int64(binary.LittleEndian.Uint64(b[:]))
}

func parseFloodWait(err error) time.Duration {
	if err == nil {
		return 0
	}
	msg := err.Error()
	const prefix = "FLOOD_WAIT_"
	idx := strings.Index(msg, prefix)
	if idx < 0 {
		return 0
	}
	s := msg[idx+len(prefix):]
	n := 0
	for i := 0; i < len(s) && s[i] >= '0' && s[i] <= '9'; i++ {
		n = n*10 + int(s[i]-'0')
	}
	if n <= 0 {
		return 0
	}
	return time.Duration(n+1) * time.Second
}

func dcEndpoint(dc int) string {
	for _, d := range session.ProductionDCs() {
		if int(d.ID) == dc {
			return fmt.Sprintf("%s:%d", d.Address, d.Port)
		}
	}
	return "149.154.167.51:443"
}
