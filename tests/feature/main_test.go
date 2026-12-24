package feature_test

import (
	"context"
	"fmt"
	"os"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/redis"

	"app/bootstrap"
)

// TestMain flushes the default Redis connection once before any test runs so
// that stale keys from an aborted run do not leak into the suite. It builds the
// application with laravel.New(bootstrap.Options()) because laraveltest.New
// requires a testing.TB and *testing.M does not implement it (it lacks
// ArtifactDir, Cleanup, and other TB methods). The app's Context carries the
// scope that redis.Connection needs; without it, redis.Connection panics.
func TestMain(m *testing.M) {
	flushTestRedisDB()
	os.Exit(m.Run())
}

// flushTestRedisDB builds the application, pings the default Redis connection,
// and flushes it. On any error or panic it prints a one-line notice and returns
// without calling os.Exit, so the test suite continues to run. The per-test
// OptionFunc + Keys/Del cleanups in existing tests remain the protection for
// DB 10; this helper flushes whatever REDIS_DB names (DB 0 under the current
// .env), not DB 10.
func flushTestRedisDB() {
	defer func() {
		if r := recover(); r != nil {
			fmt.Fprintf(os.Stderr, "feature: TestMain redis flush skipped (panic: %v)\n", r)
		}
	}()

	app, err := laravel.New(bootstrap.Options())
	if err != nil {
		fmt.Fprintf(os.Stderr, "feature: TestMain redis flush skipped (app build failed: %v)\n", err)
		return
	}

	ctx := app.Context(context.Background())
	rdb := redis.Connection(ctx, "default")
	if err := rdb.Ping(ctx).Err(); err != nil {
		fmt.Fprintf(os.Stderr, "feature: TestMain redis flush skipped (ping failed: %v)\n", err)
		_ = app.Close()
		return
	}

	if err := rdb.FlushDB(ctx).Err(); err != nil {
		fmt.Fprintf(os.Stderr, "feature: TestMain redis flush failed (flush error: %v)\n", err)
	}

	_ = app.Close()
}