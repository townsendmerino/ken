package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/townsendmerino/aikit/v2/chunk"
	"github.com/townsendmerino/ken/engine"
	"github.com/townsendmerino/ken/internal/search"
	"github.com/townsendmerino/ken/internal/structural"
)

// newInMemoryServerClient wires our ken-mcp server to a test client over
// SDK in-memory transports. The fixture is BM25-only so no model is
// needed; the builder ignores its key and always returns the prebuilt
// Index — exercise of the cache is in cache_test.go.
func newInMemoryServerClient(t *testing.T) (context.Context, *sdk.ClientSession, func()) {
	t.Helper()
	return newInMemoryServerClientWith(t, nil)
}

// newInMemoryServerClientWith is newInMemoryServerClient with the server's Config adjusted by adjust first.
func newInMemoryServerClientWith(t *testing.T, adjust func(*Config)) (context.Context, *sdk.ClientSession, func()) {
	t.Helper()
	ix, err := search.NewWatchedIndex("../testdata/repo", search.ModeBM25, "regex", "", false)
	if err != nil {
		t.Fatalf("NewWatchedIndex: %v", err)
	}
	// Build the structural index too so JSON / markdown tests of
	// the Stage 8 tools (definition / references / callers /
	// outline / symbols) hit the populated path rather than the
	// "no structural index" branch. testdata/repo has one .py
	// file (auth.py) the extractors recognize.
	sx, err := structural.Build("../testdata/repo")
	if err != nil {
		t.Fatalf("structural.Build: %v", err)
	}
	cache := NewCache(4, func(context.Context, string) (*RepoBundle, func(), error) {
		return &RepoBundle{Index: ix, StructuralBuilder: func(context.Context) (*structural.Index, error) { return sx, nil }}, nil, nil
	})
	cfg := Config{Cache: cache, DefaultRepo: "../testdata/repo"}
	if adjust != nil {
		adjust(&cfg)
	}
	srv := NewServer(cfg)

	clientT, serverT := sdk.NewInMemoryTransports()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	srvDone := make(chan error, 1)
	go func() { srvDone <- srv.Run(ctx, serverT) }()

	cli := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "0"}, nil)
	sess, err := cli.Connect(ctx, clientT, nil)
	if err != nil {
		cancel()
		t.Fatalf("client.Connect: %v", err)
	}

	cleanup := func() {
		_ = sess.Close()
		cancel()
		<-srvDone
		cache.Close()
	}
	return ctx, sess, cleanup
}

func TestServer_ListsRegisteredTools(t *testing.T) {
	ctx, sess, cleanup := newInMemoryServerClient(t)
	defer cleanup()

	res, err := sess.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	// Default fixture wires DB=nil → reindex_db is NOT registered,
	// so the agent sees the two v0.6.0 retrieval tools plus the
	// five Stage 8 structural tools (definition / references /
	// callers / outline / symbols) plus 1.0 utilities `status` +
	// `recently_changed` (always registered). v0.8.0 Part 2 keeps
	// tools/list honest by hiding tools that would return "no DB"
	// 100% of the time.
	wantNames := map[string]bool{
		"search":           true,
		"find_related":     true,
		"definition":       true,
		"references":       true,
		"callers":          true,
		"tests_for":        true,
		"text_refs":        true,
		"outline":          true,
		"symbols":          true,
		"status":           true,
		"recently_changed": true,
	}
	// The Go typed tier's five tools are offered when go is on PATH: all
	// are answered in process, the rename plan included (ADR-062), so gopls
	// being installed or not makes no difference to this server.
	// TestServer_GoToolsFollowPath pins the cases.
	if engine.GoPath() != "" {
		for _, n := range []string{"go_references", "go_implementations", "go_uses", "go_rename_plan", "go_check_edit"} {
			wantNames[n] = true
		}
	}
	if len(res.Tools) != len(wantNames) {
		t.Fatalf("got %d tools, want %d (DB unset → reindex_db not registered)",
			len(res.Tools), len(wantNames))
	}
	got := map[string]bool{}
	for _, tl := range res.Tools {
		got[tl.Name] = true
	}
	for want := range wantNames {
		if !got[want] {
			t.Errorf("missing tool %q (have %v)", want, got)
		}
	}
	if got["reindex_db"] {
		t.Errorf("reindex_db should NOT be listed when Config.DB is nil")
	}
}

