package mcp

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/townsendmerino/aikit/v2/chunk"
	"github.com/townsendmerino/ken/engine"
)

// DBIntegration is the seam between mcp.Run / mcp.NewServer and a
// Tier-2 DB provider (typically *mcp/db.Refresher; mock impls in
// tests). The v0.8.0 Part 3 addendum (ADR-020) bundles both
// chunk-integration (Start) and tool invocation (TryRefresh) into
// one interface so the same provider drives both surfaces.
//
// Lifecycle:
//
//   - Start is called once by mcp.Run (or NewServer's caller) AFTER
//     the index is built. The onExtras callback fires each time the
//     provider has fresh DB chunks ready (initial introspection,
//     interval ticks, LISTEN/NOTIFY, agent-triggered reindex). The
//     receiver should treat each onExtras call as a complete
//     snapshot replacement, not an append — see *Index.WithExtraChunks
//     for the production pattern. The returned cleanup func is
//     deferred by the caller; canceling ctx is the secondary signal.
//
//   - TryRefresh is invoked by the reindex_db MCP tool handler. It
//     MUST be fail-fast on contention (return InProgress: true rather
//     than block) because the agent is waiting on the MCP response.
//
// Implementations must be safe to call TryRefresh concurrently with
// in-flight onExtras callbacks AND with other TryRefresh callers.
// *mcp/db.Refresher satisfies this via the underlying
// internal/db.Refresher's mutex serialization (the four blocking
// trigger sources + TryLock for the fifth — ADR-020 Part 2).
//
// The mcp package stays internal/db-free: this interface is what
// callers (cmd/ken-mcp; SDK authors using mcp.Run + mcp/db) implement
// in their layer. The v0.6.0 binary-size contract holds — see
// TestBinary_MCPPackageStaysDBFree.
type DBIntegration interface {
	// Start registers onExtras as the swap callback that fires on
	// each refresh. Starts whatever interval / LISTEN goroutines the
	// implementation needs. Returns a cleanup func the caller MUST
	// defer; canceling ctx is also honored.
	Start(ctx context.Context, onExtras func([]chunk.Chunk)) (cleanup func(), err error)

	// TryRefresh triggers an immediate refresh and returns the
	// outcome. Fail-fast on contention: in-flight refreshes (interval
	// tick, LISTEN burst, SIGHUP, prior TryRefresh) cause this call
	// to return ReindexResult{InProgress: true} without queuing.
	TryRefresh(ctx context.Context) ReindexResult
}

// ReindexResult is the outcome of one reindex attempt. Exactly one of
// InProgress=true, Err!=nil, or "everything else (success)" is the
// agent-facing case; the handler picks the message based on that.
type ReindexResult struct {
	// InProgress is true if another refresh is currently holding the
	// Refresher's mutex (interval ticker, SIGHUP, LISTEN/NOTIFY
	// listener, or a prior reindex_db call). The handler reports
	// "already in progress" without waiting. NEVER set true when
	// Err is also non-nil — they're mutually exclusive.
	InProgress bool

	// Elapsed is wall-clock duration of the refresh, measured by the
	// callback wrapper. Surfaced to the agent so it can reason about
	// whether to retry-on-stale or trust the freshness.
	Elapsed time.Duration

	// Err is non-nil on real failure (connection error, query failure).
	// InProgress is false in this case; the handler surfaces a
	// credential/topology-sanitized message (safeDBErrorMessage, audit
	// db/mcp #4) — never the raw error, which names host/user/database.
	Err error
}

// Config is the wiring for a ken-mcp server. Defaults applied by
// NewServer for any zero value.
type Config struct {
	Cache         *Cache // repo→Index cache (required)
	DefaultRepo   string // optional pre-configured source; if set, tools may be called without a `repo` arg
	Mode          Mode   // default ModeHybrid (see api_aliases.go for the constants)
	Chunker       string // default "regex"
	Instructions  string // server-instructions string; default mirrors semble's
	ServerName    string // default "ken"
	ServerVersion string // default "0"

	// GoTyped, when non-nil, is the host the go_* tools open the Go typed tier through: it keeps resident gopls
	// processes and remembered answers between calls (ADR-060), as its engine.GoTypedOptions allow. nil (or a host
	// built from zero options) keeps nothing: each call starts and stops the gopls processes it needs.
	GoTyped *engine.GoTypedHost

	// DB, when non-nil, registers the v0.8.0 reindex_db MCP tool
	// (ADR-020 Part 2) and wires Tier-2 chunk integration via the
	// caller's swap target (ADR-020 Part 3 addendum). nil = tool
	// not registered + no chunk integration; the agent's tools/list
	// won't show reindex_db at all when no DB is configured, which
	// keeps the tool surface honest.
	//
	// cmd/ken-mcp wires this with a *mcp/db.Refresher whose Start
	// callback writes to the WatchedIndex.SetExtraChunks of the
	// pre-warmed default-repo Index. SDK authors using mcp.Run wire
	// the same *mcp/db.Refresher; mcp.Run's Start callback updates
	// an atomic.Pointer[search.Index] via WithExtraChunks.
	DB DBIntegration

	// TelemetryLog, when non-nil, is called once per search tool
	// invocation with the per-query timing breakdown. Used by
	// cmd/ken-mcp to emit an info-level stderr line per query when
	// the log level permits. The callback runs on the request
	// goroutine BEFORE the response is returned, so it should be
	// cheap (a single Logf is fine).
	//
	// Setting this knob also enables telemetry collection in the
	// search code path — leave nil to opt out of the (small) per-
	// query timing overhead.
	TelemetryLog func(query string, t Telemetry)

	// TelemetryInResponse, when true, appends a "[telemetry]" line
	// to the search tool response body so the agent can see timing
	// alongside results. Off by default — adding fields to the agent-
	// facing wire format is a behavior change and should be opt-in
	// (cmd/ken-mcp gates this behind KEN_MCP_RERANK_TELEMETRY=1).
	//
	// Setting this knob also enables telemetry collection. Like
	// TelemetryLog, leave false to skip the overhead.
	TelemetryInResponse bool

	// UsageRecorder, when non-nil, receives one Record call per
	// successful search / find_related invocation. cmd/ken-mcp wires
	// a *usage.Recorder writing to ~/.ken/savings.jsonl by default;
	// nil disables tracking (no file writes, no per-call overhead).
	// See internal/usage for the privacy contract — only counts and
	// timestamps are persisted, never query text or file paths.
	UsageRecorder UsageRecorder

	// EmbedModelDir and RerankModelDir, when set, are the model directories
	// the server loads from; the status tool reports on them. Empty makes the
	// status tool report on the CLI's directories instead: KEN_MODEL_DIR /
	// KEN_RERANK_MODEL_DIR, else ~/.ken/model and ~/.ken/rerank-model. A
	// server that loads from other directories must set these; cmd/ken-mcp
	// sets them from KEN_MCP_MODEL_DIR and KEN_MCP_RERANK_MODEL_DIR.
	// Best-effort (added after 1.0).
	EmbedModelDir  string
	RerankModelDir string

	// Logf, when non-nil, is a warn-level server log sink (stderr in
	// cmd/ken-mcp). Used to log the FULL database error before it is
	// credential-sanitized for the agent (audit R5-2): the reindex_db
	// reply promises "check the ken-mcp server logs for details", and
	// the nil-receiver / not-started sentinels never pass through
	// doRefresh's logging — so without this they'd be logged nowhere.
	// nil discards (SDK authors who don't wire a logger). Never write
	// to stdout from here — that corrupts the JSON-RPC channel.
	Logf func(format string, args ...any)
}

