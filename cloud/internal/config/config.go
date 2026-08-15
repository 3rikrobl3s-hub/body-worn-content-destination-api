package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	HTTPAddr           string
	DatabaseURL        string
	APIToken           string
	IngestToken        string
	WorkerEnabled      bool
	WorkerID           string
	WorkerPollInterval time.Duration
	StaleLockAfter     time.Duration
	MaxAttempts        int

	S3Endpoint       string
	S3Bucket         string
	S3Region         string
	S3AccessKey      string
	S3SecretKey      string
	S3Prefix         string
	S3UsePathStyle   bool

	TwelveLabsAPIKey  string
	TwelveLabsBaseURL string
	TwelveLabsIndexID string

	FFmpegBin  string
	FFprobeBin string
}

func FromEnv() (Config, error) {
	cfg := Config{
		HTTPAddr:           env("HTTP_ADDR", ":8080"),
		DatabaseURL:        os.Getenv("DATABASE_URL"),
		APIToken:           firstEnv("API_TOKEN", "CATALOG_API_TOKEN"),
		IngestToken:        firstEnv("INGEST_TOKEN", "API_TOKEN", "CATALOG_API_TOKEN"),
		WorkerEnabled:      envBool("WORKER_ENABLED", true),
		WorkerID:           env("WORKER_ID", hostname()),
		WorkerPollInterval: envDuration("WORKER_POLL_INTERVAL", 2*time.Second),
		StaleLockAfter:     envDuration("STALE_LOCK_AFTER", 15*time.Minute),
		MaxAttempts:        envInt("JOB_MAX_ATTEMPTS", 8),
		S3Endpoint:         firstEnv("S3_ENDPOINT", "AWS_ENDPOINT_URL"),
		S3Bucket:           firstEnv("S3_BUCKET", "AWS_S3_BUCKET"),
		S3Region:           firstEnv("S3_REGION", "AWS_REGION", "AWS_DEFAULT_REGION"),
		S3AccessKey:        firstEnv("S3_ACCESS_KEY_ID", "AWS_ACCESS_KEY_ID"),
		S3SecretKey:        firstEnv("S3_SECRET_ACCESS_KEY", "AWS_SECRET_ACCESS_KEY"),
		S3Prefix:           os.Getenv("S3_PREFIX"),
		S3UsePathStyle:     envBool("S3_USE_PATH_STYLE", true),
		TwelveLabsAPIKey:   os.Getenv("TWELVELABS_API_KEY"),
		TwelveLabsBaseURL:  env("TWELVELABS_BASE_URL", "https://api.twelvelabs.io/v1.3"),
		TwelveLabsIndexID:  os.Getenv("TWELVELABS_INDEX_ID"),
		FFmpegBin:          env("FFMPEG_BIN", "ffmpeg"),
		FFprobeBin:         env("FFPROBE_BIN", "ffprobe"),
	}
	if cfg.S3Region == "" {
		cfg.S3Region = "us-east-1"
	}
	if cfg.MaxAttempts < 1 {
		cfg.MaxAttempts = 1
	}
	return cfg, nil
}

func (c Config) ObjectStoreConfigured() bool {
	return strings.TrimSpace(c.S3Bucket) != ""
}

func (c Config) TwelveLabsConfigured() bool {
	return strings.TrimSpace(c.TwelveLabsAPIKey) != ""
}

func (c Config) ValidateForAPI() error {
	if strings.TrimSpace(c.DatabaseURL) == "" {
		return fmt.Errorf("DATABASE_URL is required")
	}
	return nil
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func firstEnv(keys ...string) string {
	for _, k := range keys {
		if v := os.Getenv(k); v != "" {
			return v
		}
	}
	return ""
}

func envBool(key string, fallback bool) bool {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return fallback
	}
	return b
}

func envInt(key string, fallback int) int {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return fallback
	}
	return n
}

func envDuration(key string, fallback time.Duration) time.Duration {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return fallback
	}
	return d
}

func hostname() string {
	h, err := os.Hostname()
	if err != nil || h == "" {
		return "catalog-worker"
	}
	return h
}
