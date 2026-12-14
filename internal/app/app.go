package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/SkrudjReal/robzi-robux-bot/internal/bot"
	"github.com/SkrudjReal/robzi-robux-bot/internal/broker"
	"github.com/SkrudjReal/robzi-robux-bot/internal/cache"
	"github.com/SkrudjReal/robzi-robux-bot/internal/config"
	"github.com/SkrudjReal/robzi-robux-bot/internal/observability"
	"github.com/SkrudjReal/robzi-robux-bot/internal/robux"
	"github.com/SkrudjReal/robzi-robux-bot/internal/storage"
	"github.com/SkrudjReal/robzi-robux-bot/internal/webapp"
)

// Run wires all infrastructure dependencies (DB, Redis/Memory cache, Kafka/Noop
// broker, Prometheus metrics, Mini App HTTP server, GTG MTProto bot engine) and
// manages graceful shutdown within cfg.ShutdownBudget.
func Run(ctx context.Context, cfg config.Config) error {
	log := newLogger(cfg)

	repo, err := storage.Open(ctx, cfg)
	if err != nil {
		return fmt.Errorf("app: open storage: %w", err)
	}
	defer func() {
		sCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownBudget)
		defer cancel()
		_ = repo.Close(sCtx)
	}()

	var cacheStore cache.Store
	switch cfg.CacheDriver {
	case "redis":
		cacheStore, err = cache.NewRedis(ctx, cfg.RedisAddr, cfg.RedisPass, cfg.RedisDB)
		if err != nil {
			return fmt.Errorf("app: open redis: %w", err)
		}
	default:
		cacheStore = cache.NewMemory(cfg.ThrottleCacheSize)
	}
	defer func() { _ = cacheStore.Close() }()

	var pub broker.Publisher = broker.NoopPublisher{}
	if cfg.BrokerDriver == "kafka" {
		pub, err = broker.NewKafka(cfg.KafkaBrokers, cfg.KafkaTopic, cfg.KafkaClientID)
		if err != nil {
			return fmt.Errorf("app: open kafka: %w", err)
		}
	}
	defer func() { _ = pub.Close() }()

	metrics := observability.NewMetrics("gtg_bot")
	if stats, err := repo.Stats(ctx); err == nil {
		metrics.ActiveChats.Set(float64(stats.ActiveChats))
	}

	httpSrv, err := webapp.NewServer(webapp.Dependencies{
		Addr:       cfg.HTTPAddr,
		BotToken:   cfg.BotToken,
		InitMaxAge: cfg.WebAppInitMaxAge,
		Repo:       repo,
		Cache:      cacheStore,
		Metrics:    metrics,
		Logger:     log,
	})
	if err != nil {
		return fmt.Errorf("app: init webapp server: %w", err)
	}

	robuxStore, err := robux.OpenStore(cfg.RobuxStatePath, cfg.RobuxDryRun, cfg.RobuxAutoConfirm)
	if err != nil {
		return fmt.Errorf("app: open robux store: %w", err)
	}
	robziClient := robux.NewRobziClient(cfg.RobziCookiesPath, cfg.RobziUserAgent, cfg.RobziProxy)
	rbxgateClient := robux.NewRbxgateClient(cfg.RbxgateAPIKey, cfg.RbxgateBaseURL)
	robuxSvc := robux.NewService(robziClient, rbxgateClient, robuxStore, log, cfg.RobuxPollInterval, cfg.RobziPaidStatuses)

	engine := bot.NewEngine(cfg, log, repo, cacheStore, pub, metrics)
	engine.SetRobuxService(robuxSvc)
	robuxSvc.SetNotifier(engine.NotifyAdmins)
	go robuxSvc.RunLoop(ctx)

	log.Info("starting HTTP server", "addr", cfg.HTTPAddr)
	return runServices(ctx, cfg.ShutdownBudget, httpSrv, engine.Run)
}

type httpService interface {
	Start() error
	Shutdown(context.Context) error
}

// Cancel the worker on an HTTP startup error too. Wait for its session
// cleanup before Run closes storage, the broker and the cache.
func runServices(ctx context.Context, budget time.Duration, srv httpService, run func(context.Context) error) error {
	workerCtx, stop := context.WithCancel(ctx)
	defer stop()
	httpDone, workerDone := make(chan error, 1), make(chan error, 1)
	go func(done chan<- error) { done <- srv.Start() }(httpDone)
	go func(done chan<- error) { done <- run(workerCtx) }(workerDone)

	var httpErr, workerErr error
	select {
	case <-ctx.Done():
	case httpErr = <-httpDone:
		httpDone = nil
	case workerErr = <-workerDone:
		workerDone = nil
	}
	stop()
	shutdown, cancel := context.WithTimeout(context.Background(), budget)
	defer cancel()
	shutdownErr := srv.Shutdown(shutdown)
	for httpDone != nil || workerDone != nil {
		select {
		case httpErr = <-httpDone:
			httpDone = nil
		case workerErr = <-workerDone:
			workerDone = nil
		case <-shutdown.Done():
			return errors.Join(httpErr, workerErr, shutdownErr, shutdown.Err())
		}
	}
	if errors.Is(httpErr, http.ErrServerClosed) {
		httpErr = nil
	}
	return errors.Join(httpErr, workerErr, shutdownErr)
}

func newLogger(cfg config.Config) *slog.Logger {
	opts := &slog.HandlerOptions{Level: slog.LevelInfo}
	if cfg.Env == "dev" {
		opts.Level = slog.LevelDebug
	}
	if cfg.LogJSON {
		return slog.New(slog.NewJSONHandler(os.Stdout, opts))
	}
	return slog.New(slog.NewTextHandler(os.Stdout, opts))
}
