package repo

import (
	"testing"
	"time"

	"github.com/vance/short-service/internal/model"
)

func TestIsExpired_NoConstraints(t *testing.T) {
	link := &model.ShortLink{}
	if IsExpired(link, time.Now()) {
		t.Error("link without constraints should not be expired")
	}
}

func TestIsExpired_ExpiredByTime(t *testing.T) {
	past := time.Now().Add(-1 * time.Hour)
	link := &model.ShortLink{ExpiresAt: &past}
	if !IsExpired(link, time.Now()) {
		t.Error("link with past expires_at should be expired")
	}
}

func TestIsExpired_NotExpiredByTime(t *testing.T) {
	future := time.Now().Add(1 * time.Hour)
	link := &model.ShortLink{ExpiresAt: &future}
	if IsExpired(link, time.Now()) {
		t.Error("link with future expires_at should not be expired")
	}
}

func TestIsExpired_ExpiredByClicks(t *testing.T) {
	max := int64(10)
	link := &model.ShortLink{ClickCount: 10, MaxClicks: &max}
	if !IsExpired(link, time.Now()) {
		t.Error("link at max clicks should be expired")
	}
}

func TestIsExpired_NotExpiredByClicks(t *testing.T) {
	max := int64(10)
	link := &model.ShortLink{ClickCount: 5, MaxClicks: &max}
	if IsExpired(link, time.Now()) {
		t.Error("link below max clicks should not be expired")
	}
}

func TestIsExpired_BothConstraints_ExpiredByTime(t *testing.T) {
	past := time.Now().Add(-1 * time.Hour)
	max := int64(100)
	link := &model.ShortLink{ClickCount: 5, MaxClicks: &max, ExpiresAt: &past}
	if !IsExpired(link, time.Now()) {
		t.Error("link expired by time even if clicks are under limit")
	}
}

func TestIsExpired_BothConstraints_ExpiredByClicks(t *testing.T) {
	future := time.Now().Add(1 * time.Hour)
	max := int64(10)
	link := &model.ShortLink{ClickCount: 10, MaxClicks: &max, ExpiresAt: &future}
	if !IsExpired(link, time.Now()) {
		t.Error("link expired by clicks even if time is not up")
	}
}

func TestIsExpired_ExactlyAtExpiresAt(t *testing.T) {
	now := time.Now()
	link := &model.ShortLink{ExpiresAt: &now}
	if IsExpired(link, now) {
		t.Error("link at exactly expires_at (not after) should not be expired")
	}
}

func TestIsExpired_ClickCountJustOverMax(t *testing.T) {
	max := int64(10)
	link := &model.ShortLink{ClickCount: 11, MaxClicks: &max}
	if !IsExpired(link, time.Now()) {
		t.Error("link over max clicks should be expired")
	}
}
