package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/go-chi/chi/v5"
	chimw "github.com/go-chi/chi/v5/middleware"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"

	"github.com/vance/short-service/internal/config"
	"github.com/vance/short-service/internal/counter"
	"github.com/vance/short-service/internal/handler"
	"github.com/vance/short-service/internal/middleware"
	"github.com/vance/short-service/internal/repo"
	"github.com/vance/short-service/internal/service"
	"github.com/vance/short-service/internal/shortener"
)

const migrationSQL = `
CREATE TABLE IF NOT EXISTS short_links (
    id           BIGSERIAL PRIMARY KEY,
    code         VARCHAR(16) NOT NULL UNIQUE,
    long_url     TEXT NOT NULL,
    user_id      BIGINT NOT NULL,
    click_count  BIGINT NOT NULL DEFAULT 0,
    expires_at   TIMESTAMPTZ,
    max_clicks   BIGINT,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_short_links_user_id ON short_links(user_id);
CREATE INDEX IF NOT EXISTS idx_short_links_code ON short_links(code);
`

func main() {
	cfg := config.Load()

	ctx := context.Background()

	pool, err := pgxpool.New(ctx, cfg.PgDSN)
	if err != nil {
		log.Fatalf("connect postgres: %v", err)
	}
	defer pool.Close()

	if err := pool.Ping(ctx); err != nil {
		log.Fatalf("ping postgres: %v", err)
	}

	if err := repo.RunMigrations(ctx, pool, migrationSQL); err != nil {
		log.Fatalf("run migrations: %v", err)
	}

	rdb := redis.NewClient(&redis.Options{
		Addr:     cfg.RedisAddr,
		Password: cfg.RedisPassword,
		DB:       cfg.RedisDB,
	})
	defer rdb.Close()

	if err := rdb.Ping(ctx).Err(); err != nil {
		log.Fatalf("ping redis: %v", err)
	}

	var gen shortener.Generator
	switch cfg.GeneratorType {
	case "snowflake":
		gen, err = shortener.NewSnowflakeGenerator(cfg.SnowflakeNodeID)
		if err != nil {
			log.Fatalf("create snowflake generator: %v", err)
		}
	default:
		gen = shortener.NewBase62Generator(cfg.Base62CodeLen)
	}

	r := repo.NewPgRepo(pool)
	ctr := counter.New(rdb, r, cfg.FlushInterval)
	svc := service.New(r, gen, ctr)
	h := handler.New(svc)

	mux := chi.NewRouter()
	mux.Use(chimw.Logger)
	mux.Use(chimw.Recoverer)

	mux.Route("/", func(r chi.Router) {
		r.Use(middleware.APIKeyAuth(cfg.APIKeys, "X-API-Key"))
		h.RegisterRoutes(r)
	})

	srv := &http.Server{
		Addr:         ":" + cfg.HTTPPort,
		Handler:      mux,
		ReadTimeout:  10 * time.Second,
		WriteTimeout: 10 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	go func() {
		log.Printf("server listening on :%s", cfg.HTTPPort)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("listen: %v", err)
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	log.Println("shutting down...")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Fatalf("shutdown: %v", err)
	}
	log.Println("server stopped")
}
