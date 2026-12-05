package main

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"todoapp/internal/auth"
	"todoapp/internal/store/aerospike"
)

// Store choices. The defaults are the production stores. "memory" is for
// local development only: data is lost on restart, and with a memory
// blacklist every instance has its own.
const (
	storeMariaDB   = "mariadb"
	storeAerospike = "aerospike"
	storeMemory    = "memory"
)

// config is read from environment variables.
type config struct {
	Addr        string // API listen address
	MetricsAddr string // internal listen address for /debug/vars; keep it off the public network

	JWTSecret      []byte
	JWTIssuer      string
	AccessTokenTTL time.Duration
	ClockSkew      time.Duration

	BlacklistSyncInterval  time.Duration
	BlacklistLookupTimeout time.Duration

	Store      string // mariadb | memory
	MariaDBDSN string
	Migrate    bool // create missing tables on startup

	BlacklistStore     string // aerospike | memory
	AerospikeNamespace string
	// Two credentials for the blacklist (Aerospike Enterprise RBAC): the
	// reader can only read it, the writer is used by admin endpoints only.
	AerospikeReader aerospike.ClientConfig
	AerospikeWriter aerospike.ClientConfig

	AdminEmail        string
	AdminUserName     string
	AdminPasswordHash string

	PublicBaseURL    string
	AllowedRedirects []string
	Google, GitHub   auth.ClientConfig
}

func loadConfig() (config, error) {
	var errs []error
	duration := func(key string, def time.Duration) time.Duration {
		v := os.Getenv(key)
		if v == "" {
			return def
		}
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 {
			errs = append(errs, fmt.Errorf("%s: want a positive duration like 15m, got %q", key, v))
		}
		return d
	}
	str := func(key, def string) string {
		if v := os.Getenv(key); v != "" {
			return v
		}
		return def
	}

	c := config{
		Addr:                   str("ADDR", ":8080"),
		MetricsAddr:            str("METRICS_ADDR", "127.0.0.1:9090"),
		JWTSecret:              []byte(os.Getenv("JWT_SECRET")),
		JWTIssuer:              str("JWT_ISSUER", "todoapp"),
		AccessTokenTTL:         duration("ACCESS_TOKEN_TTL", 15*time.Minute),
		ClockSkew:              duration("CLOCK_SKEW", time.Minute),
		BlacklistSyncInterval:  duration("BLACKLIST_SYNC_INTERVAL", 5*time.Second),
		BlacklistLookupTimeout: duration("BLACKLIST_LOOKUP_TIMEOUT", 20*time.Millisecond),
		Store:                  str("STORE", storeMariaDB),
		MariaDBDSN:             os.Getenv("MARIADB_DSN"),
		Migrate:                str("DB_MIGRATE", "true") == "true",
		BlacklistStore:         str("BLACKLIST_STORE", storeAerospike),
		AerospikeNamespace:     str("AEROSPIKE_NAMESPACE", "auth"),
		AerospikeReader: aerospike.ClientConfig{
			Hosts:    str("AEROSPIKE_HOSTS", "127.0.0.1:3000"),
			User:     os.Getenv("AEROSPIKE_READER_USER"),
			Password: os.Getenv("AEROSPIKE_READER_PASSWORD"),
		},
		AerospikeWriter: aerospike.ClientConfig{
			Hosts:    str("AEROSPIKE_HOSTS", "127.0.0.1:3000"),
			User:     os.Getenv("AEROSPIKE_WRITER_USER"),
			Password: os.Getenv("AEROSPIKE_WRITER_PASSWORD"),
		},
		AdminEmail:        str("ADMIN_EMAIL", "admin@todo.local"),
		AdminUserName:     str("ADMIN_USER_NAME", "admin"),
		AdminPasswordHash: os.Getenv("ADMIN_PASSWORD_HASH"),
		PublicBaseURL:     str("PUBLIC_BASE_URL", "http://localhost:8080"),
		Google:            auth.ClientConfig{ClientID: os.Getenv("GOOGLE_CLIENT_ID"), ClientSecret: os.Getenv("GOOGLE_CLIENT_SECRET")},
		GitHub:            auth.ClientConfig{ClientID: os.Getenv("GITHUB_CLIENT_ID"), ClientSecret: os.Getenv("GITHUB_CLIENT_SECRET")},
	}
	for _, r := range strings.Split(os.Getenv("ALLOWED_REDIRECTS"), ",") {
		if r = strings.TrimSpace(r); r != "" {
			c.AllowedRedirects = append(c.AllowedRedirects, r)
		}
	}

	if len(c.JWTSecret) < auth.MinKeyLen {
		errs = append(errs, fmt.Errorf("JWT_SECRET: must be at least %d bytes", auth.MinKeyLen))
	}
	if c.AdminPasswordHash == "" {
		// No default password, ever. Make a hash with: go run ./cmd/hashpw
		errs = append(errs, errors.New("ADMIN_PASSWORD_HASH: required; generate one with `go run ./cmd/hashpw`"))
	}
	switch c.Store {
	case storeMariaDB:
		if c.MariaDBDSN == "" {
			errs = append(errs, errors.New("MARIADB_DSN: required when STORE=mariadb"))
		}
	case storeMemory:
	default:
		errs = append(errs, fmt.Errorf("STORE: want %q or %q, got %q", storeMariaDB, storeMemory, c.Store))
	}
	switch c.BlacklistStore {
	case storeAerospike, storeMemory:
	default:
		errs = append(errs, fmt.Errorf("BLACKLIST_STORE: want %q or %q, got %q", storeAerospike, storeMemory, c.BlacklistStore))
	}
	return c, errors.Join(errs...)
}