// TestServer_GoToolsFollowPath: tools/list offers the four go_* tools when a go binary is on PATH (they are answered
// in process, from the go command's package lists; no gopls is needed), and none without it. A server configured to
// ask gopls offers go_rename_plan only when gopls is there too, so it never lists a tool that can only fail.
func TestServer_GoToolsFollowPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake binaries are shell scripts")
	}
	var host *engine.GoTypedHost
	list := func() map[string]bool {
		ctx, sess, cleanup := newInMemoryServerClientWith(t, func(c *Config) { c.GoTyped = host })
		defer cleanup()
		res, err := sess.ListTools(ctx, nil)
		if err != nil {
			t.Fatalf("ListTools: %v", err)
		}
		got := map[string]bool{}
		for _, tl := range res.Tools {
			got[tl.Name] = true
		}
		return got
	}
	empty := t.TempDir()
	t.Setenv("PATH", empty)
	if got := list(); got["go_references"] || got["go_implementations"] || got["go_uses"] || got["go_rename_plan"] || got["go_check_edit"] {
		t.Errorf("neither go nor gopls on PATH, yet go_* tools are listed: %v", got)
	}
	fake := func(name string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(empty, name), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	fake("gopls")
	if got := list(); got["go_references"] || got["go_rename_plan"] {
		t.Errorf("gopls but no go on PATH, yet go_* tools are listed (gopls itself needs go): %v", got)
	}
	if err := os.Remove(filepath.Join(empty, "gopls")); err != nil {
		t.Fatal(err)
	}
	fake("go")
	if got := list(); !got["go_references"] || !got["go_implementations"] || !got["go_uses"] || !got["go_rename_plan"] || !got["go_check_edit"] {
		t.Errorf("go without gopls: want all five go_* tools (none needs gopls), got %v", got)
	}
	// a server told to ask gopls, with no gopls: no rename plan
	host = engine.NewGoTypedHost(engine.GoTypedOptions{Engine: "lsp", MaxResident: -1})
	defer host.Close()
	if got := list(); !got["go_references"] || !got["go_check_edit"] || got["go_rename_plan"] {
		t.Errorf("the lsp engine without gopls: want no rename plan, and the edit check (which never asks gopls), got %v", got)
	}
	fake("gopls")
	if got := list(); !got["go_references"] || !got["go_implementations"] || !got["go_uses"] || !got["go_rename_plan"] || !got["go_check_edit"] {
		t.Errorf("go and gopls on PATH, yet the go_* tools are not all listed: %v", got)
	}
}

func TestServer_SearchReturnsSemblyFormattedString(t *testing.T) {
	ctx, sess, cleanup := newInMemoryServerClient(t)
	defer cleanup()

	res, err := sess.CallTool(ctx, &sdk.CallToolParams{
		Name: "search",
		Arguments: map[string]any{
			"query": "validate_user",
			"mode":  "bm25",
			"top_k": 3,
		},
	})
	if err != nil {
		t.Fatalf("CallTool(search): %v", err)
	}
	if len(res.Content) == 0 {
		t.Fatal("search returned empty content")
	}
	txt, ok := res.Content[0].(*sdk.TextContent)
	if !ok {
		t.Fatalf("content type = %T, want *TextContent", res.Content[0])
	}
	// semble-format markers: header line, then a fenced ## 1. <path>:line-line [score=...] block.
	for _, want := range []string{"Search results for:", "auth.py", "[score="} {
		if !strings.Contains(txt.Text, want) {
			t.Errorf("output missing %q\n--- got ---\n%s", want, txt.Text)
		}
	}
}

// TestServer_TopKClamped pins C1: a huge client-supplied top_k must be
// clamped (not reach make([]Result,0,k) unbounded, and not overflow the
// filter over-fetch *10 into a makeslice panic). Both the search and
// find_related tools must return a normal response, not crash the server.
func TestServer_TopKClamped(t *testing.T) {
	ctx, sess, cleanup := newInMemoryServerClient(t)
	defer cleanup()

	// search with a near-MaxInt64 top_k AND a filter set → exercises both
	// the alloc and the topK*10 multiply. Pre-fix this OOMs or panics.
	res, err := sess.CallTool(ctx, &sdk.CallToolParams{
		Name: "search",
		Arguments: map[string]any{
			"query":     "validate_user",
			"mode":      "bm25",
			"top_k":     math.MaxInt64,
			"languages": []string{"py"},
		},
	})
	if err != nil {
		t.Fatalf("CallTool(search, huge top_k): %v", err)
	}
	if len(res.Content) == 0 {
		t.Fatal("search with huge top_k returned empty content (expected a normal clamped response)")
	}

	// find_related has the same unbounded alloc; a bm25 index surfaces the
	// mode error as text, but the handler still floors/clamps top_k first.
	if _, err := sess.CallTool(ctx, &sdk.CallToolParams{
		Name: "find_related",
		Arguments: map[string]any{
			"file_path": "auth.py",
			"line":      5,
			"top_k":     math.MaxInt64,
		},
	}); err != nil {
		t.Fatalf("CallTool(find_related, huge top_k): %v", err)
	}
}