// UsageRecorder is the minimal seam mcp/server.go uses to log a
// successful tool call. The concrete implementation lives in
// internal/usage to keep that package's deps + privacy contract
// isolated from the MCP wire layer.
type UsageRecorder interface {
	Record(callType string, results, snippetChars, fileChars int)
}

// CheckRecorder is what a UsageRecorder may also implement to count edit checks (go_check_edit, ts_check_edit,
// py_check_edit): the tool, what the check came to (engine.EditCheckOutcome) and how many new errors it found. A
// recorder without it counts no checks.
type CheckRecorder interface {
	RecordCheck(callType, outcome string, findings int)
}

// recordCheck counts one edit check, when the server's recorder can.
func recordCheck(cfg *Config, tool string, err error, findings int, clean bool) {
	if rec, ok := cfg.UsageRecorder.(CheckRecorder); ok && rec != nil {
		rec.RecordCheck(tool, engine.EditCheckOutcome(err, findings, clean), findings)
	}
}

// NewServer returns an MCP server with `search` and `find_related`
// registered. The server speaks JSON-RPC over whatever Transport the
// caller passes to server.Run — ken-mcp uses sdk.StdioTransport.
//
// Stability: 1.0-stable. The signature stays committed across 1.0+
// minors. cmd/ken-mcp is the canonical consumer; SDK authors building
// embedded-corpus servers usually want [Run] instead. New optional
// fields on [Config] land additively.
func NewServer(cfg Config) *sdk.Server {
	if cfg.ServerName == "" {
		cfg.ServerName = "ken"
	}
	if cfg.ServerVersion == "" {
		cfg.ServerVersion = "0"
	}
	if cfg.Chunker == "" {
		cfg.Chunker = "regex"
	}
	// Which typed tools this server offers is decided once, here: the instructions name the ones that are offered and
	// no others.
	gt := goTierFor(&cfg)
	typed := typedTools{
		goTools:  gt.tools,
		goRename: gt.rename,
		ts:       tsToolsAvailable(&cfg),
		py:       pyToolsAvailable(&cfg),
	}
	typed.pyRename = typed.py && pyRenameAvailable(&cfg)
	if cfg.Instructions == "" {
		cfg.Instructions = defaultInstructions(typed)
	}

	srv := sdk.NewServer(&sdk.Implementation{
		Name:    cfg.ServerName,
		Version: cfg.ServerVersion,
	}, &sdk.ServerOptions{Instructions: cfg.Instructions})

	sdk.AddTool(srv, &sdk.Tool{
		Name: "search",
		Description: "Search a codebase with a natural-language or code query. " +
			"Pass a git URL or local path as `repo` to index it on demand; indexes are cached for the session. " +
			"Use this to find where something is implemented, understand a library, or locate related code.",
	}, func(ctx context.Context, req *sdk.CallToolRequest, args SearchArgs) (*sdk.CallToolResult, any, error) {
		stop := startProgressHeartbeat(ctx, req, "ken search")
		defer stop()
		return handleSearch(ctx, &cfg, args)
	})

	sdk.AddTool(srv, &sdk.Tool{
		Name: "find_related",
		Description: "Find code chunks semantically similar to a specific location in a file. " +
			"Use after `search` to explore related implementations or callers. " +
			"Pass file_path and line from a prior search result.",
	}, func(ctx context.Context, req *sdk.CallToolRequest, args FindRelatedArgs) (*sdk.CallToolResult, any, error) {
		stop := startProgressHeartbeat(ctx, req, "ken find_related")
		defer stop()
		return handleFindRelated(ctx, &cfg, args)
	})

	// v0.8.0 Part 2 (ADR-020): reindex_db tool. Registered ONLY when
	// a DBIntegration is wired — keeps tools/list honest (an agent
	// shouldn't see a tool that returns "no DB" 100% of the time).
	// Part 3 addendum: same condition, different field name
	// (Reindex ReindexFunc → DB DBIntegration).
	if cfg.DB != nil {
		sdk.AddTool(srv, &sdk.Tool{
			Name: "reindex_db",
			Description: "Trigger a Tier 2 database schema reindex on demand. " +
				"Use after running a migration to refresh ken's view of the database schema before asking schema-dependent questions. " +
				"Returns immediately with `already in progress` if another reindex is in flight (no queuing). " +
				"Available whenever a DB is configured.",
		}, func(ctx context.Context, _ *sdk.CallToolRequest, _ ReindexDBArgs) (*sdk.CallToolResult, any, error) {
			return handleReindexDB(ctx, &cfg)
		})
	}

	// Stage 8 Track 2: exact-answer structural tools. Always
	// registered — every repo has *some* structural index (Python
	// files at least; the extractor is extensible to other
	// languages). On repos with no supported source files the
	// tools return a clear "no structural index available" text
	// response rather than failing the call.
	//
	// Honest framing in each description: tree-sitter-grade,
	// name-resolved, NOT type-resolved. The agent reads these
	// strings; the calibration that "the same name in different
	// files may collapse into one result" is part of the wire
	// contract.
	sdk.AddTool(srv, &sdk.Tool{
		Name: "definition",
		Description: "Locate where a function, class, or method is defined. " +
			"Bare `symbol` (\"Login\") returns ALL definition sites — top-level functions/classes " +
			"with that name AND every method named Login on any class across the corpus. " +
			"Qualified `symbol` (\"User.Login\") returns ONLY methods on the named type; for Go, " +
			"\"pkg.Name\" also matches a top-level function or type in package pkg and " +
			"\"pkg.Type.method\" a method of Type in package pkg (packages matched by name). " +
			"Tree-sitter-grade: name-resolved, not type-resolved. Each result is labeled " +
			"function / class / method; method results carry their qualified `Type.method` " +
			"form in parentheses so an agent can disambiguate when the bare name lives on " +
			"multiple types. Collisions return all sites in alphabetical-by-file order; " +
			"ordering does NOT reflect confidence ranking. Each result carries the " +
			"definition's `line` span (start-end; doc comment outside), so you can read just " +
			"those lines, or pass (file, line) straight to `find_related`, without reading " +
			"the whole file first.",
	}, func(ctx context.Context, req *sdk.CallToolRequest, args DefinitionArgs) (*sdk.CallToolResult, any, error) {
		// The first structural call builds the whole-corpus symbol index,
		// which can take tens of seconds on a large polyglot repo (audit
		// db/mcp §8). Heartbeat so the client doesn't time out; no-op when
		// the client sent no progressToken.
		stop := startProgressHeartbeat(ctx, req, "ken definition")
		defer stop()
		res, a, err := handleDefinition(ctx, &cfg, args)
		return noteStale(ctx, &cfg, args.Repo, args.Output, res, a, err)
	})

	sdk.AddTool(srv, &sdk.Tool{
		Name: "references",
		Description: "Find every file referencing a name. " +
			"Returns the file(s) where `symbol` appears in a recognized syntactic context: " +
			"call sites (with their lines), import statements, and raise statements. " +
			"Tree-sitter-grade: name-resolved, not type-resolved — same-spelled identifiers " +
			"in different files collapse into a single result list with no semantic " +
			"disambiguation. Use this for `where is X used` style questions, not for " +
			"compiler-grade rename refactors.",
	}, func(ctx context.Context, req *sdk.CallToolRequest, args ReferencesArgs) (*sdk.CallToolResult, any, error) {
		stop := startProgressHeartbeat(ctx, req, "ken references")
		defer stop()
		res, a, err := handleReferences(ctx, &cfg, args)
		return noteStale(ctx, &cfg, args.Repo, args.Output, res, a, err)
	})

	sdk.AddTool(srv, &sdk.Tool{
		Name: "callers",
		Description: "Find the calls to a given function name: one entry per file, each call " +
			"with its line and the function or method it sits in (a call inside a closure " +
			"counts for the function around it). Tree-sitter-grade: name-resolved, not " +
			"type-resolved — same-spelled functions across types collapse into one list. " +
			"For Go, \"pkg.Func\" narrows to calls written pkg.Func(…) plus bare Func(…) " +
			"calls inside package pkg. Stage 8 Gate 2 precision sample: 100% on a 400-edge " +
			"sample across 8 languages. Results are grouped by Go package import path (by " +
			"module too under a multi-module go.work), other languages by directory; " +
			"path_contains / exclude_path_contains filter the callers. When the receiver " +
			"type matters in Go, go_references (where offered) gives the type-resolved answer.",
	}, func(ctx context.Context, req *sdk.CallToolRequest, args CallersArgs) (*sdk.CallToolResult, any, error) {
		stop := startProgressHeartbeat(ctx, req, "ken callers")
		defer stop()
		res, a, err := handleCallers(ctx, &cfg, args)
		return noteStale(ctx, &cfg, args.Repo, args.Output, res, a, err)
	})

	sdk.AddTool(srv, &sdk.Tool{
		Name: "tests_for",
		Description: "Find the tests that call a function or method, and the command that runs them: " +
			"`go test -run '^(TestA|TestB)$' ./pkg` per Go package, or a pytest line. Includes tests one call away " +
			"(a test that calls a function that calls the symbol) unless depth is 1. Use it after changing a " +
			"function, to run the tests that exercise it and not the whole suite. Go and Python test files only. " +
			"Name-resolved, not type-resolved: a same-named function elsewhere brings its tests too, and a test " +
			"that reaches the symbol through an interface or more than one call away is not found.",
	}, func(ctx context.Context, req *sdk.CallToolRequest, args TestsForArgs) (*sdk.CallToolResult, any, error) {
		stop := startProgressHeartbeat(ctx, req, "ken tests_for")
		defer stop()
		return handleTestsFor(ctx, &cfg, args)
	})

	sdk.AddTool(srv, &sdk.Tool{
		Name: "text_refs",
		Description: "Find the code that reads a file as text: string literals and `//go:embed` patterns " +
			"that contain the file's repo path or base name, with file, line and enclosing function. " +
			"Use it for source-scan tests and embeds, which neither a call graph nor a reference search sees. " +
			"In Go it reads the syntax tree, so comments and identifiers don't match; in other languages it " +
			"reads the string literals on indexed lines. It is a lead list, not an exhaustive answer: a path " +
			"built at run time is missed. Use grep for every literal match.",
	}, func(ctx context.Context, req *sdk.CallToolRequest, args TextRefsArgs) (*sdk.CallToolResult, any, error) {
		stop := startProgressHeartbeat(ctx, req, "ken text_refs")
		defer stop()
		return handleTextRefs(ctx, &cfg, args)
	})

	sdk.AddTool(srv, &sdk.Tool{
		Name: "outline",
		Description: "Show the structural outline of a file or directory. " +
			"For a file path: returns every top-level function, class, and method " +
			"(with parameter names and line spans) defined in that file. " +
			"For a directory path: returns the outline of every indexed file under it. " +
			"Fast structural overview for understanding what a file or package contains " +
			"without reading the source.",
	}, func(ctx context.Context, req *sdk.CallToolRequest, args OutlineArgs) (*sdk.CallToolResult, any, error) {
		stop := startProgressHeartbeat(ctx, req, "ken outline")
		defer stop()
		res, a, err := handleOutline(ctx, &cfg, args)
		return noteStale(ctx, &cfg, args.Repo, args.Output, res, a, err)
	})

	sdk.AddTool(srv, &sdk.Tool{
		Name: "symbols",
		Description: "List every top-level symbol (function or class) defined in the repo, " +
			"optionally filtered by a subdirectory `path` prefix. " +
			"Useful as a starting point: `what's in this package?` or `what does this repo export?`. " +
			"Names only — pair with `definition` or `outline` to get locations + structure.",
	}, func(ctx context.Context, req *sdk.CallToolRequest, args SymbolsArgs) (*sdk.CallToolResult, any, error) {
		stop := startProgressHeartbeat(ctx, req, "ken symbols")
		defer stop()
		res, a, err := handleSymbols(ctx, &cfg, args)
		return noteStale(ctx, &cfg, args.Repo, args.Output, res, a, err)
	})

	sdk.AddTool(srv, &sdk.Tool{
		Name: "recently_changed",
		Description: "List the last N commits that touched the repo, with the files each commit changed. " +
			"Sourced from git history via go-git PlainOpen on the working tree. " +
			"Pass `n` (default 10, max 100) for how far back to look; pass `path` to filter to " +
			"commits that touched a path prefix (e.g. 'src/api'). " +
			"Works for local paths and https:// URLs — a URL repo reads from ken's shallow " +
			"(depth-1) clone, so its history is limited to the most recent commit(s); clone " +
			"locally and pass the path for full history. " +
			"Use this to understand `what's been worked on recently` or `who is touching this area` " +
			"without shelling out to git log.",
	}, func(ctx context.Context, req *sdk.CallToolRequest, args RecentlyChangedArgs) (*sdk.CallToolResult, any, error) {
		// go-git history walk + per-commit tree diff can run long on deep
		// histories; heartbeat so a client with a progressToken doesn't
		// time out (audit db/mcp §8; pairs with §5's ctx-cancellation).
		stop := startProgressHeartbeat(ctx, req, "ken recently_changed")
		defer stop()
		return handleRecentlyChanged(ctx, &cfg, args)
	})

	sdk.AddTool(srv, &sdk.Tool{
		Name: "status",
		Description: "Report ken's current state. Without args, returns build identity " +
			"(commit, aikit / gotreesitter / go versions), model availability " +
			"(embedding + rerank dirs and size on disk), Arm B enrichment state, " +
			"the persistent token-savings summary (today / 7d / all-time), and the " +
			"server's cache state. With `repo` set, ALSO includes live index state " +
			"(file count, chunks, mode, chunker) and structural-index counts for that " +
			"repo. Use this to verify the right binary / model / index is loaded, or " +
			"to surface how many tokens ken has saved across sessions. " +
			"Pass `output: 'json'` for a machine-parsable response; default is markdown.",
	}, func(ctx context.Context, _ *sdk.CallToolRequest, args StatusArgs) (*sdk.CallToolResult, any, error) {
		return handleStatus(ctx, &cfg, args)
	})

	// The Go typed tier (ADR-059, ADR-061, ADR-062) needs the go command, and gopls only when an engine that asks
	// gopls was chosen: go_rename_plan is then offered only with gopls on PATH, so that no tool is offered that
	// could only fail.
	if typed.goTools {
		registerGoTools(srv, &cfg, typed.goRename)
	}

	// The TypeScript typed tier (ADR-064) asks the compiler installed in the repository, so its tool is offered when
	// the default repository has one.
	if typed.ts {
		registerTSTools(srv, &cfg)
		registerTSRenameTool(srv, &cfg)
	}
	// The Python typed tier (ADR-065) asks the type checker the repository installed, by the same rule.
	if typed.py {
		registerPyTools(srv, &cfg)
		if typed.pyRename {
			registerPyRenameTool(srv, &cfg)
		}
	}

	return srv
}

