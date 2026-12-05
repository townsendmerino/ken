package mcp

import (
	"context"
	"strings"
	"testing"
)

// A clone URL carrying credentials (https://user:token@host/...) must not
// come back in a tool's error text with the userinfo intact.
func TestCloneURLUserinfo_NotInToolErrors(t *testing.T) {
	t.Setenv(envAllowPrivateClone, "")
	cache := NewCache(2, func(ctx context.Context, source string) (*RepoBundle, func(), error) {
		dir, cleanup, err := CloneShallow(ctx, source)
		if err != nil {
			return nil, nil, err
		}
		cleanup()
		_ = dir
		return &RepoBundle{}, nil, nil
	})
	defer cache.Close()
	cfg := &Config{Cache: cache}
	repo := "https://alice:tok3nSECRET@127.0.0.1/org/repo.git"

	res, _, _ := handleSearch(context.Background(), cfg, SearchArgs{Query: "x", Repo: repo})
	if got := extractText(t, res); strings.Contains(got, "tok3nSECRET") {
		t.Errorf("search error text carries the token: %q", got)
	}
	res, _, _ = handleDefinition(context.Background(), cfg, DefinitionArgs{Symbol: "x", repoArg: repoArg{Repo: repo}})
	if got := extractText(t, res); strings.Contains(got, "tok3nSECRET") {
		t.Errorf("definition error text carries the token: %q", got)
	}
	res, _, _ = handleRecentlyChanged(context.Background(), cfg, RecentlyChangedArgs{Repo: repo})
	if got := extractText(t, res); strings.Contains(got, "tok3nSECRET") {
		t.Errorf("recently_changed error text carries the token: %q", got)
	}
}