// TestServer_ErrorPathHonorsJSON pins code review §4: an error/edge response
// in output:"json" mode must be valid JSON ({"error": ...}), not plain text,
// so a json-mode agent that json.Parses every result doesn't break on the
// error path. Driven via `definition` with an empty symbol (an edge return).
func TestServer_ErrorPathHonorsJSON(t *testing.T) {
	ctx, sess, cleanup := newInMemoryServerClient(t)
	defer cleanup()

	res, err := sess.CallTool(ctx, &sdk.CallToolParams{
		Name:      "definition",
		Arguments: map[string]any{"symbol": "", "output": "json"},
	})
	if err != nil {
		t.Fatalf("CallTool(definition): %v", err)
	}
	txt, ok := res.Content[0].(*sdk.TextContent)
	if !ok {
		t.Fatalf("content type = %T, want *TextContent", res.Content[0])
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(txt.Text), &m); err != nil {
		t.Fatalf("json-mode error response is not valid JSON: %v\n--- got ---\n%s", err, txt.Text)
	}
	if _, ok := m["error"]; !ok {
		t.Errorf("json-mode error response missing 'error' key: %s", txt.Text)
	}
}

func TestServer_FindRelated_NeedsSemanticMode(t *testing.T) {
	// BM25-only index → find_related must surface the "requires semantic
	// or hybrid mode" error as TEXT (not as an MCP protocol error, which
	// would disconnect some agents).
	ctx, sess, cleanup := newInMemoryServerClient(t)
	defer cleanup()

	res, err := sess.CallTool(ctx, &sdk.CallToolParams{
		Name: "find_related",
		Arguments: map[string]any{
			"file_path": "auth.py",
			"line":      5,
		},
	})
	if err != nil {
		t.Fatalf("CallTool(find_related): %v", err)
	}
	txt, ok := res.Content[0].(*sdk.TextContent)
	if !ok {
		t.Fatalf("content type = %T, want *TextContent", res.Content[0])
	}
	if !strings.Contains(txt.Text, "semantic or hybrid") {
		t.Errorf("expected BM25-mode error text, got:\n%s", txt.Text)
	}
}

// mockDB is a test double that satisfies mcp.DBIntegration. Each test
// supplies a TryRefreshFunc to control the response the reindex_db
// handler observes (success / in-progress / error). Start is a no-op
// in tests — they don't exercise the chunk-integration loop; the
// chunks-become-searchable end-to-end is covered by
// mcp/db/run_integration_test.go.
type mockDB struct {
	TryRefreshFunc func(ctx context.Context) ReindexResult
}

func (m *mockDB) Start(_ context.Context, _ func([]chunk.Chunk)) (func(), error) {
	return func() {}, nil
}

func (m *mockDB) TryRefresh(ctx context.Context) ReindexResult {
	if m.TryRefreshFunc == nil {
		return ReindexResult{}
	}
	return m.TryRefreshFunc(ctx)
}

