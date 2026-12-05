package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"todoapp/internal/audit"
	"todoapp/internal/revocation"
	"todoapp/internal/store/aerospike"
	"todoapp/internal/store/mariadb"
	"todoapp/internal/store/memory"
	"todoapp/internal/todo"
	"todoapp/internal/user"
)

// stores holds the chosen store implementations.
type stores struct {
	users user.Store
	todos todo.Store
	audit audit.Log

	// The blacklist is seen only through these two narrow interfaces. With
	// Aerospike they are separate clients with separate credentials.
	blacklistReader revocation.Reader
	blacklistWriter revocation.Writer

	// ping checks the main database for the readiness probe.
	ping  func(context.Context) error
	close func()
}

func openStores(ctx context.Context, cfg config, logger *slog.Logger) (*stores, error) {
	s := &stores{ping: func(context.Context) error { return nil }}
	var closers []func()
	s.close = func() {
		for _, c := range closers {
			c()
		}
	}
	fail := func(err error) (*stores, error) {
		s.close()
		return nil, err
	}

	switch cfg.Store {
	case storeMariaDB:
		db, err := mariadb.Open(cfg.MariaDBDSN)
		if err != nil {
			return fail(err)
		}
		closers = append(closers, func() { db.Close() })
		pingCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		err = db.PingContext(pingCtx)
		cancel()
		if err != nil {
			return fail(fmt.Errorf("mariadb: ping: %w", err))
		}
		if cfg.Migrate {
			if err := mariadb.Migrate(ctx, db); err != nil {
				return fail(err)
			}
		}
		s.users, s.todos, s.audit = mariadb.NewUsers(db), mariadb.NewTodos(db), mariadb.NewAudit(db)
		s.ping = db.PingContext
	case storeMemory:
		logger.Warn("STORE=memory: data is lost on restart; for local development only")
		s.users, s.todos, s.audit = memory.NewUsers(), memory.NewTodos(), &memory.Audit{}
	default:
		return fail(errors.New("unknown STORE"))
	}

	switch cfg.BlacklistStore {
	case storeAerospike:
		readClient, err := aerospike.Connect(cfg.AerospikeReader)
		if err != nil {
			return fail(err)
		}
		closers = append(closers, readClient.Close)
		writeClient, err := aerospike.Connect(cfg.AerospikeWriter)
		if err != nil {
			return fail(err)
		}
		closers = append(closers, writeClient.Close)
		if !readClient.IsConnected() {
			// Not fatal: requests fail closed until the first sync works.
			logger.Warn("aerospike not reachable yet; requests will get 503 until the blacklist syncs")
		}
		s.blacklistReader = aerospike.New(readClient, cfg.AerospikeNamespace)
		s.blacklistWriter = aerospike.New(writeClient, cfg.AerospikeNamespace)
	case storeMemory:
		logger.Warn("BLACKLIST_STORE=memory: revocations are per instance and lost on restart; for local development only")
		bl := memory.NewRevocations()
		s.blacklistReader, s.blacklistWriter = bl, bl
	default:
		return fail(errors.New("unknown BLACKLIST_STORE"))
	}
	return s, nil
}
