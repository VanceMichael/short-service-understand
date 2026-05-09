package model

import "time"

type ShortLink struct {
	ID          int64
	Code        string
	LongURL     string
	UserID      int64
	ClickCount  int64
	ExpiresAt   *time.Time
	MaxClicks   *int64
	CreatedAt   time.Time
}