// handleReindexDB invokes the configured DBIntegration's TryRefresh and
// renders the result as a text response matching semble's plain-text
// MCP wire format. Four shapes:
//
//   - DB unset → "DB indexing not configured…" (defense-in-depth;
//     NewServer only registers the tool when DB is non-nil, but a
//     future code path that calls this handler directly should fail
//     safe).
//   - InProgress → "Reindex already in progress; nothing to do."
//   - Err != nil → "Reindex failed: <err>"
//   - success → "Reindexed in 123ms."
//
// dbConnErrorFragments are wrapper fragments ken itself puts on
// CONNECTION-class DB errors. Precise (ken's own text, not the driver's), so
// unlike a bare Contains(s,"connect") they don't misfire on a table named
// "connections" (audit db/mcp #4 leftover).
var dbConnErrorFragments = []string{
	"db: connect:", "db: mysql ping:", "db: mysql open:",
	"db: sqlite file", "db: sqlite ping:", "db: sqlite open:", "db: dial",
}

// safeDBErrorMessage renders a DB error for the MODEL's context. It is an
// ALLOWLIST (audit db/mcp #4 leftover — three rounds of denylist regexes kept
// missing phrasings like MySQL's "denied to user 'x'@'ip'" and the introspect
// wrappers): the driver's free text is NEVER forwarded, because introspection,
// permission, AND connection errors all can carry the service account, host,
// private IP, or on-disk path. We emit a fixed message per class and leave the
// full detail in the server logs (internal/db's stated policy that
// host/user/password never reach agent output).
func safeDBErrorMessage(err error) string {
	s := err.Error()
	for _, p := range dbConnErrorFragments {
		if strings.Contains(s, p) {
			return "could not connect to the configured database (check the ken-mcp server logs for details)"
		}
	}
	return "the database operation failed (check the ken-mcp server logs for details)"
}

