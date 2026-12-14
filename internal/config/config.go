package config

import (
	"bufio"
	"errors"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Config holds all runtime configuration loaded from environment variables.
type Config struct {
	AppName string
	Env     string
	LogJSON bool

	// Telegram MTProto credentials
	BotToken       string
	APIID          int
	APIHash        string
	VaultPath      string
	VaultKey       string
	DC             int
	TestDC         bool
	ProxyAddr      string
	ProxySec       string
	SchemaMode     string // track | offline | pinned
	SchemaCacheDir string
	AdminIDs       map[int64]struct{}

	// Throttling defaults (Latand / aiogram-style)
	ThrottleWindow    time.Duration
	ThrottleBurst     int
	ThrottleCacheSize int
	ThrottleDelete    bool

	// Database: memory | postgres | mysql | mongo
	DBDriver    string
	PostgresDSN string
	MySQLDSN    string
	MongoURI    string
	MongoDB     string

	// Cache / FSM / distributed throttling: memory | redis
	CacheDriver string
	RedisAddr   string
	RedisPass   string
	RedisDB     int

	// Event broker: noop | kafka
	BrokerDriver  string
	KafkaBrokers  []string
	KafkaTopic    string
	KafkaClientID string

	// Mini App (Telegram WebApp) + Observability HTTP server
	HTTPAddr          string
	WebAppPublicURL   string
	WebAppInitMaxAge  time.Duration
	StartPreviewURL   string
	StartPreviewAbove bool
	StartPreviewSmall bool
	EventQueueSize    int
	EventWorkers      int
	ShutdownBudget    time.Duration

	// AI module (isolated OAuth HOME for Codex/AGY + Decisions + Gemini Embeddings)
	AIHomesDir         string
	AIDefaultBackend   string // codex | agy
	CodexBin           string
	CodexModel         string
	CodexEffort        string
	AGYBin             string
	AGYModel           string
	AGYEffort          string
	AIMaxLiveSessions  int
	AITimeout          time.Duration
	AutoConfigureBot   bool
	BotProfileAutoSync bool
	BotName            string
	BotAbout           string
	BotDescription     string
	AIDecisionProvider string // off | luna | jev | gemini | laya
	OpenAIAPIKey       string
	JevBaseURL         string
	JevAPIKey          string
	JevKillSwitch      string
	LayaBaseURL        string
	LayaModel          string
	LayaAPIKey         string
	GeminiAPIKey       string
	GeminiModel        string
	GeminiEmbedModel   string
	GeminiEmbedDim     int

	// Robzi.store + rbxgate Robux auto-delivery
	RobziCookiesPath  string
	RobziUserAgent    string
	RobziProxy        string
	RobziPaidStatuses []string
	RbxgateAPIKey     string
	RbxgateBaseURL    string
	RobuxStatePath    string
	RobuxDryRun       bool
	RobuxAutoConfirm  bool
	RobuxPollInterval time.Duration
}

func Load() (Config, error) {
	_ = LoadDotEnv(".env")

	cfg := Config{
		AppName:            envStr("APP_NAME", "gtg-mtproto-bot"),
		Env:                envStr("APP_ENV", "dev"),
		LogJSON:            envBool("LOG_JSON", false),
		BotToken:           strings.TrimSpace(os.Getenv("BOT_TOKEN")),
		APIID:              envInt("TG_API_ID", 0),
		APIHash:            strings.TrimSpace(os.Getenv("TG_API_HASH")),
		VaultPath:          envStr("TG_VAULT_PATH", "./data/bot-vault.bin"),
		VaultKey:           strings.TrimSpace(os.Getenv("TG_VAULT_KEY")),
		DC:                 envInt("TG_DC", 2),
		TestDC:             envBool("TG_TEST_DC", false),
		ProxyAddr:          strings.TrimSpace(os.Getenv("TG_MTPROXY_ADDR")),
		ProxySec:           strings.TrimSpace(os.Getenv("TG_MTPROXY_SECRET")),
		SchemaMode:         strings.ToLower(envStr("TG_SCHEMA_MODE", "track")),
		SchemaCacheDir:     envStr("TG_SCHEMA_CACHE_DIR", "./data/schema"),
		AdminIDs:           parseIDSet(os.Getenv("BOT_ADMIN_IDS")),
		ThrottleWindow:     envDuration("THROTTLE_WINDOW", 1500*time.Millisecond),
		ThrottleBurst:      envInt("THROTTLE_BURST", 3),
		ThrottleCacheSize:  envInt("THROTTLE_CACHE_SIZE", 10000),
		ThrottleDelete:     envBool("THROTTLE_DELETE_SPAM", false),
		DBDriver:           strings.ToLower(envStr("DB_DRIVER", "memory")),
		PostgresDSN:        strings.TrimSpace(os.Getenv("POSTGRES_DSN")),
		MySQLDSN:           strings.TrimSpace(os.Getenv("MYSQL_DSN")),
		MongoURI:           strings.TrimSpace(os.Getenv("MONGO_URI")),
		MongoDB:            envStr("MONGO_DB", "gtg_bot"),
		CacheDriver:        strings.ToLower(envStr("CACHE_DRIVER", "memory")),
		RedisAddr:          envStr("REDIS_ADDR", "127.0.0.1:6379"),
		RedisPass:          os.Getenv("REDIS_PASSWORD"),
		RedisDB:            envInt("REDIS_DB", 0),
		BrokerDriver:       strings.ToLower(envStr("BROKER_DRIVER", "noop")),
		KafkaBrokers:       splitCSV(envStr("KAFKA_BROKERS", "127.0.0.1:9092")),
		KafkaTopic:         envStr("KAFKA_TOPIC", "tg.bot.events"),
		KafkaClientID:      envStr("KAFKA_CLIENT_ID", "gtg-bot-template"),
		HTTPAddr:           envStr("HTTP_ADDR", ":8080"),
		WebAppPublicURL:    envStr("WEBAPP_PUBLIC_URL", "https://example.com/webapp"),
		WebAppInitMaxAge:   envDuration("WEBAPP_INIT_MAX_AGE", 24*time.Hour),
		StartPreviewURL:    envStr("START_PREVIEW_URL", "https://i.pinimg.com/736x/37/4e/03/374e03a9ba74935426ca36d9eeda49d4.jpg"),
		StartPreviewAbove:  envBool("START_PREVIEW_ABOVE_TEXT", true),
		StartPreviewSmall:  envBool("START_PREVIEW_SMALL", true),
		EventQueueSize:     envInt("EVENT_QUEUE_SIZE", 4096),
		EventWorkers:       envInt("EVENT_WORKERS", runtime.GOMAXPROCS(0)*4),
		ShutdownBudget:     envDuration("SHUTDOWN_BUDGET", 9*time.Second),
		AIHomesDir:         envStr("AI_HOMES_DIR", "./data/ai-homes"),
		AIDefaultBackend:   strings.ToLower(envStr("AI_DEFAULT_BACKEND", "codex")),
		CodexBin:           envStr("CODEX_BIN", "codex"),
		CodexModel:         envStr("CODEX_MODEL", "gpt-6-luna"),
		CodexEffort:        envStr("CODEX_REASONING_EFFORT", "medium"),
		AGYBin:             envStr("AGY_BIN", "agy"),
		AGYModel:           envStr("AGY_MODEL", "gemini-4-hydrogen-medium"),
		AGYEffort:          envStr("AGY_REASONING_EFFORT", "medium"),
		AIMaxLiveSessions:  envInt("AI_MAX_LIVE_SESSIONS", 4),
		AITimeout:          envDuration("AI_TIMEOUT", 180*time.Second),
		AutoConfigureBot:   envBool("BOT_AUTO_CONFIGURE_SETTINGS", false),
		BotProfileAutoSync: envBool("BOT_PROFILE_AUTO_SYNC", true),
		BotName:            envStr("BOT_NAME", ""),
		BotAbout:           envStr("BOT_ABOUT", ""),
		BotDescription:     envStr("BOT_DESCRIPTION", ""),
		AIDecisionProvider: strings.ToLower(envStr("AI_DECISION_PROVIDER", "off")),
		OpenAIAPIKey:       strings.TrimSpace(os.Getenv("OPENAI_API_KEY")),
		JevBaseURL:         envStr("JEV_BASE_URL", "http://127.0.0.1:4319"),
		JevAPIKey:          strings.TrimSpace(os.Getenv("JEV_API_KEY")),
		JevKillSwitch:      strings.TrimSpace(os.Getenv("JEV_KILL_SWITCH")),
		LayaBaseURL:        envStr("LAYA_BASE_URL", "http://127.0.0.1:8000"),
		LayaModel:          envStr("LAYA_MODEL", "multilingual"),
		LayaAPIKey:         strings.TrimSpace(os.Getenv("LAYA_API_KEY")),
		GeminiAPIKey:       strings.TrimSpace(os.Getenv("GEMINI_API_KEY")),
		GeminiModel:        envStr("GEMINI_DECISION_MODEL", "gemini-2.5-flash"),
		GeminiEmbedModel:   envStr("GEMINI_EMBED_MODEL", "gemini-embedding-001"),
		GeminiEmbedDim:     envInt("GEMINI_EMBED_DIM", 768),
		RobziCookiesPath:   envStr("ROBZI_COOKIES_PATH", "./data/robzi-cookies.json"),
		RobziUserAgent:     envStr("ROBZI_USER_AGENT", "Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:133.0) Gecko/20100101 Firefox/133.0"),
		RobziProxy:         strings.TrimSpace(os.Getenv("ROBZI_PROXY")),
		RobziPaidStatuses:  splitCSV(envStr("ROBZI_PAID_STATUSES", "paid,in_progress,created,pending")),
		RbxgateAPIKey:      strings.TrimSpace(os.Getenv("RBXGATE_API_KEY")),
		RbxgateBaseURL:     envStr("RBXGATE_BASE_URL", "https://rbxgate.com/api/v1"),
		RobuxStatePath:     envStr("ROBUX_STATE_PATH", "./data/robux-state.json"),
		RobuxDryRun:        envBool("ROBUX_DRY_RUN", true),
		RobuxAutoConfirm:   envBool("ROBUX_AUTO_CONFIRM_SELLER", false),
		RobuxPollInterval:  envDuration("ROBUX_POLL_INTERVAL", 5*time.Second),
	}

	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func (c Config) Validate() error {
	if c.BotToken == "" {
		return errors.New("config: BOT_TOKEN is required")
	}
	if c.APIID <= 0 || c.APIHash == "" {
		return errors.New("config: TG_API_ID and TG_API_HASH are required for MTProto")
	}
	switch c.DBDriver {
	case "memory":
	case "postgres":
		if c.PostgresDSN == "" {
			return errors.New("config: POSTGRES_DSN is required when DB_DRIVER=postgres")
		}
	case "mysql":
		if c.MySQLDSN == "" {
			return errors.New("config: MYSQL_DSN is required when DB_DRIVER=mysql")
		}
	case "mongo":
		if c.MongoURI == "" {
			return errors.New("config: MONGO_URI is required when DB_DRIVER=mongo")
		}
	default:
		return errors.New("config: unsupported DB_DRIVER (use memory|postgres|mysql|mongo)")
	}
	switch c.CacheDriver {
	case "memory", "redis":
	default:
		return errors.New("config: unsupported CACHE_DRIVER (use memory|redis)")
	}
	switch c.BrokerDriver {
	case "noop", "kafka":
	default:
		return errors.New("config: unsupported BROKER_DRIVER (use noop|kafka)")
	}
	return nil
}

func (c Config) IsAdmin(userID int64) bool {
	_, ok := c.AdminIDs[userID]
	return ok
}

func envStr(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func envInt(key string, def int) int {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return def
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return def
	}
	return v
}

func envBool(key string, def bool) bool {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return def
	}
	v, err := strconv.ParseBool(raw)
	if err != nil {
		return def
	}
	return v
}

func envDuration(key string, def time.Duration) time.Duration {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return def
	}
	v, err := time.ParseDuration(raw)
	if err != nil {
		return def
	}
	return v
}

func parseIDSet(raw string) map[int64]struct{} {
	out := make(map[int64]struct{})
	for _, part := range splitCSV(raw) {
		if id, err := strconv.ParseInt(part, 10, 64); err == nil && id != 0 {
			out[id] = struct{}{}
		}
	}
	return out
}

func splitCSV(raw string) []string {
	var out []string
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

// LoadDotEnv loads KEY=VALUE pairs from path into process env without
// overwriting already-set variables. Missing files are ignored.
func LoadDotEnv(path string) error {
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "export ") {
			line = strings.TrimSpace(strings.TrimPrefix(line, "export "))
		}
		idx := strings.IndexByte(line, '=')
		if idx <= 0 {
			continue
		}
		key := strings.TrimSpace(line[:idx])
		val := strings.TrimSpace(line[idx+1:])
		if len(val) >= 2 && ((val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'')) {
			val = val[1 : len(val)-1]
		} else if hash := strings.Index(val, " #"); hash >= 0 {
			val = strings.TrimSpace(val[:hash])
		}
		if key == "" {
			continue
		}
		if _, exists := os.LookupEnv(key); !exists {
			_ = os.Setenv(key, val)
		}
	}
	return sc.Err()
}
