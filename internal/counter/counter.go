package counter

import (
	"context"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/vance/short-service/internal/repo"
)

type Counter struct {
	rdb      *redis.Client
	repo     repo.Repo
	mu       sync.Mutex
	pending  map[string]int64
	interval time.Duration
}

func New(rdb *redis.Client, r repo.Repo, interval time.Duration) *Counter {
	c := &Counter{
		rdb:      rdb,
		repo:     r,
		pending:  make(map[string]int64),
		interval: interval,
	}
	go c.flushLoop()
	return c
}

func (c *Counter) Incr(ctx context.Context, code string) (int64, error) {
	key := fmt.Sprintf("click:%s", code)
	val, err := c.rdb.Incr(ctx, key).Result()
	if err != nil {
		return 0, err
	}

	c.mu.Lock()
	c.pending[code]++
	c.mu.Unlock()

	return val, nil
}

func (c *Counter) Get(ctx context.Context, code string) (int64, error) {
	key := fmt.Sprintf("click:%s", code)
	val, err := c.rdb.Get(ctx, key).Int64()
	if err == redis.Nil {
		return 0, nil
	}
	return val, err
}

func (c *Counter) SetIfNotExists(ctx context.Context, code string, count int64) error {
	key := fmt.Sprintf("click:%s", code)
	return c.rdb.SetNX(ctx, key, count, 0).Err()
}

func (c *Counter) flushLoop() {
	ticker := time.NewTicker(c.interval)
	defer ticker.Stop()

	for range ticker.C {
		c.flush()
	}
}

func (c *Counter) flush() {
	c.mu.Lock()
	snapshot := make(map[string]int64, len(c.pending))
	for k, v := range c.pending {
		snapshot[k] = v
	}
	c.pending = make(map[string]int64)
	c.mu.Unlock()

	if len(snapshot) == 0 {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	for code, delta := range snapshot {
		if err := c.repo.IncrClickCount(ctx, code, delta); err != nil {
			log.Printf("flush click count for %s failed: %v", code, err)
			c.mu.Lock()
			c.pending[code] += delta
			c.mu.Unlock()
		}
	}
}
