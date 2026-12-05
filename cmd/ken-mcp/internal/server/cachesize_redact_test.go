package server

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	kenmcp "github.com/townsendmerino/ken/mcp"
)

// KEN_MCP_CACHE_SIZE=0 keeps a single repo's index: the same repo is served
// from the cache, a different one replaces it. (kenmcp.NewCache alone would
// read 0 as its default of 16.)
func TestLoadConfig_CacheSizeZeroKeepsOneRepo(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("KEN_MCP_MODE", "bm25")
	t.Setenv("KEN_MCP_AUTO_FETCH", "0")
	t.Setenv("KEN_MCP_CACHE_SIZE", "0")
	cfg := LoadConfig(testLogger())
	if cfg.CacheSize != 1 {
		t.Fatalf("CacheSize = %d, want 1", cfg.CacheSize)
	}

	var builds atomic.Int32
	cache := kenmcp.NewCache(cfg.CacheSize, func(ctx context.Context, source string) (*kenmcp.RepoBundle, func(), error) {
		builds.Add(1)
		return &kenmcp.RepoBundle{}, nil, nil
	})
	defer cache.Close()
	a, b := t.TempDir(), t.TempDir()
	for _, src := range []string{a, a, b, a} {
		if _, err := cache.GetBundle(context.Background(), src); err != nil {
			t.Fatal(err)
		}
	}
	if n := builds.Load(); n != 3 || cache.Len() != 1 {
		t.Fatalf("a,a,b,a: builds=%d len=%d, want 3 builds and 1 cached repo", n, cache.Len())
	}
}

// pgx accepts the password as a URL query parameter; the startup log line
// (redactDSN) must not carry it.
func TestRedactDSN_QueryPassword(t *testing.T) {
	for _, dsn := range []string{
		"postgres://db.internal:5432/app?user=svc&password=s3cret",
		"postgres://svc@db.internal/app?sslmode=require&sslpassword=s3cret",
	} {
		if got := redactDSN(dsn); strings.Contains(got, "s3cret") {
			t.Errorf("redactDSN(%q) = %q: the password reaches the stderr log", dsn, got)
		}
	}
}

// The "cloning" log line and the Build error must not carry a clone URL's
// userinfo.
func TestRepoBuilder_CloneURLUserinfoNotLogged(t *testing.T) {
	t.Setenv("KEN_ALLOW_PRIVATE_CLONE_TARGETS", "")
	logger, buf := newCapturedLogger()
	logger.Level = kenmcp.LogInfo
	rb := &repoBuilder{logger: logger, bs: &buildState{modeStr: "bm25"}, chunker: "regex", dbExtras: &dbExtras{}}
	_, _, err := rb.Build(context.Background(), "https://alice:tok3nSECRET@127.0.0.1/org/repo")
	if err == nil {
		t.Fatal("expected the loopback clone to be refused")
	}
	if strings.Contains(buf.String(), "tok3nSECRET") || strings.Contains(err.Error(), "tok3nSECRET") {
		t.Fatalf("token leaked: log=%q err=%q", buf.String(), err.Error())
	}
}
