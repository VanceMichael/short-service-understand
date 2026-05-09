package repo

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vance/short-service/internal/model"
)

type Repo interface {
	Create(ctx context.Context, link *model.ShortLink) error
	FindByCode(ctx context.Context, code string) (*model.ShortLink, error)
	FindByUserAndLongURL(ctx context.Context, userID int64, longURL string) (*model.ShortLink, error)
	IncrClickCount(ctx context.Context, code string, delta int64) error
	DeleteByUserID(ctx context.Context, userID int64) (int64, error)
}

type pgRepo struct {
	pool *pgxpool.Pool
}

func NewPgRepo(pool *pgxpool.Pool) Repo {
	return &pgRepo{pool: pool}
}

func (r *pgRepo) Create(ctx context.Context, link *model.ShortLink) error {
	_, err := r.pool.Exec(ctx,
		`INSERT INTO short_links (code, long_url, user_id, click_count, expires_at, max_clicks, created_at)
		 VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		link.Code, link.LongURL, link.UserID, link.ClickCount, link.ExpiresAt, link.MaxClicks, link.CreatedAt,
	)
	return err
}

func (r *pgRepo) FindByCode(ctx context.Context, code string) (*model.ShortLink, error) {
	var l model.ShortLink
	err := r.pool.QueryRow(ctx,
		`SELECT id, code, long_url, user_id, click_count, expires_at, max_clicks, created_at
		 FROM short_links WHERE code = $1`, code,
	).Scan(&l.ID, &l.Code, &l.LongURL, &l.UserID, &l.ClickCount, &l.ExpiresAt, &l.MaxClicks, &l.CreatedAt)
	if err != nil {
		return nil, err
	}
	return &l, nil
}

func (r *pgRepo) FindByUserAndLongURL(ctx context.Context, userID int64, longURL string) (*model.ShortLink, error) {
	var l model.ShortLink
	err := r.pool.QueryRow(ctx,
		`SELECT id, code, long_url, user_id, click_count, expires_at, max_clicks, created_at
		 FROM short_links WHERE user_id = $1 AND long_url = $2`, userID, longURL,
	).Scan(&l.ID, &l.Code, &l.LongURL, &l.UserID, &l.ClickCount, &l.ExpiresAt, &l.MaxClicks, &l.CreatedAt)
	if err != nil {
		return nil, err
	}
	return &l, nil
}

func (r *pgRepo) IncrClickCount(ctx context.Context, code string, delta int64) error {
	_, err := r.pool.Exec(ctx,
		`UPDATE short_links SET click_count = click_count + $1 WHERE code = $2`, delta, code,
	)
	return err
}

func (r *pgRepo) DeleteByUserID(ctx context.Context, userID int64) (int64, error) {
	tag, err := r.pool.Exec(ctx,
		`DELETE FROM short_links WHERE user_id = $1`, userID,
	)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

func RunMigrations(ctx context.Context, pool *pgxpool.Pool, sql string) error {
	_, err := pool.Exec(ctx, sql)
	return err
}

func IsExpired(link *model.ShortLink, now time.Time) bool {
	if link.ExpiresAt != nil && now.After(*link.ExpiresAt) {
		return true
	}
	if link.MaxClicks != nil && link.ClickCount >= *link.MaxClicks {
		return true
	}
	return false
}