func handleReindexDB(ctx context.Context, cfg *Config) (*sdk.CallToolResult, any, error) {
	if cfg.DB == nil {
		return textResult("DB indexing is not configured (KEN_DB_DSN is unset); nothing to reindex."), nil, nil
	}
	res := cfg.DB.TryRefresh(ctx)
	switch {
	case res.InProgress:
		return textResult("Reindex already in progress; nothing to do."), nil, nil
	case res.Err != nil:
		// Log the full error before sanitizing (audit R5-2): the sanitized
		// reply tells the agent to check the server logs, and the mcp/db
		// nil-receiver / not-started sentinels don't flow through doRefresh's
		// logging, so this is their only log site.
		if cfg.Logf != nil {
			cfg.Logf("reindex_db failed: %v", res.Err)
		}
		return textResult("Reindex failed: " + safeDBErrorMessage(res.Err)), nil, nil
	default:
		return textResult(fmt.Sprintf("Reindexed in %dms.", res.Elapsed.Milliseconds())), nil, nil
	}
}

// resolveRepo picks the index source: explicit args.Repo wins, else the
// server's DefaultRepo, else a user-facing validation error.
//
// An agent-supplied argRepo is subject to KEN_MCP_ALLOWED_REPO_ROOTS
// confinement (opt-in; see confine.go) so a long-lived server can scope which
// local paths an untrusted agent may point ken at. The operator-configured
// DefaultRepo is exempt — the operator already vouched for it.
func resolveRepo(cfg *Config, argRepo string) (string, error) {
	if argRepo != "" {
		if err := confineLocalRepo(argRepo); err != nil {
			return "", err
		}
		return argRepo, nil
	}
	if cfg.DefaultRepo != "" {
		return cfg.DefaultRepo, nil
	}
	return "", fmt.Errorf("no repo specified and no default index; pass an https:// or http:// git URL or local directory path as `repo`")
}

