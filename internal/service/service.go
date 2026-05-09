package service

import (
	"context"
	"errors"
	"time"

	"github.com/vance/short-service/internal/counter"
	"github.com/vance/short-service/internal/model"
	"github.com/vance/short-service/internal/repo"
	"github.com/vance/short-service/internal/shortener"
)

var (
	ErrNotFound      = errors.New("short link not found")
	ErrExpired       = errors.New("short link expired")
	ErrAlreadyExists = errors.New("short link already exists")
)

type Service struct {
	repo      repo.Repo
	gen       shortener.Generator
	counter   *counter.Counter
}

func New(r repo.Repo, gen shortener.Generator, c *counter.Counter) *Service {
	return &Service{repo: r, gen: gen, counter: c}
}

type CreateParams struct {
	LongURL   string     `json:"long_url"`
	UserID    int64      `json:"user_id"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	MaxClicks *int64     `json:"max_clicks,omitempty"`
}

func (s *Service) Create(ctx context.Context, p CreateParams) (*model.ShortLink, error) {
	existing, err := s.repo.FindByUserAndLongURL(ctx, p.UserID, p.LongURL)
	if err == nil && existing != nil {
		return existing, nil
	}

	code, err := s.gen.Generate(p.LongURL, p.UserID)
	if err != nil {
		return nil, err
	}

	now := time.Now()
	link := &model.ShortLink{
		Code:      code,
		LongURL:   p.LongURL,
		UserID:    p.UserID,
		ClickCount: 0,
		ExpiresAt: p.ExpiresAt,
		MaxClicks: p.MaxClicks,
		CreatedAt: now,
	}

	if err := s.repo.Create(ctx, link); err != nil {
		return nil, err
	}

	if err := s.counter.SetIfNotExists(ctx, code, 0); err != nil {
		return link, err
	}

	return link, nil
}

type StatsResult struct {
	Code       string     `json:"code"`
	LongURL    string     `json:"long_url"`
	ClickCount int64      `json:"click_count"`
	CreatedAt  time.Time  `json:"created_at"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty"`
	MaxClicks  *int64     `json:"max_clicks,omitempty"`
	Expired    bool       `json:"expired"`
}

func (s *Service) Stats(ctx context.Context, code string) (*StatsResult, error) {
	link, err := s.repo.FindByCode(ctx, code)
	if err != nil {
		return nil, ErrNotFound
	}

	clickCount, err := s.counter.Get(ctx, code)
	if err != nil {
		clickCount = link.ClickCount
	}

	return &StatsResult{
		Code:       link.Code,
		LongURL:    link.LongURL,
		ClickCount: clickCount,
		CreatedAt:  link.CreatedAt,
		ExpiresAt:  link.ExpiresAt,
		MaxClicks:  link.MaxClicks,
		Expired:    repo.IsExpired(link, time.Now()),
	}, nil
}

func (s *Service) Resolve(ctx context.Context, code string) (string, error) {
	link, err := s.repo.FindByCode(ctx, code)
	if err != nil {
		return "", ErrNotFound
	}

	if repo.IsExpired(link, time.Now()) {
		return "", ErrExpired
	}

	clickCount, _ := s.counter.Get(ctx, code)
	link.ClickCount = clickCount

	if repo.IsExpired(link, time.Now()) {
		return "", ErrExpired
	}

	if _, err := s.counter.Incr(ctx, code); err != nil {
		return "", err
	}

	return link.LongURL, nil
}

func (s *Service) DeleteByUser(ctx context.Context, userID int64) (int64, error) {
	return s.repo.DeleteByUserID(ctx, userID)
}