// newReindexServerClient is the server fixture for v0.8.0 Part 2 +
// Part-3-addendum reindex_db tests. Same shape as
// newInMemoryServerClient but with a caller-supplied DBIntegration
// (via mockDB) so each test can control the result the tool's handler
// observes (success / in-progress / error).
func newReindexServerClient(t *testing.T, dbi DBIntegration) (context.Context, *sdk.ClientSession, func()) {
	t.Helper()
	ix, err := search.NewWatchedIndex("../testdata/repo", search.ModeBM25, "regex", "", false)
	if err != nil {
		t.Fatalf("NewWatchedIndex: %v", err)
	}
	cache := NewCache(4, func(context.Context, string) (*RepoBundle, func(), error) {
		return &RepoBundle{Index: ix}, nil, nil
	})
	srv := NewServer(Config{Cache: cache, DefaultRepo: "../testdata/repo", DB: dbi})

	clientT, serverT := sdk.NewInMemoryTransports()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	srvDone := make(chan error, 1)
	go func() { srvDone <- srv.Run(ctx, serverT) }()

	cli := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "0"}, nil)
	sess, err := cli.Connect(ctx, clientT, nil)
	if err != nil {
		cancel()
		t.Fatalf("client.Connect: %v", err)
	}
	cleanup := func() {
		_ = sess.Close()
		cancel()
		<-srvDone
		cache.Close()
	}
	return ctx, sess, cleanup
}

// TestReindexDBTool_Registered confirms that when Config.DB is
// non-nil, the tool appears in tools/list alongside search +
// find_related.
func TestReindexDBTool_Registered(t *testing.T) {
	ctx, sess, cleanup := newReindexServerClient(t, &mockDB{
		TryRefreshFunc: func(context.Context) ReindexResult {
			return ReindexResult{Elapsed: 5 * time.Millisecond}
		},
	})
	defer cleanup()

	res, err := sess.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	got := map[string]bool{}
	for _, tl := range res.Tools {
		got[tl.Name] = true
	}
	for _, want := range []string{"search", "find_related", "reindex_db"} {
		if !got[want] {
			t.Errorf("missing tool %q (have %v)", want, got)
		}
	}
}

// TestReindexDBTool_NoDB confirms that with Config.Reindex unset the
// tool is NOT registered (we don't want a tool that returns "no DB"
// 100% of the time). Sibling assertion to the updated
// TestServer_ListsBothTools above; kept separate so its name surfaces
// the no-DB behavior explicitly in -v output.
func TestReindexDBTool_NoDB(t *testing.T) {
	ctx, sess, cleanup := newInMemoryServerClient(t) // Reindex=nil
	defer cleanup()

	res, err := sess.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	for _, tl := range res.Tools {
		if tl.Name == "reindex_db" {
			t.Fatalf("reindex_db must not be registered when Config.Reindex is nil")
		}
	}
	// Calling the tool by name should also error at the protocol layer
	// (tool not found), but the SDK's behavior for an unknown tool name
	// is not part of ken's wire contract — the ListTools check above is
	// the load-bearing assertion.
}

// TestReindexDBTool_Success verifies the success path renders the
// "Reindexed in Nms" text response and passes elapsed-ms through from
// the callback.
func TestReindexDBTool_Success(t *testing.T) {
	const elapsed = 142 * time.Millisecond
	ctx, sess, cleanup := newReindexServerClient(t, &mockDB{
		TryRefreshFunc: func(context.Context) ReindexResult {
			return ReindexResult{Elapsed: elapsed}
		},
	})
	defer cleanup()

	res, err := sess.CallTool(ctx, &sdk.CallToolParams{
		Name:      "reindex_db",
		Arguments: map[string]any{},
	})
	if err != nil {
		t.Fatalf("CallTool(reindex_db): %v", err)
	}
	txt := res.Content[0].(*sdk.TextContent).Text
	if !strings.Contains(txt, "Reindexed in 142ms") {
		t.Errorf("expected 'Reindexed in 142ms', got: %s", txt)
	}
}

// TestReindexDBTool_InProgress: when the callback signals InProgress,
// the agent-facing response is the documented "already in progress"
// text — no timing data leaked, no error markers.
func TestReindexDBTool_InProgress(t *testing.T) {
	ctx, sess, cleanup := newReindexServerClient(t, &mockDB{
		TryRefreshFunc: func(context.Context) ReindexResult {
			return ReindexResult{InProgress: true}
		},
	})
	defer cleanup()

	res, err := sess.CallTool(ctx, &sdk.CallToolParams{
		Name:      "reindex_db",
		Arguments: map[string]any{},
	})
	if err != nil {
		t.Fatalf("CallTool(reindex_db): %v", err)
	}
	txt := res.Content[0].(*sdk.TextContent).Text
	if !strings.Contains(txt, "Reindex already in progress") {
		t.Errorf("expected 'Reindex already in progress' text, got: %s", txt)
	}
}

