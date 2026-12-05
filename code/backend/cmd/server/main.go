// Command server runs the Todo API.
//
// By default it uses MariaDB for users and todos and Aerospike for the token
// blacklist. STORE=memory and BLACKLIST_STORE=memory switch to in-memory
// stores for local development.
package main

import (
	"context"
	"errors"
	"expvar"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
	_ "time/tzdata" // bundle the time zone database: dueBy&tz must not depend on the host

	"todoapp/internal/auth"
	"todoapp/internal/httpapi"
	"todoapp/internal/revocation"
	"todoapp/internal/todo"
	"todoapp/internal/user"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(logger); err != nil {
		logger.Error("server stopped", "err", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	cfg, err := loadConfig()
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	st, err := openStores(ctx, cfg, logger)
	if err != nil {
		return err
	}
	defer st.close()

	users := user.NewService(st.users)
	if err := users.SeedAdmin(ctx, cfg.AdminEmail, cfg.AdminUserName, cfg.AdminPasswordHash); err != nil {
		return fmt.Errorf("seed admin: %w", err)
	}

	signer, err := auth.NewSigner(cfg.JWTSecret, cfg.JWTIssuer, cfg.AccessTokenTTL, cfg.ClockSkew)
	if err != nil {
		return err
	}
	states, err := auth.NewStateSealer(cfg.JWTSecret)
	if err != nil {
		return err
	}

	checker := revocation.NewChecker(st.blacklistReader, revocation.CheckerConfig{
		SyncInterval:  cfg.BlacklistSyncInterval,
		MaxStaleness:  cfg.AccessTokenTTL,
		LookupTimeout: cfg.BlacklistLookupTimeout,
	}, logger)
	go checker.Run(ctx)
	expvar.Publish("blacklist", expvar.Func(func() any { return checker.Stats() }))

	httpClient := &http.Client{Timeout: 10 * time.Second}
	providers := map[string]auth.Provider{}
	if cfg.Google.ClientID != "" {
		providers["google"] = auth.NewGoogle(cfg.Google, httpClient)
	}
	if cfg.GitHub.ClientID != "" {
		providers["github"] = auth.NewGitHub(cfg.GitHub, httpClient)
	}
	if len(providers) == 0 {
		logger.Warn("no OAuth provider configured: set GOOGLE_CLIENT_ID/GOOGLE_CLIENT_SECRET or GITHUB_CLIENT_ID/GITHUB_CLIENT_SECRET; OAuth sign-in answers 404 until then")
	} else if len(cfg.AllowedRedirects) == 0 {
		logger.Warn("OAuth providers configured but ALLOWED_REDIRECTS is empty: browser sign-ins from the frontend will be refused")
	}

	handler := httpapi.NewHandler(httpapi.Config{
		Users:            users,
		Todos:            todo.NewService(st.todos, users, st.audit),
		Revocations:      revocation.NewService(st.blacklistWriter, users, st.audit, cfg.AccessTokenTTL+cfg.ClockSkew),
		Checker:          checker,
		Tokens:           signer,
		States:           states,
		Providers:        providers,
		PublicBaseURL:    cfg.PublicBaseURL,
		AllowedRedirects: cfg.AllowedRedirects,
		Logger:           logger,
	})

	api := &http.Server{
		Addr:              cfg.Addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
	}

	// Internal endpoints: metrics (expvar registers /debug/vars on
	// http.DefaultServeMux) and probes. Serve them only on MetricsAddr.
	http.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	http.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		pingCtx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		switch {
		case st.ping(pingCtx) != nil:
			http.Error(w, "database unreachable", http.StatusServiceUnavailable)
		case !checker.Stats().Synced:
			http.Error(w, "token blacklist not synced yet", http.StatusServiceUnavailable)
		default:
			w.WriteHeader(http.StatusOK)
		}
	})
	internal := &http.Server{Addr: cfg.MetricsAddr, Handler: http.DefaultServeMux, ReadHeaderTimeout: 5 * time.Second}

	errc := make(chan error, 2)
	for _, srv := range []*http.Server{api, internal} {
		go func() {
			logger.Info("listening", "addr", srv.Addr)
			if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
				errc <- err
			}
		}()
	}

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	logger.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return errors.Join(api.Shutdown(shutdownCtx), internal.Shutdown(shutdownCtx))
}
