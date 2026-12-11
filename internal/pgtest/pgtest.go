package pgtest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mgfan1/gophkeeper/internal/server/storage/postgres"
	"github.com/mgfan1/gophkeeper/migrations"
)

// EnvDSN - переменная со строкой подключения к серверу PostgreSQL для тестов.
const EnvDSN = "TEST_DATABASE_DSN"

const namePrefix = "gophkeeper_test_"

var shared struct {
	ran  bool
	dsn  string
	pool *pgxpool.Pool
	err  error
}

// Main создаёт базу тестового бинаря с настоящими миграциями, запускает тесты m и удаляет базу.
func Main(m *testing.M) {
	shared.ran = true
	dsn := os.Getenv(EnvDSN)
	if dsn == "" {
		m.Run()
		return
	}

	ctx := context.Background()
	name, pool, err := createDatabase(ctx, dsn)
	if err == nil {
		err = postgres.Migrate(ctx, pool, migrations.FS)
	}
	shared.pool, shared.err = pool, err
	if name != "" {
		shared.dsn = withDatabase(dsn, name)
	}

	m.Run()

	if pool != nil {
		pool.Close()
	}
	if name != "" {
		if err := dropDatabase(ctx, dsn, name); err != nil {
			fmt.Fprintf(os.Stderr, "pgtest: база %s не удалена: %v\n", name, err)
		}
	}
}

// Pool возвращает пул базы тестового бинаря или пропускает тест без TEST_DATABASE_DSN.
func Pool(tb testing.TB) *pgxpool.Pool {
	tb.Helper()

	if os.Getenv(EnvDSN) == "" {
		tb.Skip("нет " + EnvDSN)
	}
	if !shared.ran {
		tb.Fatal("pgtest: TestMain пакета не вызывает pgtest.Main")
	}
	if shared.err != nil {
		tb.Fatalf("pgtest: тестовая база: %v", shared.err)
	}
	return shared.pool
}

// DSN возвращает строку подключения к базе тестового бинаря или пропускает тест без TEST_DATABASE_DSN.
func DSN(tb testing.TB) string {
	tb.Helper()

	Pool(tb)
	return shared.dsn
}

// EmptyPool создаёт пустую базу на один тест и удаляет её после теста.
func EmptyPool(tb testing.TB) *pgxpool.Pool {
	tb.Helper()

	dsn := os.Getenv(EnvDSN)
	if dsn == "" {
		tb.Skip("нет " + EnvDSN)
	}
	name, pool, err := createDatabase(tb.Context(), dsn)
	if err != nil {
		tb.Fatalf("pgtest: пустая база: %v", err)
	}
	tb.Cleanup(func() {
		pool.Close()
		if err := dropDatabase(context.Background(), dsn, name); err != nil {
			tb.Errorf("pgtest: база %s не удалена: %v", name, err)
		}
	})
	return pool
}

// EmptyDSN создаёт пустую базу на один тест, возвращает строку подключения к ней и удаляет базу после теста.
func EmptyDSN(tb testing.TB) string {
	tb.Helper()

	pool := EmptyPool(tb)
	return withDatabase(os.Getenv(EnvDSN), pool.Config().ConnConfig.Database)
}

func createDatabase(ctx context.Context, dsn string) (string, *pgxpool.Pool, error) {
	suffix := make([]byte, 8)
	if _, err := rand.Read(suffix); err != nil {
		return "", nil, fmt.Errorf("random suffix: %w", err)
	}
	name := namePrefix + hex.EncodeToString(suffix)

	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return "", nil, fmt.Errorf("connect to %s: %w", EnvDSN, err)
	}
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()
	if _, err := conn.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()); err != nil {
		return "", nil, fmt.Errorf("create database: %w", err)
	}

	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return name, nil, fmt.Errorf("parse %s: %w", EnvDSN, err)
	}
	cfg.ConnConfig.Database = name
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return name, nil, fmt.Errorf("open pool: %w", err)
	}
	return name, pool, nil
}

func dropDatabase(ctx context.Context, dsn, name string) error {
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return fmt.Errorf("connect to %s: %w", EnvDSN, err)
	}
	defer func() { _ = conn.Close(ctx) }()
	if _, err := conn.Exec(ctx, "DROP DATABASE IF EXISTS "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)"); err != nil {
		return fmt.Errorf("drop database: %w", err)
	}
	return nil
}

func withDatabase(dsn, name string) string {
	u, err := url.Parse(dsn)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		return strings.TrimSpace(dsn) + " dbname=" + name
	}
	u.Path = "/" + name
	return u.String()
}
