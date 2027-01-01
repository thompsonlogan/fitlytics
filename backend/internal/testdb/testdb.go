// Package testdb gives integration tests a real, migrated Postgres database.
package testdb

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const envVar = "TEST_DATABASE_URL"

// New creates a throwaway database on the TEST_DATABASE_URL server, applies the
// versioned migrations and drops it when the test ends. The database named in
// the URL is only used to connect. Without the variable the test is skipped.
func New(t *testing.T) *gorm.DB {
	t.Helper()
	return NewWithSeed(t, 0, nil)
}

// NewWithSeed inserts fixtures immediately before a specific migration.
func NewWithSeed(t *testing.T, beforeVersion int, seed func(*gorm.DB)) *gorm.DB {
	t.Helper()

	dsn := os.Getenv(envVar)
	if dsn == "" {
		t.Skipf("%s is not set", envVar)
	}
	target, err := url.Parse(dsn)
	if err != nil {
		t.Fatalf("parse %s: %v", envVar, err)
	}

	admin := open(t, dsn)
	name := "test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	exec(t, admin, fmt.Sprintf("CREATE DATABASE %s", name))
	t.Cleanup(func() { exec(t, admin, fmt.Sprintf("DROP DATABASE %s WITH (FORCE)", name)) })

	target.Path = "/" + name
	params := target.Query()
	params.Set("search_path", "fitlytics,public")
	target.RawQuery = params.Encode()

	db := open(t, target.String())
	for _, path := range migrations(t) {
		if seed != nil && strings.HasPrefix(filepath.Base(path), fmt.Sprintf("V%d__", beforeVersion)) {
			seed(db)
			seed = nil
		}
		sql, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		exec(t, db, string(sql))
	}
	if seed != nil {
		t.Fatalf("migration V%d not found", beforeVersion)
	}
	return db
}

func open(t *testing.T, dsn string) *gorm.DB {
	t.Helper()
	// The simple protocol allows many statements per Exec, as migrations need.
	db, err := gorm.Open(
		postgres.New(postgres.Config{DSN: dsn, PreferSimpleProtocol: true}),
		&gorm.Config{Logger: logger.Default.LogMode(logger.Silent)},
	)
	if err != nil {
		t.Fatalf("open test database: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	return db
}

func exec(t *testing.T, db *gorm.DB, sql string) {
	t.Helper()
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sqlDB.Exec(sql); err != nil {
		t.Fatalf("exec: %v", err)
	}
}

// migrations lists the versioned files in Flyway order (V2 before V10).
func migrations(t *testing.T) []string {
	t.Helper()
	_, self, _, _ := runtime.Caller(0)
	dir := filepath.Join(filepath.Dir(self), "..", "..", "..", "database", "flyway", "sql_versioned")
	paths, err := filepath.Glob(filepath.Join(dir, "V*.sql"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no migrations in %s (%v)", dir, err)
	}

	version := func(path string) int {
		v, _, _ := strings.Cut(strings.TrimPrefix(filepath.Base(path), "V"), "__")
		n, err := strconv.Atoi(v)
		if err != nil {
			t.Fatalf("migration version of %s: %v", path, err)
		}
		return n
	}
	slices.SortFunc(paths, func(a, b string) int { return version(a) - version(b) })
	return paths
}
