package config

import (
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	HTTPPort        string
	PgDSN           string
	RedisAddr       string
	RedisPassword   string
	RedisDB         int
	GeneratorType   string
	Base62CodeLen   int
	SnowflakeNodeID int64
	FlushInterval   time.Duration
	APIKeys         map[string]bool
}

func Load() *Config {
	c := &Config{
		HTTPPort:        getEnv("HTTP_PORT", "8080"),
		PgDSN:           getEnv("PG_DSN", "postgres://short:short@localhost:5432/short?sslmode=disable"),
		RedisAddr:       getEnv("REDIS_ADDR", "localhost:6379"),
		RedisPassword:   getEnv("REDIS_PASSWORD", ""),
		RedisDB:         getEnvInt("REDIS_DB", 0),
		GeneratorType:   getEnv("GENERATOR_TYPE", "base62"),
		Base62CodeLen:   getEnvInt("BASE62_CODE_LEN", 6),
		SnowflakeNodeID: getEnvInt64("SNOWFLAKE_NODE_ID", 1),
		FlushInterval:   time.Duration(getEnvInt("FLUSH_INTERVAL_SEC", 10)) * time.Second,
		APIKeys:         make(map[string]bool),
	}
	for _, env := range os.Environ() {
		parts := strings.SplitN(env, "=", 2)
		if len(parts) == 2 && len(parts[0]) > 8 && parts[0][:8] == "API_KEY_" {
			c.APIKeys[parts[1]] = true
		}
	}
	if len(c.APIKeys) == 0 {
		c.APIKeys["default"] = true
	}
	return c
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func getEnvInt(key string, fallback int) int {
	if v := os.Getenv(key); v != "" {
		n, _ := strconv.Atoi(v)
		if n > 0 {
			return n
		}
	}
	return fallback
}

func getEnvInt64(key string, fallback int64) int64 {
	if v := os.Getenv(key); v != "" {
		n, _ := strconv.ParseInt(v, 10, 64)
		if n > 0 {
			return n
		}
	}
	return fallback
}