// textResult wraps a plain string as the tool's result content. semble's
// MCP returns formatted strings (not structured objects); we match.
func textResult(s string) *sdk.CallToolResult {
	return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: s}}}
}

func handleSearch(ctx context.Context, cfg *Config, args SearchArgs) (*sdk.CallToolResult, any, error) {
	if len(args.Queries) == 0 && strings.TrimSpace(args.Query) == "" {
		return errorResult(args.Output, "provide `query` (a single query) or `queries` (a batch)."), nil, nil
	}
	source, err := resolveRepo(cfg, args.Repo)
	if err != nil {
		return errorResult(args.Output, err.Error()), nil, nil
	}
	bundle, err := cfg.Cache.GetBundle(ctx, source)
	if err != nil {
		return errorResult(args.Output, fmt.Sprintf("Failed to index %q: %s", redactURLUserinfo(source), err.Error())), nil, nil
	}
	ws := bundle.workspace()
	// The usage stats stat each result's file under the directory the index
	// was built from: for a URL that is the temp clone, not the URL string.
	root := usageRoot(ws, source)
	if len(args.Queries) > 0 {
		return runSearchBulk(ws, args, cfg.UsageRecorder, root, ws.Warming())
	}
	return runSearchWithTelemetry(ws, args, cfg.TelemetryLog, cfg.TelemetryInResponse, cfg.UsageRecorder, root, ws.Warming())
}

func handleFindRelated(ctx context.Context, cfg *Config, args FindRelatedArgs) (*sdk.CallToolResult, any, error) {
	if args.FilePath == "" || args.Line <= 0 {
		return errorResult(args.Output, "file_path is required and line must be ≥ 1."), nil, nil
	}
	source, err := resolveRepo(cfg, args.Repo)
	if err != nil {
		return errorResult(args.Output, err.Error()), nil, nil
	}
	bundle, err := cfg.Cache.GetBundle(ctx, source)
	if err != nil {
		return errorResult(args.Output, fmt.Sprintf("Failed to index %q: %s", redactURLUserinfo(source), err.Error())), nil, nil
	}
	ws := bundle.workspace()
	return runFindRelatedWithUsage(ws, args, cfg.UsageRecorder, usageRoot(ws, source), ws.Warming())
}

