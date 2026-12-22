// SPDX-License-Identifier: MIT

// Package db keeps Hangar's state in SQL through GORM: SQLite (pure Go, modernc.org/sqlite)
// or PostgreSQL (pgx). The schema is the models in models.go; later changes are the
// migrations in this file, applied with gormigrate.
package db

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/go-gormigrate/gormigrate/v2"
	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/driver/postgres"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
	_ "modernc.org/sqlite" // registers the "sqlite" database/sql driver
)

// ErrNotFound is a missing product, channel, release or artifact.
var ErrNotFound = errors.New("not found")

// Conflict is a change refused because of the current state (HTTP 409).
type Conflict struct{ Code, Message string }

func (e *Conflict) Error() string { return e.Message }

// Invalid is a change refused because of its input (HTTP 400).
type Invalid struct{ Code, Message string }

func (e *Invalid) Error() string { return e.Message }

func conflict(code, format string, args ...any) error {
	return &Conflict{Code: code, Message: fmt.Sprintf(format, args...)}
}

func invalid(code, format string, args ...any) error {
	return &Invalid{Code: code, Message: fmt.Sprintf(format, args...)}
}

// Actor is who makes a change, for the audit log and the publication history.
type Actor struct {
	Sub       string `json:"sub"`
	Name      string `json:"name"`
	RequestID string `json:"-"`
}

// DB is the database.
type DB struct {
	g      *gorm.DB
	driver string
}

// versionTable records the applied migrations.
const versionTable = "hangar_migrations"

// migrations are the schema changes after the initial schema, in order. A fresh database is
// created from the models in one step and gets these marked as applied. Never edit one that
// has shipped: append a new one, and change models.go to match.
var migrations = []*gormigrate.Migration{
	{
		// Channel bases, seeded with each channel's current base.
		ID: "2026122201-channel-bases",
		Migrate: func(tx *gorm.DB) error {
			if err := tx.AutoMigrate(&ChannelBase{}); err != nil {
				return err
			}
			var chans []*Channel
			if err := tx.Find(&chans).Error; err != nil {
				return err
			}
			for _, c := range chans {
				base := c.ReleaseID
				if c.RolloutPercent < 100 {
					base = c.PreviousReleaseID
				}
				if base != nil {
					if err := tx.Create(&ChannelBase{ChannelID: c.ID, ReleaseID: *base, CreatedAt: now()}).Error; err != nil {
						return err
					}
				}
			}
			return nil
		},
	},
	{
		ID:      "2026122202-uploads",
		Migrate: func(tx *gorm.DB) error { return tx.AutoMigrate(&Upload{}) },
	},
}

// Open connects and, if migrate, brings the schema up to date. driver is "sqlite" or
// "postgres". A SQLite dsn is a file path or a file: URI; the busy timeout, WAL and foreign
// key pragmas are added unless the URI sets them.
func Open(driver, dsn string, migrate bool) (*DB, error) {
	var dialector gorm.Dialector
	switch driver {
	case "postgres":
		dialector = postgres.New(postgres.Config{DSN: dsn})
	case "sqlite", "":
		driver = "sqlite"
		uri, err := sqliteURI(dsn)
		if err != nil {
			return nil, err
		}
		dialector = sqlite.Dialector{DriverName: "sqlite", DSN: uri}
	default:
		return nil, fmt.Errorf("unknown database driver %q", driver)
	}
	g, err := gorm.Open(dialector, &gorm.Config{
		Logger:                 logger.Discard,
		SkipDefaultTransaction: true,
		NowFunc:                func() time.Time { return time.Now().UTC().Truncate(time.Microsecond) },
		TranslateError:         true,
	})
	if err != nil {
		return nil, err
	}
	sqlDB, err := g.DB()
	if err != nil {
		return nil, err
	}
	if driver == "sqlite" {
		// One writer: a single connection serializes access without lock errors.
		sqlDB.SetMaxOpenConns(1)
	} else {
		sqlDB.SetMaxOpenConns(20)
		sqlDB.SetMaxIdleConns(5)
		sqlDB.SetConnMaxIdleTime(5 * time.Minute)
	}
	d := &DB{g: g, driver: driver}
	if migrate {
		if err := d.Migrate(); err != nil {
			sqlDB.Close()
			return nil, fmt.Errorf("migrate: %w", err)
		}
	}
	return d, nil
}