// TestReindexDBTool_Error: when the callback returns Err, the agent-
// facing response includes the error text verbatim. We don't try to
// classify the error (transient vs fatal) — that's the agent's call.
func TestReindexDBTool_Error(t *testing.T) {
	// A pgconn connect failure names the internal host, service account,
	// database, and a private IP. The tool result reaches the MODEL's context,
	// so it must be sanitized (audit db/mcp #4) — never the raw error.
	const errText = "db: Refresh: db: connect: failed to connect to `host=prod-pg.internal user=ken_ro database=billing`: dial tcp 10.0.0.5:5432: connect: connection refused"
	ctx, sess, cleanup := newReindexServerClient(t, &mockDB{
		TryRefreshFunc: func(context.Context) ReindexResult {
			return ReindexResult{Err: &mockError{errText}}
		},
	})
	defer cleanup()

	res, err := sess.CallTool(ctx, &sdk.CallToolParams{
		Name:      "reindex_db",
		Arguments: map[string]any{},
	})
	if err != nil {
		t.Fatalf("CallTool(reindex_db): %v", err)
	}
	txt := res.Content[0].(*sdk.TextContent).Text
	if !strings.Contains(txt, "Reindex failed:") {
		t.Errorf("expected 'Reindex failed:' prefix, got: %s", txt)
	}
	for _, leak := range []string{"prod-pg.internal", "ken_ro", "billing", "10.0.0.5", "host=", "user="} {
		if strings.Contains(txt, leak) {
			t.Errorf("reindex_db result leaked %q into the model context: %s", leak, txt)
		}
	}
}

type mockError struct{ msg string }

func (e *mockError) Error() string { return e.msg }

func TestDefaultInstructions_ContainsRecallGuidance(t *testing.T) {
	// v0.8.1 Part A: the default instructions tell agent planners that
	// ken is relevance-optimized and they should fall back to grep for
	// exhaustive operations. Sanity check the surfaced text contains
	// the load-bearing tokens of that framing — not the exact phrasing
	// (which can drift), but the planner-visible cues.
	cache := NewCache(2, func(context.Context, string) (*RepoBundle, func(), error) {
		t.Fatal("builder should not be invoked just to read instructions")
		return nil, nil, nil
	})
	srv := NewServer(Config{Cache: cache})

	clientT, serverT := sdk.NewInMemoryTransports()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	go srv.Run(ctx, serverT)
	cli := sdk.NewClient(&sdk.Implementation{Name: "t"}, nil)
	sess, err := cli.Connect(ctx, clientT, nil)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer sess.Close()

	init := sess.InitializeResult()
	if init == nil {
		t.Fatal("InitializeResult was nil")
	}
	instr := init.Instructions

	wantSubstrings := []string{
		"ken",
		"grep",
		"100% recall",
		"isn't designed for exhaustive enumeration",
	}
	for _, want := range wantSubstrings {
		if !strings.Contains(instr, want) {
			t.Errorf("default instructions missing %q\ngot: %q", want, instr)
		}
	}

	// The hardcoded "82-91% recall at K=10" framing from v0.8.0 was
	// deliberately removed in v0.8.1 — hardcoded numbers date the
	// instructions when ken's pipeline improves. If it sneaks back
	// in, the deletion was undone.
	for _, banned := range []string{"82", "91%", "K=10"} {
		if strings.Contains(instr, banned) {
			t.Errorf("default instructions still contain hardcoded recall number %q (should be qualitative framing)\ngot: %q", banned, instr)
		}
	}
}

func TestServer_NoRepoNoDefault_ReturnsValidationText(t *testing.T) {
	// Build a server WITHOUT a default repo. Tools should reject a call
	// that also omits `repo` — as text, not a protocol error.
	cache := NewCache(2, func(context.Context, string) (*RepoBundle, func(), error) {
		t.Fatal("builder should not be invoked when repo is missing")
		return nil, nil, nil
	})
	srv := NewServer(Config{Cache: cache})

	clientT, serverT := sdk.NewInMemoryTransports()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	go srv.Run(ctx, serverT)
	cli := sdk.NewClient(&sdk.Implementation{Name: "t"}, nil)
	sess, err := cli.Connect(ctx, clientT, nil)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer sess.Close()

	res, err := sess.CallTool(ctx, &sdk.CallToolParams{
		Name:      "search",
		Arguments: map[string]any{"query": "anything"},
	})
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	txt := res.Content[0].(*sdk.TextContent).Text
	if !strings.Contains(txt, "no repo specified") {
		t.Errorf("expected 'no repo specified' text, got: %s", txt)
	}
}