// usageRoot is the directory result paths are relative to: the workspace's
// root, or source when the workspace has none.
func usageRoot(ws *engine.Workspace, source string) string {
	if r := ws.Root(); r != "" {
		return r
	}
	return source
}

// runSearch executes a search against a resolved Index — independent of
// how the Index was selected (Cache lookup, fixed single-corpus, etc.).
// Shared between handleSearch (Cache-backed NewServer) and the
// embedded-corpus tool handlers built by mcp.Run.
//
// args.Mode semantics (ken-side extension; semble's MCP search has no
// such arg): if non-empty, overrides the index's build-time mode for
// just this call via Index.SearchMode. If empty, the index's
// build-time mode is used. The mode reported in the response header
// is the EFFECTIVE mode actually used — so an agent that asks for
// hybrid against a BM25-only index sees "mode=bm25" in the header
// (capability downgrade is visible, not silent).
func runSearch(ix queryIndex, args SearchArgs) (*sdk.CallToolResult, any, error) {
	if len(args.Queries) > 0 {
		return runSearchBulk(ix, args, nil, "", false)
	}
	return runSearchWithTelemetry(ix, args, nil, false, nil, "", false)
}

// stripEnrichmentLabel removes a leading Arm B enrichment label line from a
// chunk's text so it never reaches the agent (audit §10). Delegates to
// structural.StripLabel, which matches EVERY arm the emitter can produce
// FIRST — not just "func:" (audit R5): a file with no top-level function
// (a top-level script, a raise-only module) gets a "# calls: …" / "# raises:
// …" label, which the old hardcoded "# func:" prefix missed and leaked.
func stripEnrichmentLabel(text string) string {
	return engine.StripLabel(text)
}

// runSearchWithTelemetry is the runSearch variant that optionally
// collects + surfaces per-query telemetry and records usage stats.
// Called by handleSearch with the Config knobs; the pure runSearch
// above keeps the zero-config path overhead-free (no time.Now
// bookkeeping in the search code path, no file stats).
//
// recorder: when non-nil, one Record call is appended on each
// successful search (len(results) > 0). sourceRoot scopes file_chars
// computation — file paths in results are joined to it before stat.
func runSearchWithTelemetry(ix queryIndex, args SearchArgs, log func(query string, t engine.Telemetry), includeInResponse bool, recorder UsageRecorder, sourceRoot string, warming bool) (*sdk.CallToolResult, any, error) {
	requestedMode, perr := parseRequestedMode(ix, args.Mode)
	if perr != nil {
		return errorResult(args.Output, perr.Error()), nil, nil
	}
	resp, tel, body := searchCore(ix, args, requestedMode, log != nil || includeInResponse, recorder, sourceRoot, warming)
	if log != nil {
		log(args.Query, tel)
	}
	if includeInResponse {
		body += "\n\n" + formatTelemetryLine(tel)
	}
	return dispatchOutput(args.Output, resp, body)
}

// queryIndex is what the search and find_related handlers need from an
// index. *engine.Workspace is the implementation: a repo opened by the
// server's Builder, or a view over a third-party bundle's index
// (RepoBundle.workspace).
type queryIndex interface {
	CurrentMode() engine.Mode
	// ScopeSize is how many files and live chunks a Scope holds.
	ScopeSize(s engine.Scope) (files, chunks int)
	SearchResults(ctx context.Context, query string, k int, mode engine.Mode, opts engine.SearchOptions) ([]engine.Result, engine.Mode, error)
	FindRelatedResults(ctx context.Context, filePath string, line, k int) ([]engine.Result, error)
}

// parseRequestedMode resolves the per-call mode override: empty ⇒ the index's
// configured mode; otherwise the parsed override (error on an invalid string).
func parseRequestedMode(ix queryIndex, modeStr string) (engine.Mode, error) {
	if modeStr == "" {
		return ix.CurrentMode(), nil
	}
	return engine.ParseMode(modeStr)
}

// MaxBulkQueries bounds a single bulk `search` call so an agent passing a huge
// `queries` list can't fan out unbounded work. Excess queries are dropped and
// the response flags the truncation.
const MaxBulkQueries = 20

// runSearchBulk runs each of args.Queries through searchCore against the same
// index/mode/filters and returns ONE combined response (a BulkSearchResponse in
// JSON; per-query sections in markdown), saving an agent N round-trips.
func runSearchBulk(ix queryIndex, args SearchArgs, recorder UsageRecorder, sourceRoot string, warming bool) (*sdk.CallToolResult, any, error) {
	requestedMode, perr := parseRequestedMode(ix, args.Mode)
	if perr != nil {
		return errorResult(args.Output, perr.Error()), nil, nil
	}
	queries := args.Queries
	dropped := 0
	if len(queries) > MaxBulkQueries {
		dropped = len(queries) - MaxBulkQueries
		queries = queries[:MaxBulkQueries]
	}
	bulk := BulkSearchResponse{Queries: make([]SearchResponse, 0, len(queries))}
	parts := make([]string, 0, len(queries)+1)
	for _, q := range queries {
		qa := args
		qa.Queries = nil
		qa.Query = q
		resp, _, body := searchCore(ix, qa, requestedMode, false, recorder, sourceRoot, warming)
		bulk.Queries = append(bulk.Queries, resp)
		parts = append(parts, body)
	}
	if dropped > 0 {
		bulk.Truncated = true
		bulk.Dropped = dropped
		parts = append(parts, fmt.Sprintf("_(bulk search capped at %d queries; %d dropped)_", MaxBulkQueries, dropped))
	}
	return dispatchOutput(args.Output, bulk, strings.Join(parts, "\n\n---\n\n"))
}

