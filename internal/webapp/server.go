package webapp

import (
	"context"
	"embed"
	"encoding/json"
	"io/fs"
	"log/slog"
	"net/http"
	"time"

	"github.com/SkrudjReal/robzi-robux-bot/internal/cache"
	"github.com/SkrudjReal/robzi-robux-bot/internal/domain"
	"github.com/SkrudjReal/robzi-robux-bot/internal/observability"
)

//go:embed static/index.html
var staticFS embed.FS

type Server struct {
	httpServer *http.Server
}

type Dependencies struct {
	Addr       string
	BotToken   string
	InitMaxAge time.Duration
	Repo       domain.Repository
	Cache      cache.Store
	Metrics    *observability.Metrics
	Logger     *slog.Logger
}

func NewServer(deps Dependencies) (*Server, error) {
	mux := http.NewServeMux()

	sub, err := fs.Sub(staticFS, "static")
	if err != nil {
		return nil, err
	}
	fileSrv := http.FileServer(http.FS(sub))
	mux.Handle("/webapp/", http.StripPrefix("/webapp/", fileSrv))
	mux.HandleFunc("/webapp", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/webapp/", http.StatusFound)
	})

	// Observability endpoints
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("/readyz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if deps.Repo != nil {
			if err := deps.Repo.Ping(ctx); err != nil {
				writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "db_unavailable"})
				return
			}
		}
		if deps.Cache != nil {
			if err := deps.Cache.Ping(ctx); err != nil {
				writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "cache_unavailable"})
				return
			}
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
	})
	if deps.Metrics != nil {
		mux.Handle("/metrics", deps.Metrics.Handler())
	}

	// Authenticated Telegram Mini App API
	mux.HandleFunc("/api/me", func(w http.ResponseWriter, r *http.Request) {
		initRaw := r.Header.Get("X-Telegram-Init-Data")
		validated, err := ValidateInitData(initRaw, deps.BotToken, deps.InitMaxAge, time.Now().UTC())
		if err != nil {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": err.Error()})
			return
		}
		var stats domain.Stats
		if deps.Repo != nil {
			stats, _ = deps.Repo.Stats(r.Context())
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"user":  validated.User,
			"stats": stats,
		})
	})

	mux.HandleFunc("/api/chats", func(w http.ResponseWriter, r *http.Request) {
		initRaw := r.Header.Get("X-Telegram-Init-Data")
		if _, err := ValidateInitData(initRaw, deps.BotToken, deps.InitMaxAge, time.Now().UTC()); err != nil {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": err.Error()})
			return
		}
		chats, err := deps.Repo.ListActiveChats(r.Context(), 50)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load chats"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"chats": chats})
	})

	return &Server{
		httpServer: &http.Server{
			Addr:              deps.Addr,
			Handler:           withSecurityHeaders(mux),
			ReadHeaderTimeout: 5 * time.Second,
			ReadTimeout:       10 * time.Second,
			WriteTimeout:      15 * time.Second,
		},
	}, nil
}

func (s *Server) Start() error {
	return s.httpServer.ListenAndServe()
}

func (s *Server) Shutdown(ctx context.Context) error {
	return s.httpServer.Shutdown(ctx)
}

func withSecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