// TestSafeDBErrorMessage: the reindex_db error path must never leak DB
// credentials or internal topology into the model's context (audit db/mcp #4).
func TestSafeDBErrorMessage(t *testing.T) {
	// audit db#4 leftover — allowlist: driver text is NEVER forwarded, so an
	// introspect/permission error can't leak schema OR credential detail. Only
	// the fixed messages ("could not connect" / "the database operation
	// failed") reach the agent; the full error is in the server logs.
	leakCases := []struct {
		name   string
		err    error
		leaks  []string
		expect string
	}{
		{
			"pgconn connect (host/user/db/IP)",
			errors.New("db: Refresh: db: connect: failed to connect to `host=prod-pg.internal user=ken_ro database=billing`: dial tcp 10.0.0.5:5432: connect: connection refused"),
			[]string{"prod-pg.internal", "ken_ro", "billing", "10.0.0.5"},
			"could not connect",
		},
		{
			`mysql "denied for user 'x'@'ip'" via ping`,
			errors.New("db: Refresh: db: mysql ping: Error 1045 (28000): Access denied for user 'ken_ro'@'10.1.2.3' (using password: YES)"),
			[]string{"ken_ro", "10.1.2.3"},
			"could not connect",
		},
		{
			"sqlite on-disk path via file wrapper",
			errors.New("db: Refresh: db: sqlite file /home/ken/secret/app.db: unable to open database file"),
			[]string{"/home/ken/secret/app.db"},
			"could not connect",
		},
		{
			// The exact leftover the re-audit named: mysql "denied TO user"
			// (not "for user") in an INTROSPECT wrapper — the old denylist
			// missed both. Allowlist collapses it to the generic op message.
			`mysql "denied to user" via introspect`,
			errors.New("db: Refresh: db: mysql introspect: list routines: Error 1142 (42000): SELECT command denied to user 'ken_ro'@'10.1.2.3'"),
			[]string{"ken_ro", "10.1.2.3"},
			"the database operation failed",
		},
		{
			// A table literally named "connections" must NOT be misclassified
			// as a connection failure by a bare Contains(s,"connect").
			"query error naming a connections table",
			errors.New("db: Refresh: db: introspect: permission denied for table connections"),
			[]string{"connections"},
			"the database operation failed",
		},
	}
	for _, tc := range leakCases {
		got := safeDBErrorMessage(tc.err)
		if !strings.Contains(got, tc.expect) {
			t.Errorf("%s: message = %q, want it to contain %q", tc.name, got, tc.expect)
		}
		for _, leak := range tc.leaks {
			if strings.Contains(got, leak) {
				t.Errorf("%s: leaked %q: %q", tc.name, leak, got)
			}
		}
	}
}

// The default instructions name a typed tool only on a server that offers it.
func TestDefaultInstructions_NameOnlyTheTypedToolsOffered(t *testing.T) {
	none := defaultInstructions(typedTools{})
	for _, tool := range []string{"go_references", "go_rename_plan", "go_check_edit", "ts_check_edit", "py_check_edit"} {
		if strings.Contains(none, tool) {
			t.Errorf("a server with no typed tool names %s:\n%s", tool, none)
		}
	}
	if strings.Contains(none, "For refactors, renames") {
		t.Error("the instructions still send every refactor and rename to grep")
	}
	all := defaultInstructions(typedTools{goTools: true, goRename: true, ts: true, py: true})
	for _, want := range []string{"go_references", "go_rename_plan", "`go_check_edit` (Go) or `ts_check_edit` (TypeScript, JavaScript) or `py_check_edit` (Python)", "100% recall"} {
		if !strings.Contains(all, want) {
			t.Errorf("a server with every typed tool lacks %q:\n%s", want, all)
		}
	}
	if noRename := defaultInstructions(typedTools{goTools: true}); strings.Contains(noRename, "go_rename_plan") || !strings.Contains(noRename, "go_references") {
		t.Errorf("a server without go_rename_plan: %s", noRename)
	}
	if tsOnly := defaultInstructions(typedTools{ts: true}); strings.Contains(tsOnly, "go_") || !strings.Contains(tsOnly, "ts_check_edit") {
		t.Errorf("a TypeScript-only server: %s", tsOnly)
	}
}