// searchCore runs one query and returns its structured response, telemetry, and
// rendered markdown body — everything up to (not including) dispatchOutput. The
// single-query (runSearchWithTelemetry) and bulk (runSearchBulk) paths share it.
// requestedMode is pre-parsed; collectTel toggles the telemetry-instrumented
// retrieval (single path when a caller wants telemetry; bulk always false).
func searchCore(ix queryIndex, args SearchArgs, requestedMode engine.Mode, collectTel bool, recorder UsageRecorder, sourceRoot string, warming bool) (SearchResponse, engine.Telemetry, string) {
	topK := args.TopK
	if topK <= 0 {
		topK = DefaultTopK
	}
	if topK > MaxTopK {
		topK = MaxTopK // C1: bound before the *10 over-fetch + the make([]Result,0,k) alloc
	}
	// Languages / PathContains / ExcludePathContains restrict the search
	// itself: the scope goes into both retrieval arms, so the top-k is exact
	// over the files in scope, however few they are (F1).
	scope := engine.Scope{
		Languages:           args.Languages,
		PathContains:        args.PathContains,
		ExcludePathContains: args.ExcludePathContains,
	}
	hasFilters := !scope.IsZero()
	var scopeFiles, scopeChunks int
	if hasFilters {
		scopeFiles, scopeChunks = ix.ScopeSize(scope)
	}
	var (
		results       []engine.Result
		effectiveMode engine.Mode
		tel           engine.Telemetry
	)
	opts := engine.SearchOptions{Scope: scope}
	if collectTel {
		opts.Telemetry = &tel
	}
	// An empty scope is answered before searching, naming the filter.
	if hasFilters && scopeChunks == 0 {
		resp := SearchResponse{
			Query:   args.Query,
			Mode:    engine.ModeNames()[int(requestedMode)],
			Results: []SearchResultRow{},
			Filter:  searchFilterMeta(args, scopeFiles, scopeChunks, 0),
		}
		if warming {
			resp.Semantic = "warming"
		}
		return resp, tel, fmt.Sprintf("No files match the filters (%s). Try loosening languages / path_contains / exclude_path_contains.", describeFilters(args))
	}
	// The error is a cancelled context only; the handlers pass none.
	results, effectiveMode, _ = ix.SearchResults(context.Background(), args.Query, topK, requestedMode, opts)
	if len(results) > topK {
		results = results[:topK]
	}
	// Strip the synthetic Arm B enrichment label before it reaches the agent
	// (audit §10): it's index-only signal (a `# func: … | calls: …` line the
	// source file doesn't contain), so surfacing it wastes tokens, breaks the
	// "Chunk.Text reproduces source" invariant, and misleads a Read-at-line.
	// results[i].Chunk is a value copy, so this doesn't touch the index.
	for i := range results {
		results[i].Chunk.Text = stripEnrichmentLabel(results[i].Chunk.Text)
	}
	resp := SearchResponse{
		Query: args.Query,
		Mode:  engine.ModeNames()[int(effectiveMode)],
	}
	if warming {
		resp.Semantic = "warming"
	}
	if hasFilters {
		resp.Filter = searchFilterMeta(args, scopeFiles, scopeChunks, len(results))
	}
	if len(results) == 0 {
		resp.Results = []SearchResultRow{}
		if hasFilters {
			return resp, tel, fmt.Sprintf(
				"No chunk in the %d file%s in scope (%s) matches the query. "+
					"Try different terms, or loosen languages / path_contains / exclude_path_contains.",
				scopeFiles, pluralS(scopeFiles), describeFilters(args))
		}
		return resp, tel, "No results found."
	}
	// Token budget (max_tokens): fill the ranked list top-down and drop the
	// tail once the estimated size would exceed the budget. Applied AFTER
	// filters + top_k + label strip, so it counts what the agent actually
	// receives and drives both the JSON rows and the markdown body below.
	var budgetNote string
	results, resp.Budget, budgetNote = budgetResult(results, args.MaxTokens)
	recordSearchUsage(recorder, "search", results, sourceRoot)
	for i, r := range results {
		row := SearchResultRow{
			Rank:      i + 1,
			File:      r.Chunk.File,
			StartLine: r.Chunk.StartLine,
			EndLine:   r.Chunk.EndLine,
			Score:     r.Score,
			Text:      r.Chunk.Text,
		}
		if args.Explain {
			m := matchInfo(args.Query, r.Chunk.Text)
			row.Match = &m
		}
		resp.Results = append(resp.Results, row)
	}
	header := fmt.Sprintf("Search results for: %q (mode=%s)",
		args.Query, engine.ModeNames()[int(effectiveMode)])
	if warming {
		header += " — semantic index still warming (BM25 results now; hybrid arriving shortly)"
	}
	if hasFilters {
		header += fmt.Sprintf(" — searched %d chunk%s in %d file%s in scope",
			scopeChunks, pluralS(scopeChunks), scopeFiles, pluralS(scopeFiles))
	}
	var body string
	if args.Explain {
		body = formatResults(header, results, explainAnnotator(args.Query))
	} else {
		body = FormatResults(header, results)
	}
	if budgetNote != "" {
		body += "\n\n" + budgetNote
	}
	return resp, tel, body
}