func sqliteURI(dsn string) (string, error) {
	if dsn == ":memory:" {
		return "file::memory:?_pragma=foreign_keys(1)", nil
	}
	path, query, _ := strings.Cut(strings.TrimPrefix(dsn, "file:"), "?")
	if path != "" && !strings.HasPrefix(path, ":memory:") {
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			return "", err
		}
	}
	for _, p := range []struct{ name, value string }{
		{"busy_timeout", "_pragma=busy_timeout(5000)"},
		{"journal_mode", "_pragma=journal_mode(WAL)"},
		{"foreign_keys", "_pragma=foreign_keys(1)"},
		{"synchronous", "_pragma=synchronous(NORMAL)"},
	} {
		if !strings.Contains(query, p.name) {
			if query != "" {
				query += "&"
			}
			query += p.value
		}
	}
	return "file:" + path + "?" + query, nil
}

// Migrate creates the schema or applies the migrations it is missing.
func (d *DB) Migrate() error {
	m := gormigrate.New(d.g, &gormigrate.Options{TableName: versionTable, IDColumnSize: 255, UseTransaction: d.driver == "postgres"}, migrations)
	m.InitSchema(func(tx *gorm.DB) error { return tx.AutoMigrate(models()...) })
	return m.Migrate()
}

// Close closes the connections.
func (d *DB) Close() error {
	sqlDB, err := d.g.DB()
	if err != nil {
		return err
	}
	return sqlDB.Close()
}

// Ping checks that the database answers.
func (d *DB) Ping(ctx context.Context) error {
	sqlDB, err := d.g.DB()
	if err != nil {
		return err
	}
	return sqlDB.PingContext(ctx)
}

// Gorm is the underlying handle, for tests.
func (d *DB) Gorm() *gorm.DB { return d.g }

func (d *DB) q(ctx context.Context) *gorm.DB { return d.g.WithContext(ctx) }

func (d *DB) tx(ctx context.Context, fn func(tx *gorm.DB) error) error {
	return d.q(ctx).Transaction(fn)
}

// forUpdate locks the selected rows on PostgreSQL. SQLite has one connection, so every
// transaction is already serialized.
func (d *DB) forUpdate(tx *gorm.DB) *gorm.DB {
	if d.driver == "postgres" {
		return tx.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	return tx
}

func notFound(err error) error {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrNotFound
	}
	return err
}

// audit writes an audit row inside tx. before and after are any JSON-encodable state (nil: none).
func audit(tx *gorm.DB, a Actor, action, target string, before, after any) error {
	enc := func(v any) string {
		if v == nil {
			return ""
		}
		b, err := json.Marshal(v)
		if err != nil {
			return ""
		}
		return string(b)
	}
	return tx.Create(&AuditEntry{
		At: time.Now().UTC().Truncate(time.Microsecond), ActorSub: a.Sub, ActorName: a.Name,
		Action: action, Target: target, Before: enc(before), After: enc(after), RequestID: a.RequestID,
	}).Error
}

// NewSecret is 256 random bits, base64url.
func NewSecret() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// Hash is how bearer secrets (session IDs, login states) are stored.
func Hash(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

func now() time.Time { return time.Now().UTC().Truncate(time.Microsecond) }

// Page is a cursor position: rows with IDs below it. 0 is the start.
type Page struct {
	Limit  int
	Cursor uint
}

func (p Page) apply(q *gorm.DB) *gorm.DB {
	if p.Cursor > 0 {
		q = q.Where("id < ?", p.Cursor)
	}
	limit := p.Limit
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	return q.Order("id DESC").Limit(limit + 1)
}

// next trims a page fetched with apply and returns the next cursor (0: no more).
func next[T any](rows []T, p Page, id func(T) uint) ([]T, uint) {
	limit := p.Limit
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if len(rows) > limit {
		return rows[:limit], id(rows[limit-1])
	}
	return rows, 0
}

// isDuplicate reports whether err is a unique constraint violation, on either database.
func isDuplicate(err error) bool {
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return true
	}
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		return pg.Code == "23505"
	}
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}
