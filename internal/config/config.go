// Package config loads service settings from environment variables and an optional .env file.
package config

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config holds all runtime settings. See .10x/specs for the meaning of each field.
type Config struct {
	Token          string
	ContentURL     string
	MarketplaceURL string
	CommonURL      string
	// Warehouses maps the warehouse name in the exchange file to the WB FBS warehouse ID.
	Warehouses     map[string]int64
	ExchangeFile   string
	ExchangeMaxAge time.Duration
	Workers        int
	BatchSize      int
	// RequestsPerSecond caps the request rate to WB across all workers.
	RequestsPerSecond float64
	StatusAddr        string
	LogFile           string
	HistoryFile       string
	WebDir            string
}

// Load reads .env (if present) into the process environment without overriding
// variables already set, then builds Config from the environment.
func Load(envFile string) (Config, error) {
	if err := loadDotEnv(envFile); err != nil {
		return Config{}, err
	}
	var errs []error
	c := Config{
		Token:          os.Getenv("WB_TOKEN"),
		ContentURL:     getenv("WB_CONTENT_URL", "https://content-api.essentq.ru"),
		MarketplaceURL: getenv("WB_MARKETPLACE_URL", "https://marketplace-api.essentq.ru"),
		CommonURL:      getenv("WB_COMMON_URL", "https://common-api.essentq.ru"),
		ExchangeFile:   getenv("EXCHANGE_FILE", "./exchange/stocks.csv"),
		StatusAddr:     getenv("STATUS_ADDR", "127.0.0.1:8080"),
		LogFile:        getenv("LOG_FILE", "./logs/wbsync.log"),
		HistoryFile:    getenv("HISTORY_FILE", "./data/history.jsonl"),
		WebDir:         getenv("WEB_DIR", "./web/dist"),
	}
	if c.Token == "" {
		errs = append(errs, errors.New("WB_TOKEN is required"))
	}

	var err error
	if c.Warehouses, err = parseWarehouses(os.Getenv("WB_WAREHOUSES")); err != nil {
		errs = append(errs, err)
	}
	if c.ExchangeMaxAge, err = getDuration("EXCHANGE_MAX_AGE", time.Hour); err != nil {
		errs = append(errs, err)
	}
	if c.Workers, err = getInt("WORKERS", 20); err != nil {
		errs = append(errs, err)
	}
	if c.BatchSize, err = getInt("BATCH_SIZE", 1000); err != nil {
		errs = append(errs, err)
	}
	if c.RequestsPerSecond, err = getFloat("REQUESTS_PER_SECOND", 0.25); err != nil {
		errs = append(errs, err)
	}
	if c.Workers < 1 || c.BatchSize < 1 || c.RequestsPerSecond <= 0 {
		errs = append(errs, errors.New("WORKERS, BATCH_SIZE and REQUESTS_PER_SECOND must be > 0"))
	}
	if c.RequestsPerSecond > 5 {
		// WB production allows 300 requests per minute; the sandbox allows about 1.
		errs = append(errs, errors.New("REQUESTS_PER_SECOND must be <= 5"))
	}
	if c.BatchSize > 1000 {
		// WB docs: stocks is an array of 1..1000 items.
		errs = append(errs, errors.New("BATCH_SIZE must be <= 1000 (WB limit for PUT /api/v3/stocks)"))
	}
	if len(errs) > 0 {
		return Config{}, errors.Join(errs...)
	}
	return c, nil
}

// loadDotEnv reads KEY=VALUE lines. Missing file is not an error.
func loadDotEnv(path string) error {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("open %s: %w", path, err)
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		value = strings.Trim(strings.TrimSpace(value), `"'`)
		if _, set := os.LookupEnv(key); !set {
			if err := os.Setenv(key, value); err != nil {
				return err
			}
		}
	}
	return sc.Err()
}

// parseWarehouses reads `имя=ID,имя=ID`, for example `Основной=865270,Люберцы=644556`.
// Names must be unique and non-empty; IDs must be positive integers.
func parseWarehouses(s string) (map[string]int64, error) {
	if strings.TrimSpace(s) == "" {
		return nil, errors.New("WB_WAREHOUSES is required, for example Основной=865270,Люберцы=644556")
	}
	out := make(map[string]int64)
	for _, pair := range strings.Split(s, ",") {
		name, id, ok := strings.Cut(pair, "=")
		name = strings.TrimSpace(name)
		if !ok || name == "" {
			return nil, fmt.Errorf("WB_WAREHOUSES: %q must look like имя=ID", strings.TrimSpace(pair))
		}
		n, err := strconv.ParseInt(strings.TrimSpace(id), 10, 64)
		if err != nil || n <= 0 {
			return nil, fmt.Errorf("WB_WAREHOUSES: ID for %q must be a positive integer", name)
		}
		if _, dup := out[name]; dup {
			return nil, fmt.Errorf("WB_WAREHOUSES: warehouse %q listed twice", name)
		}
		out[name] = n
	}
	return out, nil
}

func getenv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func getInt(key string, def int) (int, error) {
	v := os.Getenv(key)
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", key, err)
	}
	return n, nil
}

func getFloat(key string, def float64) (float64, error) {
	v := os.Getenv(key)
	if v == "" {
		return def, nil
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", key, err)
	}
	return f, nil
}

func getDuration(key string, def time.Duration) (time.Duration, error) {
	v := os.Getenv(key)
	if v == "" {
		return def, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", key, err)
	}
	return d, nil
}