// searchFilterMeta is the response's filter block: the filter as given, how
// much of the index it left in scope, and how many results came back.
func searchFilterMeta(args SearchArgs, files, chunks, results int) *SearchFilterMeta {
	return &SearchFilterMeta{
		Languages:           args.Languages,
		PathContains:        args.PathContains,
		ExcludePathContains: args.ExcludePathContains,
		FilesInScope:        files,
		ChunksInScope:       chunks,
		ResultsAfterFilter:  results,
	}
}

// describeFilters renders the filters that are set, for messages.
func describeFilters(args SearchArgs) string {
	var parts []string
	if len(args.Languages) > 0 {
		parts = append(parts, "languages="+strings.Join(args.Languages, ","))
	}
	if args.PathContains != "" {
		parts = append(parts, fmt.Sprintf("path_contains=%q", args.PathContains))
	}
	if args.ExcludePathContains != "" {
		parts = append(parts, fmt.Sprintf("exclude_path_contains=%q", args.ExcludePathContains))
	}
	return strings.Join(parts, ", ")
}

// recordSearchUsage computes snippet_chars + file_chars (the unique-
// file-set's on-disk size) from results and appends one Record. No-op
// if recorder is nil. Stat failures are silent — the count missing a
// file is a smaller wrong than failing the whole tool call over a
// race with the file watcher.
func recordSearchUsage(rec UsageRecorder, callType string, results []engine.Result, sourceRoot string) {
	if rec == nil || len(results) == 0 {
		return
	}
	snippetChars := 0
	uniqueFiles := make(map[string]struct{}, len(results))
	for _, r := range results {
		snippetChars += len(r.Chunk.Text)
		if r.Chunk.File != "" {
			uniqueFiles[r.Chunk.File] = struct{}{}
		}
	}
	fileChars := 0
	for f := range uniqueFiles {
		path := f
		if sourceRoot != "" && !filepath.IsAbs(path) {
			path = filepath.Join(sourceRoot, path)
		}
		if info, err := os.Stat(path); err == nil {
			fileChars += int(info.Size())
		}
	}
	rec.Record(callType, len(results), snippetChars, fileChars)
}

// formatTelemetryLine renders a Telemetry as the single "[telemetry]"
// line appended to MCP search responses when TelemetryInResponse is on.
// Matches the format ken search --verbose emits so an operator can grep
// across both surfaces with the same pattern.
func formatTelemetryLine(t engine.Telemetry) string {
	return fmt.Sprintf("[telemetry] total=%s stage1=%s rerank=%s blend=%s n=%d cache=%d/%d q_enc=%s cand_enc=%s",
		t.TotalWall, t.Stage1Wall, t.RerankWall, t.BlendWall,
		t.RerankerN, t.RerankerCacheHits, t.RerankerCacheMisses,
		t.RerankerQueryEncode, t.RerankerCandidateEncode)
}

// runFindRelated executes a find_related against a resolved Index. The
// caller has already validated args.FilePath and args.Line.
func runFindRelated(ix queryIndex, args FindRelatedArgs) (*sdk.CallToolResult, any, error) {
	return runFindRelatedWithUsage(ix, args, nil, "", false)
}

// runFindRelatedWithUsage is runFindRelated + optional usage recording.
// recorder=nil disables tracking; otherwise one Record call is appended
// per successful response. sourceRoot scopes file_chars computation.
func runFindRelatedWithUsage(ix queryIndex, args FindRelatedArgs, recorder UsageRecorder, sourceRoot string, warming bool) (*sdk.CallToolResult, any, error) {
	topK := args.TopK
	if topK <= 0 {
		topK = DefaultTopK
	}
	if topK > MaxTopK {
		topK = MaxTopK // C1: bound the make([]Result,0,k) allocation
	}
	resp := FindRelatedResponse{
		Anchor: FindRelatedAnchor{File: args.FilePath, Line: args.Line},
	}
	if warming {
		// find_related needs the semantic arm; during staging it isn't ready
		// yet. Flag it so the agent knows to retry shortly.
		resp.Semantic = "warming"
	}
	results, err := ix.FindRelatedResults(context.Background(), args.FilePath, args.Line, topK)
	if err != nil {
		// e.g. BM25-only index: semantic similarity is unavailable. Surface
		// as text so the agent can adapt rather than fail.
		resp.Results = []SearchResultRow{}
		return dispatchOutput(args.Output, resp, err.Error())
	}
	for i := range results {
		results[i].Chunk.Text = stripEnrichmentLabel(results[i].Chunk.Text) // audit §10 (see runSearch)
	}
	if results == nil {
		resp.Results = []SearchResultRow{}
		return dispatchOutput(args.Output, resp, fmt.Sprintf(
			"No chunk found at %s:%d. Make sure the file is indexed and the line number is within a known chunk.",
			args.FilePath, args.Line))
	}
	if len(results) == 0 {
		resp.Results = []SearchResultRow{}
		return dispatchOutput(args.Output, resp, fmt.Sprintf(
			"No related chunks found for %s:%d.", args.FilePath, args.Line))
	}
	// Token budget (max_tokens): see runSearchWithTelemetry.
	var budgetNote string
	results, resp.Budget, budgetNote = budgetResult(results, args.MaxTokens)
	recordSearchUsage(recorder, "find_related", results, sourceRoot)
	for i, r := range results {
		resp.Results = append(resp.Results, SearchResultRow{
			Rank:      i + 1,
			File:      r.Chunk.File,
			StartLine: r.Chunk.StartLine,
			EndLine:   r.Chunk.EndLine,
			Score:     r.Score,
			Text:      r.Chunk.Text,
		})
	}
	header := fmt.Sprintf("Chunks related to %s:%d", args.FilePath, args.Line)
	body := FormatResults(header, results)
	if budgetNote != "" {
		body += "\n\n" + budgetNote
	}
	return dispatchOutput(args.Output, resp, body)
}
