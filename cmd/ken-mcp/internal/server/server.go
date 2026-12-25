// Package server is ken-mcp's assembly: it turns the environment into a
// Config (LoadConfig) and a Config into a running MCP server (Run). It is
// private to cmd/ken-mcp, whose main() only calls into it.
//
// ── stdout/stderr contract ──────────────────────────────────────────
// stdin and stdout ARE the JSON-RPC channel. ANYTHING written to stdout
// outside of the SDK's protocol writer corrupts the JSON stream and
// agents disconnect with a cryptic JSON-decode error. Therefore all
// logging goes to stderr, and nothing here calls fmt.Println / fmt.Printf.
// The one exception is RunSubcommand, which runs before the server
// starts. See the contract at the top of cmd/ken-mcp/main.go.
package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/townsendmerino/aikit/v2/encoder"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/townsendmerino/aikit/v2/chunk"
	"github.com/townsendmerino/ken/engine"
	"github.com/townsendmerino/ken/internal/embedcache"
	"github.com/townsendmerino/ken/internal/envcfg"
	"github.com/townsendmerino/ken/internal/modelfetch"
	"github.com/townsendmerino/ken/internal/status"
	"github.com/townsendmerino/ken/internal/usage"
	kenmcp "github.com/townsendmerino/ken/mcp"
	mcpdb "github.com/townsendmerino/ken/mcp/db"
)

// defaultShutdownGrace bounds how long, after a shutdown signal, main waits
// for in-flight tool calls to drain before forcing exit. Overridable via
// KEN_MCP_SHUTDOWN_GRACE (any time.Duration). Keeps a slow/ctx-ignoring
// in-flight request from hanging shutdown indefinitely.
const defaultShutdownGrace = 5 * time.Second

// defaultGoCacheMB is how much of the Go typed tier's merged answers ken-mcp remembers unless KEN_MCP_GO_CACHE_MB says
// otherwise (ADR-060). Three answers on goinfer, one of them 2,525 lines, took 0.6 MB.
const defaultGoCacheMB = 32

// modelAvailable reports whether dir looks like a usable Model2Vec snapshot.
func modelAvailable(dir string) bool {
	if dir == "" {
		return false
	}
	_, err := os.Stat(filepath.Join(dir, "model.safetensors"))
	return err == nil
}

// buildState is the cache Builder's live mode/model. It is mutable so the
// background auto-fetch can flip bm25 → the requested hybrid/semantic mode
// once the embedding model lands. Read once per build under RLock.
type buildState struct {
	mu       sync.RWMutex
	mode     engine.Mode
	modeStr  string
	modelDir string
}

func (b *buildState) snapshot() (engine.Mode, string, string) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.mode, b.modeStr, b.modelDir
}

func (b *buildState) set(mode engine.Mode, modeStr, modelDir string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.mode, b.modeStr, b.modelDir = mode, modeStr, modelDir
}

// dbExtras holds the latest Tier-2 DB chunk set so a rebuilt default repo
// re-inherits it (audit db/mcp §1). The old wiring captured the default
// repo's *WatchedIndex once and wrote every refresh into that pointer; when
// the bounded LRU evicted + closed that entry, the Refresher kept writing
// into a dead index while the next Get rebuilt the default repo FS-only —
// schema chunks silently gone until restart. Instead the Refresher stores
// the chunks here, and the cache Builder re-applies them whenever it
// (re)builds the pinned default repo, so eviction self-heals on the next
// build. Written by the Refresher goroutine, read by Builder goroutines.
type dbExtras struct {
	mu     sync.Mutex
	chunks []chunk.Chunk
}

func (d *dbExtras) store(cs []chunk.Chunk) {
	d.mu.Lock()
	d.chunks = cs
	d.mu.Unlock()
}

func (d *dbExtras) load() []chunk.Chunk {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.chunks
}

// autoFetchFunc fetches the model into dest and returns the count of files
// newly downloaded. Injected so autoFetchModel is unit-testable without a
// network; autoFetchRealFetch is the production implementation.
type autoFetchFunc func(ctx context.Context, dest string) (int, error)

// autoFetchRealFetch downloads the default Model2Vec snapshot into dest.
// Progress MUST go to stderr — stdout is the JSON-RPC channel.
func autoFetchRealFetch(ctx context.Context, dest string) (int, error) {
	return modelfetch.Fetch(ctx, modelfetch.Options{
		Model:    modelfetch.DefaultModel,
		Dest:     dest,
		Progress: os.Stderr,
	})
}

// autoFetchModel runs in a goroutine. It fetches the model, then on success
// flips buildState to the wanted (hybrid/semantic) mode. With no DB
// attached it purges the cache and re-warms the default repo in the
// background, so subsequent queries serve a hybrid index. With a DB
// attached it logs a restart prompt instead — the DB Refresher holds the
// default repo's index instance, so a live purge would orphan its chunks.
// On fetch failure it stays bm25.
func autoFetchModel(ctx context.Context, bs *buildState, wantMode engine.Mode, wantStr, dest string, hasDB bool, cache *kenmcp.Cache, defaultRepo string, fetch autoFetchFunc, logger *kenmcp.Logger) {
	if _, err := fetch(ctx, dest); err != nil {
		logger.Logf(kenmcp.LogWarn,
			"auto-fetch: model download failed (%v) — staying in bm25 mode; "+
				"run `ken download-model` or set KEN_MCP_MODEL_DIR (KEN_MCP_AUTO_FETCH=0 disables this)", err)
		return
	}
	bs.set(wantMode, wantStr, dest)
	if hasDB {
		logger.Logf(kenmcp.LogWarn,
			"auto-fetch: model ready at %s — restart ken-mcp to enable %s "+
				"(a database is attached to the default repo's index, so a live upgrade is skipped)",
			dest, wantStr)
		return
	}
	cache.Purge()
	logger.Logf(kenmcp.LogInfo,
		"auto-fetch: model ready at %s — %s enabled; indices rebuild with embeddings on next query", dest, wantStr)
	if defaultRepo != "" {
		if _, err := cache.Get(ctx, defaultRepo); err != nil {
			logger.Logf(kenmcp.LogWarn, "auto-fetch: background re-warm of %s failed (%v); next query rebuilds", defaultRepo, err)
		}
	}
}

// prebuiltIndexPath is the ADR-024 convention for a pre-built index
// baked next to a corpus: <dir>/.ken/index.bin. The walker prunes .ken/
// so the file is never re-indexed into the corpus.
func prebuiltIndexPath(dir string) string {
	return filepath.Join(dir, ".ken", "index.bin")
}

// localPathHasPrebuilt reports whether dir is a local path carrying a
// pre-built index at the conventional location. http(s) sources never
// use one: a clone's .ken/index.bin comes from the repository, not the
// operator (repoBuilder.Build opens clones with openLiveWorkspace).
func localPathHasPrebuilt(dir string) bool {
	if strings.HasPrefix(dir, "http://") || strings.HasPrefix(dir, "https://") {
		return false
	}
	_, err := os.Stat(prebuiltIndexPath(dir))
	return err == nil
}

// openWorkspace opens a local-path dir as an engine.Workspace for the repo
// cache. When the operator has placed a pre-built index at <dir>/.ken/index.bin
// (ADR-024, `ken build-index`) it is served frozen, with no watcher and no
// snapshot; otherwise engine loads a snapshot or builds live and watches
// (ADR-039, ADR-046).
//
// A pre-built index built for another mode or chunker is a configuration
// error and fails the open. Any other problem with it (corrupt, another
// format version, its model missing) is logged and the repo is indexed
// live instead.
func openWorkspace(ctx context.Context, dir string, opts engine.Options, logger *kenmcp.Logger) (*engine.Workspace, error) {
	if data, err := os.ReadFile(prebuiltIndexPath(dir)); err == nil {
		popts := opts
		popts.Prebuilt = data
		ws, pErr := engine.Open(ctx, dir, popts)
		var pe *engine.PrebuiltError
		switch {
		case pErr == nil:
			logger.Logf(kenmcp.LogInfo, "loaded pre-built index %s (%d chunks, no watch)", prebuiltIndexPath(dir), ws.ChunkCount())
			return ws, nil
		case !errors.As(pErr, &pe):
			return nil, pErr
		case pe.ModelLoad:
			logger.Logf(kenmcp.LogWarn, "pre-built index %s needs a model but loading %q failed (%v); live-indexing instead",
				prebuiltIndexPath(dir), opts.ModelDir, pe.Err)
		case errors.Is(pe.Err, engine.ErrPrebuiltModeMismatch) || errors.Is(pe.Err, engine.ErrPrebuiltChunkerMismatch):
			// Config error — fail loud rather than serve wrong results.
			return nil, fmt.Errorf("pre-built index %s: %w (server is mode=%s chunker=%s; rebuild with matching `ken build-index` flags or fix KEN_MCP_MODE/KEN_MCP_CHUNKER)",
				prebuiltIndexPath(dir), pe.Err, opts.Mode, opts.Chunker)
		default:
			// Corrupt / format-version / model-required — fall back.
			logger.Logf(kenmcp.LogWarn, "pre-built index %s unusable (%v); live-indexing instead", prebuiltIndexPath(dir), pe.Err)
		}
	}
	return openLiveWorkspace(ctx, dir, opts, logger)
}

// openLiveWorkspace opens dir without consulting a pre-built index: a
// snapshot or a live build, watched. It is the only path for a repository
// cloned from a URL, whose .ken/index.bin (if it carries one) came from the
// repository, not from this server's operator.
func openLiveWorkspace(ctx context.Context, dir string, opts engine.Options, logger *kenmcp.Logger) (*engine.Workspace, error) {
	ws, err := engine.Open(ctx, dir, opts)
	if err != nil {
		return nil, err
	}
	logger.Logf(kenmcp.LogInfo, "indexed %s (%d chunks, watching)", dir, ws.ChunkCount())
	return ws, nil
}

// RunSubcommand dispatches one-shot CLI subcommands that exit before
// the MCP server starts. v0.8.0 introduces `print-listen-script`, the
// first subcommand the binary exposes. Returns true if a recognized
// subcommand ran (caller exits); false if main should proceed to the
// MCP server path.
//
// Subcommands write to stdout (it's safe — we're NOT in JSON-RPC mode
// at this point; the MCP server hasn't started). Help text goes to
// stdout too. Errors would go to stderr but no current subcommand
// produces them.
func RunSubcommand(args []string) bool {
	if len(args) < 2 {
		return false
	}
	switch args[1] {
	case "print-listen-script":
		// Postgres LISTEN/NOTIFY setup script. Operator runs:
		//   ken-mcp print-listen-script | psql $KEN_DB_DSN
		// once to install the event trigger that drives KEN_DB_LISTEN=1.
		// See ADR-020. Idempotent — re-running the output is safe.
		_, _ = io.WriteString(os.Stdout, mcpdb.ListenNotifyScript)
		return true
	case "version", "--version", "-version", "-v":
		_, _ = fmt.Fprintln(os.Stdout, status.VersionLine("ken-mcp"))
		return true
	case "help", "--help", "-help", "-h":
		_, _ = io.WriteString(os.Stdout, helpText)
		return true
	}
	return false
}

// helpText is what `ken-mcp --help` prints.
const helpText = `ken-mcp — ken's MCP server

usage:
  ken-mcp                       serve MCP over stdio (the default; an MCP client starts it this way)
  ken-mcp print-listen-script   print the SQL that sets up Postgres LISTEN/NOTIFY for KEN_DB_LISTEN=1
  ken-mcp version               print version, commit, Go toolchain and aikit version (also --version, -v)
  ken-mcp help                  print this help (also --help, -h)

The server is configured through environment variables. KEN_MCP_TRANSPORT=http
serves Streamable HTTP instead of stdio. See docs/USERS.md:
https://github.com/townsendmerino/ken/blob/main/docs/USERS.md
`

// NewLogger returns ken-mcp's stderr logger at the level KEN_MCP_LOG_LEVEL
// names.
func NewLogger() *kenmcp.Logger {
	// Bootstrap the logger at the default warn level so we can warn about
	// a bad KEN_MCP_LOG_LEVEL itself (chicken-and-egg: we need the logger
	// to log that the level was invalid). Then bump it once validated.
	logger := kenmcp.NewLogger(os.Stderr, kenmcp.LogWarn)
	logLevelStr := envcfg.EnvEnum("KEN_MCP_LOG_LEVEL", kenmcp.LogLevelNames(), "warn", logger)
	logger.Level = kenmcp.ParseLogLevel(logLevelStr)
	return logger
}

// Config is what ken-mcp resolved from its environment before it starts
// serving. LoadConfig fills it; Run assembles the server from it.
//
// Run and what it calls read no configuration from the environment
// themselves.
type Config struct {
	Transport string            // KEN_MCP_TRANSPORT: stdio or http
	HTTP      kenmcp.HTTPConfig // the http transport's address, token and rate limit

	CacheSize        int    // KEN_MCP_CACHE_SIZE (0 is read as 1)
	ModelDir         string // KEN_MCP_MODEL_DIR, else ~/.ken/model: where the embedding model is loaded (or fetched) from
	RerankModelDir   string // KEN_MCP_RERANK_MODEL_DIR when rerank is on; "" otherwise
	Chunker          string // KEN_MCP_CHUNKER
	DefaultRepo      string // KEN_MCP_DEFAULT_REPO
	NoAutoMigrations bool   // KEN_SQL_NO_AUTO_MIGRATIONS

	SnapshotEnabled   bool // KEN_MCP_SNAPSHOT
	LazyEnrich        bool // KEN_MCP_LAZY_ENRICH (off when Staged is on)
	Staged            bool // KEN_MCP_STAGED
	EmbedCacheEnabled bool // KEN_MCP_EMBED_CACHE
	EmbedCacheMax     int  // KEN_MCP_EMBED_CACHE_MAX
	MmapModel         bool // KEN_MCP_MMAP_MODEL
	// HookSocket lets `ken hook check-edit` ask this server over a socket in ~/.ken/run that only the user can
	// reach (KEN_MCP_HOOK_SOCKET; on by default, stdio transport only).
	HookSocket bool

	// GoTyped is what the Go typed tier (go_references, go_implementations, go_rename_plan, go_uses) keeps between
	// calls: KEN_MCP_GO_RESIDENT gopls processes, each stopped after KEN_MCP_GO_IDLE, and KEN_MCP_GO_CACHE_MB of
	// remembered answers. By default the programs are kept, sized to the configurations, and 32 MB of answers
	// (ADR-060, ADR-061).
	GoTyped engine.GoTypedOptions

	// Index holds the index settings every repo is built with, and only
	// those: the walk limits (KEN_MAX_FILE_BYTES, KEN_MAX_AVG_LINE_BYTES,
	// KEN_MAX_FILES, KEN_SKIP_GENERATED), KEN_ENRICH, KEN_ANN and
	// KEN_STRUCTURAL_MAX_FILE_BYTES. Its other fields are unset.
	Index engine.Options

	// DB is the live-database integration the KEN_DB_* variables configure.
	// DB.DSN is empty when it is off.
	DB DBConfig

	// RerankTelemetryInResponse is KEN_MCP_RERANK_TELEMETRY: append the
	// per-query rerank telemetry line to the search tool's result text.
	RerankTelemetryInResponse bool

	// UsageStatsDisabled is KEN_NO_USAGE_STATS. UsageStatsPath is
	// KEN_USAGE_STATS_PATH, trimmed; empty means the default path.
	UsageStatsDisabled bool
	UsageStatsPath     string

	// ShutdownGrace is KEN_MCP_SHUTDOWN_GRACE: how long a shutdown signal
	// waits for in-flight tool calls before the process exits.
	ShutdownGrace time.Duration

	// Startup is the serving mode and model KEN_MCP_MODE, KEN_MCP_MODEL_DIR
	// and KEN_MCP_AUTO_FETCH resolve to, given whether the model is on disk.
	Startup startupMode

	// The neural reranker KEN_MCP_RERANK* configure. lazyReranker is nil
	// when reranking is off or its model is unavailable; it loads the model
	// on the first query that reranks.
	lazyReranker    *engine.LazyReranker
	rerankerLoader  *rerankerLoader
	rerankerOptions []engine.RerankerOption
	rerankEnabled   bool
}

// LoadConfig reads ken-mcp's environment, in the order main always has,
// logging each invalid value as it meets it. On the http transport it exits
// non-zero for an insecure configuration (no auth token, an unreadable
// token file, DB row sampling), before any index is built.
func LoadConfig(logger *kenmcp.Logger) Config {
	// Transport selection (ADR-041, #15). Resolve + validate BEFORE the
	// (slow) index build so an insecure/misconfigured remote-HTTP setup fails
	// loud immediately instead of after a full cold build. stdio (the default)
	// is unaffected; the http path exits non-zero here on no auth token, an
	// unreadable token file, or DB row-sampling enabled.
	transport, httpCfg := resolveTransport(logger)

	size := envcfg.EnvInt("KEN_MCP_CACHE_SIZE", kenmcp.DefaultCacheSize, logger)
	if size < 0 {
		logger.Logf(kenmcp.LogWarn, "KEN_MCP_CACHE_SIZE=%d: must be non-negative — using default %d",
			size, kenmcp.DefaultCacheSize)
		size = kenmcp.DefaultCacheSize
	}
	if size == 0 {
		// The cache cannot drop a repo's index while a tool call still uses
		// it, so 0 means the smallest cache: one repo's index is kept, and a
		// request for any other repo replaces it (kenmcp.NewCache would read
		// 0 as its default size).
		logger.Logf(kenmcp.LogInfo, "KEN_MCP_CACHE_SIZE=0: keeping at most one repo's index; a request for another repo rebuilds")
		size = 1
	}

	chunker := envcfg.EnvEnum("KEN_MCP_CHUNKER", chunk.Names(), "regex", logger)
	modeStr := envcfg.EnvEnum("KEN_MCP_MODE", engine.ModeNames(), "hybrid", logger)
	modelDir := envcfg.EnvPath("KEN_MCP_MODEL_DIR", logger)
	// Onboarding: when KEN_MCP_MODEL_DIR is unset, fall back to the
	// canonical end-user location ~/.ken/model (where `ken download-model`
	// writes), matching the CLI's resolution order. A user who ran
	// `ken download-model` then lands on hybrid without also setting the
	// env; a user with neither gets the auto-fetch below.
	if modelDir == "" {
		if d, derr := modelfetch.DefaultDest(); derr == nil {
			modelDir = d
		}
	}
	defaultRepo := envcfg.EnvPathOrURL("KEN_MCP_DEFAULT_REPO", logger)
	// v0.7.1: KEN_SQL_NO_AUTO_MIGRATIONS=1 disables Tier-1 migration
	// folding (sql.FoldMigrations). Default is "folding enabled".
	noAutoMigrations := envcfg.EnvBool("KEN_SQL_NO_AUTO_MIGRATIONS", false, logger)

	// Cold-start M1 (ADR-039): persist the built index to <repo>/.ken/ and
	// load-with-drift-scan on boot instead of rebuilding. Default on; only
	// applies to local-path repos (http sources are throwaway temp clones).
	snapshotEnabled := envcfg.EnvBool("KEN_MCP_SNAPSHOT", true, logger)

	// Cold-start M2 (opt-in, default off): defer Arm B enrichment off the
	// cold-build path — serve a raw BM25/dense index for a fast first query,
	// then enrich + republish in the background. Only bites on a true cold
	// build; a snapshot load (M1) is already enriched.
	lazyEnrich := envcfg.EnvBool("KEN_MCP_LAZY_ENRICH", false, logger)
	if lazyEnrich {
		logger.Logf(kenmcp.LogInfo, "lazy enrichment on (KEN_MCP_LAZY_ENRICH): cold builds serve pre-enrichment, enrich in background")
	}

	// Cold-start M3 (opt-in, default off): persistent content-hash embedding
	// cache at <repo>/.ken/embed.db, so a full rebuild re-embeds only never-seen
	// chunk text. Second line of defense behind M1 (a snapshot load skips
	// embedding); helps recurring full rebuilds. First build is slightly slower
	// (warming the cache), hence opt-in.
	embedCacheEnabled := envcfg.EnvBool("KEN_MCP_EMBED_CACHE", false, logger)
	embedCacheMax := envcfg.EnvInt("KEN_MCP_EMBED_CACHE_MAX", embedcache.DefaultMaxEntries, logger)

	// Cold-start M4 (opt-in, default off): staged readiness — serve BM25
	// (lexical-only) instantly on a cold hybrid build, embed in the background,
	// then upgrade to hybrid. Tool responses carry "semantic":"warming" until
	// the upgrade lands. Takes precedence over lazy enrichment (both defer
	// background work; keep them exclusive to avoid two background passes).
	staged := envcfg.EnvBool("KEN_MCP_STAGED", false, logger)
	if staged && lazyEnrich {
		logger.Logf(kenmcp.LogWarn, "KEN_MCP_STAGED and KEN_MCP_LAZY_ENRICH both set — using staged (it also serves before enrichment via inline enrich)")
		lazyEnrich = false
	}
	if staged {
		logger.Logf(kenmcp.LogInfo, "staged readiness on (KEN_MCP_STAGED): cold builds serve BM25 first, embed to hybrid in background")
	}

	// Steady-state memory (default on): mmap the embedding model instead of
	// heap-reading it (search.LoadModelDir / aikit's embed.LoadMmap). A
	// long-lived server pays for the model's resident footprint
	// indefinitely, and a read-only mmap lets the kernel share the same
	// physical pages across every repo's WatchedIndex that loads it — N
	// cached repos stop paying N heap copies. Costs a bit of first-touch
	// latency as pages fault in; set to 0/off if modelDir sits on a
	// filesystem where mmap misbehaves (e.g. some network mounts).
	mmapModel := envcfg.EnvBool("KEN_MCP_MMAP_MODEL", true, logger)

	// Go typed tier (ADR-060, ADR-061). The type-checked programs are kept by default (about 0.2 GB per build
	// configuration on a repo the size of goinfer, dropped after KEN_MCP_GO_IDLE); the answer cache is small (32 MB at most, KEN_MCP_GO_CACHE_MB; 0 turns it off) and on by default, since a
	// remembered answer is returned only while the files on disk are unchanged.
	// KEN_MCP_GO_RESIDENT: unset keeps the type-checked programs loaded, as many as the repositories have
	// configurations (GoTypedOptions.MaxResident 0); 0 keeps none; n keeps n.
	const unset = -1 << 30
	goResident := envcfg.EnvInt("KEN_MCP_GO_RESIDENT", unset, logger)
	switch {
	case goResident == unset:
		goResident = 0
	case goResident == 0:
		goResident = -1
	case goResident < 0:
		logger.Logf(kenmcp.LogWarn, "KEN_MCP_GO_RESIDENT=%d: must not be negative — using the default (programs kept, sized to the configurations)", goResident)
		goResident = 0
	}
	goTyped := engine.GoTypedOptions{
		MaxResident: goResident,
		IdleTimeout: envcfg.EnvDuration("KEN_MCP_GO_IDLE", 5*time.Minute, logger),
		CacheBytes:  int64(envcfg.EnvInt("KEN_MCP_GO_CACHE_MB", defaultGoCacheMB, logger)) << 20,
		Engine:      envcfg.EnvEnum("KEN_MCP_GO_ENGINE", engine.GoEngines(), engine.GoEngines()[0], logger),
		Parallel:    envcfg.EnvInt("KEN_MCP_GO_PARALLEL", 1, logger),
	}
	if goTyped.CacheBytes < 0 {
		logger.Logf(kenmcp.LogWarn, "KEN_MCP_GO_CACHE_MB must not be negative: remembering no answers")
		goTyped.CacheBytes = 0
	}
	if goTyped.Enabled() {
		resident := "programs kept, sized to the configurations"
		if goTyped.MaxResident > 0 {
			resident = fmt.Sprintf("up to %d configurations kept", goTyped.MaxResident)
		} else if goTyped.MaxResident < 0 {
			resident = "nothing kept loaded"
		}
		logger.Logf(kenmcp.LogInfo, "go typed tier (engine %s): %s (idle stop %s), %d MB of answers (KEN_MCP_GO_*)",
			goTyped.Engine, resident, goTyped.IdleTimeout, goTyped.CacheBytes>>20)
	}

	// M5: neural reranker — opt-in (default off), loaded lazily on the
	// first hybrid+rerank query so the ~491 ms encoder.Load stays off the
	// cold-start path. The model is shared across every WatchedIndex (via
	// wi.SetReranker), so the content-hash LRU survives per-source rebuilds
	// and watcher snapshot swaps. setupReranker reads KEN_MCP_RERANK* and
	// returns the lazy loader + per-index options; rl carries the cache
	// scope/dim/path the shutdown save path reads. Failure mode: lazyReranker
	// stays nil and hybrid-rerank queries transparently downgrade to hybrid.
	// See docs/internal/perf-campaign-startup-query.md M2.
	lazyReranker, rl, rerankerOptions, rerankEnabled, rerankModelDir := setupReranker(logger)

	// Resolve the effective serving mode: a non-bm25 mode with no model
	// downgrades to bm25 and (with KEN_MCP_AUTO_FETCH on) marks the model
	// dir for a background fetch + later upgrade. sm.want* records the
	// requested mode so the auto-fetch goroutine knows the upgrade target.
	autoFetch := envcfg.EnvBool("KEN_MCP_AUTO_FETCH", true, logger)
	sm := resolveStartupMode(modeStr, modelDir, modelAvailable(modelDir), autoFetch, logger)

	return Config{
		Transport:         transport,
		HTTP:              httpCfg,
		CacheSize:         size,
		ModelDir:          modelDir,
		RerankModelDir:    rerankModelDir,
		Chunker:           chunker,
		DefaultRepo:       defaultRepo,
		NoAutoMigrations:  noAutoMigrations,
		SnapshotEnabled:   snapshotEnabled,
		LazyEnrich:        lazyEnrich,
		Staged:            staged,
		EmbedCacheEnabled: embedCacheEnabled,
		EmbedCacheMax:     embedCacheMax,
		MmapModel:         mmapModel,
		HookSocket:        envcfg.EnvBool("KEN_MCP_HOOK_SOCKET", true, logger),
		GoTyped:           goTyped,
		Startup:           sm,

		Index:                     loadIndexOptions(),
		DB:                        loadDBConfig(logger),
		RerankTelemetryInResponse: envcfg.EnvBool("KEN_MCP_RERANK_TELEMETRY", false, logger),
		UsageStatsDisabled:        envcfg.EnvBool("KEN_NO_USAGE_STATS", false, logger),
		UsageStatsPath:            strings.TrimSpace(os.Getenv("KEN_USAGE_STATS_PATH")),
		ShutdownGrace:             envcfg.EnvDuration("KEN_MCP_SHUTDOWN_GRACE", defaultShutdownGrace, logger),

		lazyReranker:    lazyReranker,
		rerankerLoader:  rl,
		rerankerOptions: rerankerOptions,
		rerankEnabled:   rerankEnabled,
	}
}

// Run assembles the server from cfg and serves until the client closes
// stdin or a shutdown signal arrives. It returns after a clean shutdown and
// exits the process non-zero otherwise: an unusable pre-built index for the
// default repo, a server error, an expired shutdown grace, a second signal.
func Run(cfg Config, logger *kenmcp.Logger) {
	var (
		transport, httpCfg                = cfg.Transport, cfg.HTTP
		size, chunker, defaultRepo        = cfg.CacheSize, cfg.Chunker, cfg.DefaultRepo
		noAutoMigrations, snapshotEnabled = cfg.NoAutoMigrations, cfg.SnapshotEnabled
		lazyEnrich, staged, mmapModel     = cfg.LazyEnrich, cfg.Staged, cfg.MmapModel
		embedCacheEnabled, embedCacheMax  = cfg.EmbedCacheEnabled, cfg.EmbedCacheMax
		sm                                = cfg.Startup
		lazyReranker, rl                  = cfg.lazyReranker, cfg.rerankerLoader
		rerankerOptions, rerankEnabled    = cfg.rerankerOptions, cfg.rerankEnabled
	)

	// goHost is what the Go typed tier keeps between calls, for every repo this server serves. With zero options it is
	// stateless. Every Workspace feeds it its watcher's changes, and the server closes it on shutdown.
	goHost := engine.NewGoTypedHost(cfg.GoTyped)

	// buildState is the live mode/model the cache Builder reads; the
	// auto-fetch goroutine flips it bm25 → hybrid once the model arrives.
	bs := &buildState{mode: sm.mode, modeStr: sm.modeStr, modelDir: sm.modelDir}

	// dbExtrasHolder carries the latest Tier-2 DB chunk set so a rebuilt
	// default repo re-inherits it after LRU eviction (audit db/mcp §1).
	// dbDefaultKey is the normalized cache key the extras attach to; the
	// Builder matches its `source` arg against it. Empty when no default
	// repo or no DB is configured — the Builder's apply then no-ops.
	dbExtrasHolder := &dbExtras{}
	var dbDefaultKey string
	if defaultRepo != "" {
		if k, _, kerr := kenmcp.NormalizeKey(defaultRepo); kerr == nil {
			dbDefaultKey = k
		}
	}
	rerankStatus := "off"
	if lazyReranker != nil {
		rerankStatus = "on (lazy)"
	} else if rerankEnabled {
		rerankStatus = "on-but-unavailable"
	}
	logger.Logf(kenmcp.LogInfo, "starting (mode=%s chunker=%s cache_size=%d default_repo=%q fold_migrations=%v rerank=%s)",
		sm.modeStr, chunker, size, defaultRepo, !noAutoMigrations, rerankStatus)

	// Loud security warning when agent-supplied local-path repos are unconfined
	// (KEN_MCP_ALLOWED_REPO_ROOTS unset). ken-mcp is long-lived and an agent can
	// pass any local `repo`, so an injection-steered agent could read arbitrary
	// files. Setting the env var confines it and silences this.
	if w := kenmcp.RepoConfinementWarning(); w != "" {
		logger.Logf(kenmcp.LogWarn, "%s", w)
	}

	// Builder: clone http(s) URLs to a temp dir; index local paths
	// in-place. mcp.NormalizeKey hands us either a canonical URL or an
	// absolute path — we discriminate on the scheme prefix here.
	//
	// v0.3: returns *search.WatchedIndex. A live build watches (the
	// in-process LRU otherwise serves stale results when an agent edits
	// files mid-session); a pre-built index (ADR-024, <dir>/.ken/index.bin)
	// is served frozen with no watcher via openWorkspace. The cache
	// calls wix.Close() before invoking the user cleanup, so a live
	// build's watcher fds drop before the temp clone dir is rm-rf'd
	// (Close() is a no-op for the static pre-built case).
	builder := (&repoBuilder{
		logger:            logger,
		bs:                bs,
		chunker:           chunker,
		embedCacheEnabled: embedCacheEnabled,
		embedCacheMax:     embedCacheMax,
		snapshotEnabled:   snapshotEnabled,
		noAutoMigrations:  noAutoMigrations,
		lazyEnrich:        lazyEnrich,
		staged:            staged,
		mmapModel:         mmapModel,
		lazyReranker:      lazyReranker,
		rerankerOptions:   rerankerOptions,
		index:             cfg.Index,
		goTyped:           goHost,
		dbDefaultKey:      dbDefaultKey,
		dbExtras:          dbExtrasHolder,
	}).Build

	cache := kenmcp.NewCache(size, builder)

	// Eager pre-built-index validation for the default repo. If the
	// operator placed a <repo>/.ken/index.bin, we want a mode/chunker
	// mismatch to fail LOUDLY at startup (not silently fall back to a
	// 44s live build on the first query, nor serve wrong-config results).
	// Only fires when a pre-built file exists — repos without one stay
	// fully lazy (no startup build cost). A successful eager Get also
	// warms the cache so the first real query is instant.
	if defaultRepo != "" && localPathHasPrebuilt(defaultRepo) {
		if _, err := cache.Get(context.Background(), defaultRepo); err != nil {
			logger.Logf(kenmcp.LogError, "default repo pre-built index unusable: %v", err)
			os.Exit(1)
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// v0.7.0 (ADR-017) Tier-2 wiring: when KEN_DB_DSN is set, introspect
	// the configured database and union its chunks into the default
	// repo's index. Schema-only by default; opt-in row sampling via
	// KEN_DB_SAMPLE_ROWS; periodic refresh via KEN_DB_REINDEX_INTERVAL;
	// manual refresh via SIGHUP. DB chunks attach to the default repo
	// specifically — multi-repo searches (no default) get FS-only.
	//
	// v0.8.0 Part 2 + Part 3 addendum (ADR-020): wireDBTier2 returns
	// the *mcpdb.Refresher (or nil) so NewServer can register the
	// reindex_db tool AND wire chunk integration. We run wireDBTier2
	// BEFORE NewServer specifically for this — otherwise the
	// Refresher wouldn't exist at tool-registration time.
	//
	// Returns (nil refresher, nil cleanup) when Tier 2 isn't configured
	// or initial connection fails (the latter logs warn and continues
	// with FS-only rather than crashing startup).
	refresher, dbCleanup := wireDBTier2(ctx, logger, cache, defaultRepo, dbExtrasHolder, cfg.DB)

	// Background model auto-fetch (KEN_MCP_AUTO_FETCH, default on). When the
	// model was missing at startup we serve bm25 now; this pulls the model,
	// flips the build state to the requested hybrid/semantic mode, and
	// purges the cache so the next query rebuilds with embeddings (search
	// reads the index's own mode per query, so the rebuild upgrades search
	// automatically). Skipped — with a restart prompt — when a database is
	// attached, since the DB Refresher holds the default repo's index.
	if sm.autoFetchDest != "" {
		go autoFetchModel(ctx, bs, sm.wantMode, sm.wantStr, sm.autoFetchDest, refresher != nil, cache, defaultRepo, autoFetchRealFetch, logger)
	}

	// M8d telemetry wiring. Two independent gates:
	//   - log: ON when reranker is loaded AND log level ≤ info. Emits
	//     a per-query [telemetry] line to stderr (operator-visible only;
	//     never reaches the agent or pollutes stdout JSON-RPC).
	//   - response body: ON when KEN_MCP_RERANK_TELEMETRY=1. Appends
	//     the same line to the search tool result text. Opt-in because
	//     adding fields to the agent-facing wire format is a behavior
	//     change.
	// Either gate enables collection in the search code path; both off
	// means the zero-config path (no time.Now bookkeeping).
	telemetryInResponse := cfg.RerankTelemetryInResponse
	var telemetryLog func(query string, t engine.Telemetry)
	if lazyReranker != nil && logger.Level <= kenmcp.LogInfo {
		telemetryLog = func(query string, t engine.Telemetry) {
			logger.Logf(kenmcp.LogInfo,
				"search %q total=%s stage1=%s rerank=%s blend=%s n=%d cache=%d/%d q_enc=%s cand_enc=%s",
				query, t.TotalWall, t.Stage1Wall, t.RerankWall, t.BlendWall,
				t.RerankerN, t.RerankerCacheHits, t.RerankerCacheMisses,
				t.RerankerQueryEncode, t.RerankerCandidateEncode)
		}
	}

	// M9 usage stats. Default: track to ~/.ken/savings.jsonl (semble's
	// behavior). Opt out via KEN_NO_USAGE_STATS=1; override the path
	// with KEN_USAGE_STATS_PATH=/custom.jsonl.
	//
	// Privacy: internal/usage NEVER records query text or file paths.
	// Only ts + call type + result count + char counts are persisted.
	var usageRecorder *usage.Recorder
	if cfg.UsageStatsDisabled {
		logger.Logf(kenmcp.LogInfo, "usage stats: tracking disabled via KEN_NO_USAGE_STATS=1")
	} else {
		usagePath := cfg.UsageStatsPath
		if usagePath == "" {
			usagePath = usage.DefaultPath()
		}
		if usagePath != "" {
			usageRecorder = usage.NewRecorder(usagePath)
			logger.Logf(kenmcp.LogInfo, "usage stats: appending to %s (counts + chars only; query text NEVER logged; opt out via KEN_NO_USAGE_STATS=1)", usagePath)
		}
	}

	srvCfg := kenmcp.Config{
		GoTyped:             goHost,
		Cache:               cache,
		DefaultRepo:         defaultRepo,
		Mode:                sm.mode,
		Chunker:             chunker,
		TelemetryLog:        telemetryLog,
		TelemetryInResponse: telemetryInResponse,
		// Warn-level sink for the full (unsanitized) reindex_db error (audit
		// R5-2). Goes to stderr — never stdout (JSON-RPC channel).
		Logf: func(format string, args ...any) { logger.Logf(kenmcp.LogWarn, format, args...) },
	}
	// v0.8.0 Part 3 addendum: *mcpdb.Refresher satisfies mcp.DBIntegration, and
	// nil refresher → reindex_db tool NOT registered (tools/list stays honest for
	// FS-only deployments). Assign only when non-nil (audit R5-2): wireDBTier2
	// returns a CONCRETE-nil *mcpdb.Refresher at five sites (no DSN, validation/
	// setup failure, …), and a concrete-nil in an interface field is a NON-nil
	// interface — so `cfg.DB != nil` would be true with no KEN_DB_DSN at all,
	// registering reindex_db on every FS-only server and defeating handleReindexDB's
	// `cfg.DB == nil` honest fast path. Mirrors the usageRecorder / dbCleanup guards.
	withModelDirs(&srvCfg, cfg)
	if refresher != nil {
		srvCfg.DB = refresher
	}
	// Assign only when non-nil (audit R13): a nil *usage.Recorder stored into
	// the interface field would make cfg.UsageRecorder non-nil, so the
	// `rec == nil` fast-path never fires and every search/find_related pays
	// the unique-file stat cost for a disabled feature. Mirrors the
	// fsOpts.EmbedCache guard.
	if usageRecorder != nil {
		srvCfg.UsageRecorder = usageRecorder
	}
	srv := kenmcp.NewServer(srvCfg)

	// The edit hook's way in (ADR-067): a command cannot reach a stdio server, so the server listens on a socket of
	// its own. Not for the http transport, which serves other machines.
	stopHook := func() {}
	if cfg.HookSocket && transport != transportHTTP && engine.GoPath() != "" {
		if stop, path, herr := kenmcp.ServeHook(&srvCfg, ""); herr != nil {
			logger.Logf(kenmcp.LogWarn, "hook socket: not listening (%v): `ken hook check-edit` will check each edit from nothing", herr)
		} else {
			stopHook = stop
			logger.Logf(kenmcp.LogInfo, "hook socket: listening on %s for `ken hook check-edit`", path)
		}
	}

	// Shutdown cleanup: drop temp clone directories (disk leak) and, M9,
	// persist the rerank LRU to disk so the next ken-mcp launch starts warm.
	// Best-effort — a save failure logs warn and cleanup continues.
	//
	// M1 (code review §3): run this SYNCHRONOUSLY after srv.Run returns, on
	// EVERY exit path. The prior version gated cleanup on <-ctx.Done(), which
	// fires only on SIGINT/SIGTERM — so the common stdio shutdown (client
	// closes stdin → srv.Run returns io.EOF, ctx never cancelled) skipped it,
	// leaking clone dirs and silently defeating the warm-start cache. Running
	// it inline also removes the goroutine race (main could exit mid-cleanup).
	cleanup := func() {
		// M9 persistent cache save — only when the lazy reranker actually
		// loaded (otherwise there's nothing in its LRU to save).
		if lazyReranker != nil && lazyReranker.Loaded() && rl != nil && rl.cachePath != "" {
			if nr := lazyReranker.Inner(); nr != nil {
				if _, _, sz := nr.CacheStats(); sz > 0 {
					if serr := nr.SaveCache(rl.cachePath, filepath.Base(rl.modelDir), rl.quant); serr != nil {
						logger.Logf(kenmcp.LogWarn, "rerank cache: save to %s failed: %v", rl.cachePath, serr)
					} else {
						logger.Logf(kenmcp.LogInfo, "rerank cache: saved %d entries to %s", sz, rl.cachePath)
					}
				}
			}
		}
		if dbCleanup != nil {
			dbCleanup()
		}
		// Flush + close the cached usage-stats append handle (audit §19).
		_ = usageRecorder.Close()
		stopHook()
		cache.Close()
		goHost.Close() // stops any gopls the Go typed tier kept alive

	}

	// cleanup runs exactly once, from whichever shutdown path reaches it.
	var cleanupOnce sync.Once
	doCleanup := func() { cleanupOnce.Do(cleanup) }

	// finish is the normal terminal path (Run returned on its own): clean up,
	// then exit. io.EOF (client closed stdin) and context.Canceled
	// (SIGINT/SIGTERM after a completed drain) are both clean shutdowns.
	// errors.Is, not ==, so a wrapped EOF from the SDK isn't misclassified as
	// fatal (code review §4). Avoid fmt.Print — stderr only (stdout is the
	// JSON-RPC channel).
	finish := func(err error) {
		doCleanup()
		if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, context.Canceled) {
			logger.Logf(kenmcp.LogError, "server exit: %v", err)
			os.Exit(1)
		}
	}

	// Run the server in a goroutine so main can bound the shutdown drain.
	// srv.Run blocks until the SDK's jsonrpc2 layer is idle — i.e. in-flight
	// tool calls DO drain (code review Task B). The residual risk it addresses
	// here: a ctx-ignoring in-flight build could make that drain arbitrarily
	// long, and a second signal was previously swallowed by NotifyContext.
	runDone := make(chan error, 1)
	var httpSrv *http.Server // non-nil only in http transport mode
	switch transport {
	case transportHTTP:
		// Streamable HTTP transport (ADR-041): one shared srv behind ken's
		// auth + rate-limit middleware, on an http.Server we own so shutdown is
		// bounded like the stdio path. ReadHeaderTimeout guards slow-header DoS.
		httpSrv = &http.Server{
			Addr:              httpCfg.Addr,
			Handler:           kenmcp.NewHTTPHandler(srv, httpCfg),
			ReadHeaderTimeout: 10 * time.Second,
		}
		logger.Logf(kenmcp.LogWarn,
			"serving MCP over HTTP on %s — NETWORK-EXPOSED. Bearer auth is required; TLS is NOT provided "+
				"(front ken-mcp with a TLS-terminating reverse proxy). Rate limit: %d req/min per client IP.",
			httpCfg.Addr, httpCfg.RateLimitPerMin)
		go func() {
			err := httpSrv.ListenAndServe()
			if errors.Is(err, http.ErrServerClosed) {
				err = nil
			}
			runDone <- err
		}()
	default:
		go func() { runDone <- srv.Run(ctx, &sdkmcp.StdioTransport{}) }()
	}

	select {
	case err := <-runDone:
		// Normal termination — most commonly stdin-EOF, where ctx was never
		// cancelled. Unchanged behavior.
		finish(err)
	case <-ctx.Done():
		// A signal (SIGINT/SIGTERM) arrived; ctx is cancelled and in-flight
		// handlers are draining inside srv.Run (Fix 2 lets a build honor the
		// cancellation now). Give the drain a bounded grace window, then force
		// exit so shutdown can't hang, and register a fresh signal channel so
		// a SECOND signal always force-quits (NotifyContext no longer delivers
		// after the first — the first signal already used its channel).
		grace := cfg.ShutdownGrace
		logger.Logf(kenmcp.LogInfo, "shutdown signal received; draining in-flight requests (grace %s)…", grace)

		// Stdio's srv.Run watches ctx and drains on its own; the http.Server does
		// not, so trigger a bounded graceful shutdown that stops accepting and
		// drains open connections. It returns ListenAndServe → runDone, which the
		// grace/second-signal select below already waits on.
		if httpSrv != nil {
			go func() {
				sctx, scancel := context.WithTimeout(context.Background(), grace)
				defer scancel()
				_ = httpSrv.Shutdown(sctx)
			}()
		}

		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
		defer signal.Stop(sigCh)
		timer := time.NewTimer(grace)
		defer timer.Stop()

		select {
		case err := <-runDone:
			finish(err) // drain completed within the grace window
		case <-timer.C:
			// Non-zero on purpose: an in-flight request was dropped, and a supervisor (or a
			// test) must be able to tell a forced exit from a clean drain, which exits 0.
			logger.Logf(kenmcp.LogWarn, "shutdown grace (%s) expired; forcing exit (an in-flight request did not finish in time)", grace)
			doCleanup()
			os.Exit(1)
		case s := <-sigCh:
			// 128+signal — the code the process would have died with had the signal not
			// been trapped, so a second Ctrl-C reads as SIGINT (130) and a second SIGTERM
			// as 143, never as success.
			logger.Logf(kenmcp.LogWarn, "second signal received; forcing exit")
			doCleanup()
			os.Exit(forcedExitCode(s))
		}
	}
}

// repoBuilder carries the startup config the cache Builder closes over, so the
// per-repo build is a named, testable Build() method instead of the ~15-variable
// capture it used to be inline in main. Mirrors rerankerLoader, which did the
// same for the reranker load. Build has the kenmcp.Builder signature; main
// passes rb.Build to NewCache.
type repoBuilder struct {
	logger            *kenmcp.Logger
	bs                *buildState
	chunker           string
	embedCacheEnabled bool
	embedCacheMax     int
	snapshotEnabled   bool
	noAutoMigrations  bool
	lazyEnrich        bool
	staged            bool
	mmapModel         bool
	lazyReranker      *engine.LazyReranker
	rerankerOptions   []engine.RerankerOption
	index             engine.Options      // the env-derived index settings (Config.Index)
	goTyped           *engine.GoTypedHost // shared by every repo's Workspace: its watcher feeds the typed tier's invalidation
	dbDefaultKey      string              // normalized cache key the DB extras attach to ("" ⇒ none)
	dbExtras          *dbExtras           // shared holder the Refresher publishes DB chunks into
}

// Build is the kenmcp.Builder: clone http(s) URLs to a temp dir; index local
// paths in-place. mcp.NormalizeKey hands either a canonical URL or an absolute
// path — the scheme prefix discriminates here.
//
// v0.3: returns *search.WatchedIndex. A live build watches (the in-process LRU
// otherwise serves stale results when an agent edits files mid-session); a
// pre-built index (ADR-024, <dir>/.ken/index.bin) is served frozen with no
// watcher via openWorkspace. The cache calls wix.Close() before invoking
// the user cleanup, so a live build's watcher fds drop before the temp clone
// dir is rm-rf'd (Close() is a no-op for the static pre-built case).
func (rb *repoBuilder) Build(ctx context.Context, source string) (*kenmcp.RepoBundle, func(), error) {
	var dir string
	var cleanup func()
	if strings.HasPrefix(source, "http://") || strings.HasPrefix(source, "https://") {
		rb.logger.Logf(kenmcp.LogInfo, "cloning %s", redactURLUserinfo(source))
		d, c, err := kenmcp.CloneShallow(ctx, source)
		if err != nil {
			return nil, nil, err
		}
		dir, cleanup = d, c
	} else {
		dir = source
	}
	// Local-path repos only: an http source is a throwaway temp clone
	// (cleanup != nil) that's rm-rf'd on eviction, so .ken/ persistence
	// (snapshot, embed cache) there is wasted work.
	isLocal := cleanup == nil
	bMode, bModeStr, bModelDir := rb.bs.snapshot()

	// M3 embed cache (opt-in): only useful when embedding is used
	// (semantic/hybrid) on a local repo.
	var embedCache *embedcache.Cache
	if rb.embedCacheEnabled && isLocal && bMode != engine.ModeBM25 {
		_ = os.MkdirAll(filepath.Join(dir, ".ken"), 0o755)
		fp := engine.ModelFingerprint(bModelDir)
		if c, cErr := embedcache.Open(filepath.Join(dir, ".ken", "embed.db"), fp, 0, rb.embedCacheMax); cErr != nil {
			rb.logger.Logf(kenmcp.LogWarn, "embed cache disabled for %s (%v)", dir, cErr)
		} else {
			embedCache = c
			rb.logger.Logf(kenmcp.LogInfo, "embed cache on for %s (.ken/embed.db)", dir)
		}
	}
	// Fold the cache close into the eviction cleanup — only when there's a
	// cache, so cleanup stays nil for a plain local repo (keeps the
	// downstream `cleanup != nil` checks meaningful).
	if embedCache != nil {
		origCleanup := cleanup
		cleanup = func() {
			_ = embedCache.Close()
			if origCleanup != nil {
				origCleanup()
			}
		}
	}

	persistSnapshot := rb.snapshotEnabled && isLocal
	wsOpts := engine.Options{
		Mode:                  bModeStr,
		Chunker:               rb.chunker,
		ModelDir:              bModelDir,
		Watch:                 true,
		Snapshot:              persistSnapshot,
		DisableFoldMigrations: rb.noAutoMigrations,
		LogWriter:             os.Stderr,
		LazyEnrichment:        rb.lazyEnrich,
		StagedEmbedding:       rb.staged,
		MmapModel:             rb.mmapModel,
		// KEN_ENRICH and KEN_ANN, the same options the ken CLI's one-shot
		// builds use (ADR-054; before it ken-mcp ignored both).
		DisableEnrichment: rb.index.DisableEnrichment,
		DenseRetriever:    rb.index.DenseRetriever,
		GoTypedHost:       rb.goTyped,
		// engine does not read the environment; the walk limits and the
		// structural cap are the KEN_* values LoadConfig read.
		MaxFileBytes:           rb.index.MaxFileBytes,
		MaxAvgLineBytes:        rb.index.MaxAvgLineBytes,
		MaxFiles:               rb.index.MaxFiles,
		SkipGenerated:          rb.index.SkipGenerated,
		StructuralMaxFileBytes: rb.index.StructuralMaxFileBytes,
	}
	// Assign the interface only when non-nil so a nil *Cache doesn't become
	// a non-nil VecCache holding a nil pointer.
	if embedCache != nil {
		wsOpts.EmbedCache = embedCache
	}
	open := openWorkspace
	if !isLocal {
		open = openLiveWorkspace // a clone's own .ken/index.bin is not the operator's
	}
	ws, err := open(ctx, dir, wsOpts, rb.logger)
	if err != nil {
		if cleanup != nil {
			cleanup()
		}
		return nil, nil, err
	}
	// M5: attach the boot-time NeuralReranker (if any) to this
	// WatchedIndex. The same instance is shared across every repo's
	// WatchedIndex AND survives the watcher's snapshot republishes,
	// so the content-hash LRU stays warm regardless of file churn or
	// switching between repos.
	if rb.lazyReranker != nil {
		ws.SetReranker(rb.lazyReranker, rb.rerankerOptions...)
	}
	// Tier-2 self-heal (audit db/mcp §1): if this is the pinned default
	// repo and the Refresher has published DB chunks, re-apply them so a
	// rebuild after LRU eviction inherits the schema chunks instead of
	// serving FS-only. No-op on the very first build (holder empty) and
	// for every non-default repo.
	if rb.dbDefaultKey != "" && source == rb.dbDefaultKey {
		if extras := rb.dbExtras.load(); len(extras) > 0 {
			ws.SetExtraChunks(extras)
			rb.logger.Logf(kenmcp.LogInfo, "Tier 2: re-applied %d DB chunks to rebuilt default repo %q", len(extras), dir)
		}
	}
	// Log reindex activity at info-level so warn-default runs stay
	// quiet but `KEN_MCP_LOG_LEVEL=info` shows agents the file
	// watcher is doing its job. Stays on stderr (never stdout, the
	// MCP JSON-RPC channel). setOnFlush is ws.SetOnFlush for an
	// engine-backed index (composes with engine's own ADR-039
	// snapshot-persist-on-flush hook) or the raw WatchedIndex's
	// SetOnFlush for the ADR-024 static pre-built case (never fires —
	// a frozen index has no watcher — so persistence is moot there).
	ws.SetOnFlush(func(msg string) {
		rb.logger.Logf(kenmcp.LogInfo, "%s: %s", dir, msg)
		// M2: a flush rebuilds the index snapshot, leaving the old
		// corpus/postings/vectors as garbage. Hand the freed pages
		// back to the OS so a long-lived idle server doesn't sit on
		// ~2× the live heap. App-layer only (see gc.go).
		debug.FreeOSMemory()
	})

	// The Workspace is the bundle: the tools query it, its structural index
	// is built lazily on first use (cold-start M0) and follows edits
	// (ADR-048), and reaping the bundle closes it.
	debug.FreeOSMemory()
	return &kenmcp.RepoBundle{Workspace: ws}, cleanup, nil
}

// startupMode is the effective serving configuration resolved by
// resolveStartupMode: the mode/modelDir the server actually runs with
// (after any model-missing downgrade to bm25), the originally-requested
// mode (so the background auto-fetch knows what to upgrade to), and the
// dir to fetch the model into (empty ⇒ no auto-fetch).
type startupMode struct {
	mode     engine.Mode
	modeStr  string
	modelDir string

	wantMode engine.Mode
	wantStr  string

	autoFetchDest string
}

// resolveStartupMode turns the requested mode + whether a model is present
// into the effective serving config. A non-bm25 mode with no model
// downgrades to bm25 (lexical-only); if autoFetch is on and a model dir is
// known, autoFetchDest is set so the caller kicks off a background fetch +
// later upgrade. modelPresent is passed in (not stat'd here) so the
// decision logic is unit-testable without a filesystem.
func resolveStartupMode(modeStr, modelDir string, modelPresent, autoFetch bool, logger *kenmcp.Logger) startupMode {
	mode, err := engine.ParseMode(modeStr)
	if err != nil {
		// modeStr already passed envcfg.EnvEnum(ModeNames()), so this is
		// unreachable today; kept so a future ModeNames/ParseMode skew is
		// caught rather than silently mis-served.
		logger.Logf(kenmcp.LogError, "internal: KEN_MCP_MODE=%q passed envEnum but failed ParseMode: %v — defaulting to bm25",
			modeStr, err)
		mode = engine.ModeBM25
	}
	sm := startupMode{mode: mode, modeStr: modeStr, modelDir: modelDir, wantMode: mode, wantStr: modeStr}
	if mode == engine.ModeBM25 || modelPresent {
		return sm
	}
	if autoFetch && modelDir != "" {
		sm.autoFetchDest = modelDir
		logger.Logf(kenmcp.LogInfo,
			"no Model2Vec model at %q — fetching %s in the background (~62 MB); "+
				"serving bm25 until it lands, then upgrading to %s "+
				"(KEN_MCP_AUTO_FETCH=0 disables this; `ken download-model` pre-seeds it)",
			modelDir, modelfetch.DefaultModel, sm.wantStr)
	} else {
		logger.Logf(kenmcp.LogWarn,
			"no Model2Vec model at %q — serving bm25 mode "+
				"(run `ken download-model`, or set KEN_MCP_AUTO_FETCH=1 to fetch it automatically)",
			modelDir)
	}
	sm.mode = engine.ModeBM25
	sm.modeStr = "bm25"
	sm.modelDir = ""
	return sm
}

// rerankerLoader lazily constructs the neural reranker on the first
// hybrid+rerank query: encoder.Load (~491 ms f32) + NeuralReranker +
// persistent-cache hydration. Extracted from main's startup closure so the
// load is a named, testable Load() method rather than a 7-variable
// capture. Load() records the cache scope + dim, which the shutdown save
// path reads to persist the LRU under the same key.
type rerankerLoader struct {
	modelDir          string
	quant             string
	cacheSize         int
	cachePath         string
	topN              int
	beta              float64
	adaptiveThreshold float64
	adaptiveMinN      int
	logger            *kenmcp.Logger
}

// Load is the search.NewLazyReranker loader. On model-load failure it
// returns the error (LazyReranker passes through → query downgrades to
// hybrid).
func (l *rerankerLoader) Load() (*engine.NeuralReranker, error) {
	var (
		enc     encoder.Encoder
		loadErr error
	)
	switch l.quant {
	case "int8":
		enc, loadErr = encoder.LoadQ8(l.modelDir)
	default:
		enc, loadErr = encoder.Load(l.modelDir)
	}
	if loadErr != nil {
		l.logger.Logf(kenmcp.LogWarn,
			"lazy rerank load: failed to load model from %q (quant=%s): %v — "+
				"hybrid-rerank queries will downgrade to hybrid", l.modelDir, l.quant, loadErr)
		return nil, loadErr
	}
	nr := engine.NewNeuralRerankerSized(enc, l.cacheSize)
	if l.cachePath != "" {
		loaded, lerr := nr.LoadCache(l.cachePath, filepath.Base(l.modelDir), l.quant)
		switch {
		case lerr == nil:
			l.logger.Logf(kenmcp.LogInfo, "rerank cache: loaded %d entries from %s", loaded, l.cachePath)
		case errors.Is(lerr, os.ErrNotExist):
			l.logger.Logf(kenmcp.LogInfo, "rerank cache: %s not present yet (first run); starting cold", l.cachePath)
		case errors.Is(lerr, engine.ErrRerankCacheScopeMismatch), errors.Is(lerr, engine.ErrRerankCacheDimMismatch):
			l.logger.Logf(kenmcp.LogWarn, "rerank cache: %s scope/dim mismatch (%v); starting cold, next save will overwrite", l.cachePath, lerr)
		case errors.Is(lerr, engine.ErrRerankCacheCorrupt), errors.Is(lerr, engine.ErrRerankCacheFormatVersion):
			l.logger.Logf(kenmcp.LogWarn, "rerank cache: %s unusable (%v); starting cold, next save will overwrite", l.cachePath, lerr)
		default:
			l.logger.Logf(kenmcp.LogWarn, "rerank cache: load failed (%v); starting cold", lerr)
		}
	}
	l.logger.Logf(kenmcp.LogInfo,
		"rerank: loaded %s on first query (quant=%s top_n=%d cache_size=%d beta=%v adaptive=%v:%d cache_path=%q)",
		l.modelDir, l.quant, l.topN, l.cacheSize, l.beta,
		l.adaptiveThreshold, l.adaptiveMinN, l.cachePath)
	return nr, nil
}

// parseRerankAdaptive parses KEN_MCP_RERANK_ADAPTIVE ("THRESHOLD:MINN",
// e.g. "0.30:10"). Empty → (0, 0) silently; malformed → (0, 0) with a
// warn. (0, 0) means adaptive rerank is disabled.
func parseRerankAdaptive(logger *kenmcp.Logger) (threshold float64, minN int) {
	raw := strings.TrimSpace(os.Getenv("KEN_MCP_RERANK_ADAPTIVE"))
	if raw == "" {
		return 0, 0
	}
	if parts := strings.SplitN(raw, ":", 2); len(parts) == 2 {
		if t, terr := strconv.ParseFloat(parts[0], 64); terr == nil {
			if m, merr := strconv.Atoi(parts[1]); merr == nil {
				threshold, minN = t, m
			}
		}
	}
	if threshold == 0 || minN == 0 {
		logger.Logf(kenmcp.LogWarn,
			"invalid KEN_MCP_RERANK_ADAPTIVE=%q: expected THRESHOLD:MINN (e.g. 0.30:10) — adaptive disabled",
			raw)
		return 0, 0
	}
	return threshold, minN
}

// resolveRerankCachePath returns the M9 persistent rerank-cache path.
// KEN_MCP_RERANK_CACHE overrides (explicit empty disables persistence);
// otherwise ~/.ken/rerank-cache-<quant>.bin — per-quant so an f32 and an
// int8 cache coexist. "" ⇒ persistence disabled.
func resolveRerankCachePath(quant string) string {
	if raw, set := os.LookupEnv("KEN_MCP_RERANK_CACHE"); set {
		return strings.TrimSpace(raw)
	}
	home, _ := os.UserHomeDir()
	if home == "" {
		return ""
	}
	return filepath.Join(home, ".ken", fmt.Sprintf("rerank-cache-%s.bin", quant))
}

// setupReranker reads the KEN_MCP_RERANK* env. Returns (nil, nil, nil,
// false) when rerank is off; (nil, nil, nil, true) when it's on but the
// model is unavailable (hybrid-rerank queries transparently downgrade);
// and the wired (LazyReranker, loader, per-index options, true) otherwise.
// The loader is returned so main's shutdown path can persist the rerank
// LRU under the scope/dim Load() recorded. Mirrors wireDBTier2's shape:
// reads env, logs, returns the wired components. The last result is the rerank
// model directory it resolved ("" when rerank is off or none is configured).
func setupReranker(logger *kenmcp.Logger) (*engine.LazyReranker, *rerankerLoader, []engine.RerankerOption, bool, string) {
	if !envcfg.EnvBool("KEN_MCP_RERANK", false, logger) {
		return nil, nil, nil, false, ""
	}
	modelDir := envcfg.EnvPath("KEN_MCP_RERANK_MODEL_DIR", logger)
	topN := envcfg.EnvInt("KEN_MCP_RERANK_TOP_N", 50, logger)
	cacheSize := envcfg.EnvInt("KEN_MCP_RERANK_CACHE_SIZE", engine.DefaultRerankCacheSize, logger)
	beta := envcfg.EnvFloat("KEN_MCP_RERANK_BETA", 0.25, logger)
	// Validate before wiring (audit §22): cmd/ken validates these but the
	// MCP side passed them straight to engine.WithRerankN / WithRerankBlendBeta,
	// so KEN_MCP_RERANK_TOP_N=-5 or a beta outside [0,1] reached the reranker
	// unchecked. Clamp to the documented defaults with a warning.
	if topN <= 0 {
		logger.Logf(kenmcp.LogWarn, "KEN_MCP_RERANK_TOP_N=%d must be > 0 — using 50", topN)
		topN = 50
	}
	if beta < 0 || beta > 1 {
		logger.Logf(kenmcp.LogWarn, "KEN_MCP_RERANK_BETA=%v must be in [0,1] — using 0.25", beta)
		beta = 0.25
	}
	// Default int8: aikit ≥v1.5.0's q8 reranker reaches f32 latency parity at
	// ~21× less runtime memory + ¼ weight storage, cosine 0.997 unchanged.
	quant := envcfg.EnvEnum("KEN_MCP_RERANK_QUANT", []string{"f32", "int8"}, "int8", logger)
	adaptiveThreshold, adaptiveMinN := parseRerankAdaptive(logger)

	if modelDir == "" {
		logger.Logf(kenmcp.LogWarn,
			"KEN_MCP_RERANK=on but KEN_MCP_RERANK_MODEL_DIR is empty — "+
				"hybrid-rerank queries will downgrade to hybrid "+
				"(set KEN_MCP_RERANK_MODEL_DIR to a CodeRankEmbed snapshot; "+
				"`ken download-model --rerank` fetches one to ~/.ken/rerank-model)")
		return nil, nil, nil, true, ""
	}
	if !modelAvailable(modelDir) {
		logger.Logf(kenmcp.LogWarn,
			"no CodeRankEmbed model at KEN_MCP_RERANK_MODEL_DIR=%q — "+
				"hybrid-rerank queries will downgrade to hybrid", modelDir)
		return nil, nil, nil, true, modelDir
	}

	opts := []engine.RerankerOption{
		engine.WithRerankN(topN),
		engine.WithRerankBlendBeta(beta),
	}
	if adaptiveThreshold > 0 && adaptiveMinN > 0 {
		opts = append(opts, engine.WithAdaptiveRerankN(adaptiveThreshold, adaptiveMinN))
	}
	loader := &rerankerLoader{
		modelDir:          modelDir,
		quant:             quant,
		cacheSize:         cacheSize,
		cachePath:         resolveRerankCachePath(quant),
		topN:              topN,
		beta:              beta,
		adaptiveThreshold: adaptiveThreshold,
		adaptiveMinN:      adaptiveMinN,
		logger:            logger,
	}
	lazy := engine.NewLazyReranker(loader.Load)
	logger.Logf(kenmcp.LogInfo,
		"rerank: lazy-load configured (quant=%s top_n=%d beta=%v adaptive=%v:%d); model will load on first hybrid+rerank query",
		quant, topN, beta, adaptiveThreshold, adaptiveMinN)
	return lazy, loader, opts, true, modelDir
}

// loadIndexOptions reads the index settings that apply to every repo.
// engine does not read the environment, so this binary's edge does.
func loadIndexOptions() engine.Options {
	walk := envcfg.WalkLimits()
	return engine.Options{
		// KEN_ENRICH and KEN_ANN, the same options the ken CLI's one-shot
		// builds use (ADR-054; before it ken-mcp ignored both).
		DisableEnrichment:      envcfg.EnrichDisabled(),
		DenseRetriever:         envcfg.DenseRetriever(),
		MaxFileBytes:           walk.MaxFileBytes,
		MaxAvgLineBytes:        walk.MaxAvgLineBytes,
		MaxFiles:               walk.MaxFiles,
		SkipGenerated:          walk.SkipGenerated,
		StructuralMaxFileBytes: envcfg.StructuralMaxFileBytes(),
	}
}

// DBConfig is the KEN_DB_* family as read at startup.
type DBConfig struct {
	DSN             string        // KEN_DB_DSN; empty means no database
	SampleRows      int           // KEN_DB_SAMPLE_ROWS
	ReindexInterval time.Duration // KEN_DB_REINDEX_INTERVAL
	StartupTimeout  time.Duration // KEN_DB_STARTUP_TIMEOUT
	IncludeSchemas  []string      // KEN_DB_SCHEMAS
	ExcludeSchemas  []string      // KEN_DB_EXCLUDE_SCHEMAS (dropped when IncludeSchemas is set)
	EnableListen    bool          // KEN_DB_LISTEN
}

// loadDBConfig reads the KEN_DB_* family, warning about each invalid value.
// With KEN_DB_DSN unset or invalid the other variables are not read, so
// they are not validated either.
func loadDBConfig(logger *kenmcp.Logger) DBConfig {
	dsn := envcfg.EnvDSN("KEN_DB_DSN", logger)
	if dsn == "" {
		return DBConfig{}
	}
	sampleRows := envcfg.EnvInt("KEN_DB_SAMPLE_ROWS", 0, logger)
	if sampleRows < 0 {
		logger.Logf(kenmcp.LogWarn, "KEN_DB_SAMPLE_ROWS=%d: must be non-negative — using 0", sampleRows)
		sampleRows = 0
	}
	reindex := envcfg.EnvDuration("KEN_DB_REINDEX_INTERVAL", 0, logger)
	// Bound the startup introspection so an unreachable DSN can't hang the
	// server before it serves JSON-RPC (audit db/mcp §3).
	startupTimeout := envcfg.EnvDuration("KEN_DB_STARTUP_TIMEOUT", 30*time.Second, logger)

	// v0.7.2 (ADR-019) schema filtering: KEN_DB_SCHEMAS (allow-list) +
	// KEN_DB_EXCLUDE_SCHEMAS (deny-list). When both are set the allow-
	// list wins — log a warn here (before passing to internal/db so the
	// library-level fallback in filterSchema is also explicit).
	includeSchemas := envcfg.EnvCommaList("KEN_DB_SCHEMAS")
	excludeSchemas := envcfg.EnvCommaList("KEN_DB_EXCLUDE_SCHEMAS")
	if len(includeSchemas) > 0 && len(excludeSchemas) > 0 {
		logger.Logf(kenmcp.LogWarn,
			"KEN_DB_SCHEMAS and KEN_DB_EXCLUDE_SCHEMAS both set; allow-list wins, deny-list ignored")
		excludeSchemas = nil
	}
	// SQLite is single-schema — the env vars are no-ops there. Log
	// debug so operators who set them with a SQLite DSN see that ken
	// noticed but isn't applying them. Use the engine-routing helper
	// from internal/db indirectly: a `sqlite:` / `sqlite3:` scheme on
	// the DSN means SQLite.
	if (len(includeSchemas) > 0 || len(excludeSchemas) > 0) &&
		(strings.HasPrefix(strings.ToLower(dsn), "sqlite:") ||
			strings.HasPrefix(strings.ToLower(dsn), "sqlite3:")) {
		logger.Logf(kenmcp.LogDebug,
			"KEN_DB_SCHEMAS / KEN_DB_EXCLUDE_SCHEMAS set but DSN is SQLite — schema filtering not supported for SQLite (single-schema engine), env vars ignored")
	}

	return DBConfig{
		DSN:             dsn,
		SampleRows:      sampleRows,
		ReindexInterval: reindex,
		StartupTimeout:  startupTimeout,
		IncludeSchemas:  includeSchemas,
		ExcludeSchemas:  excludeSchemas,
		EnableListen:    envcfg.EnvBool("KEN_DB_LISTEN", false, logger),
	}
}

// wireDBTier2 wires the v0.7.0 Tier-2 database introspection path. No-op
// when KEN_DB_DSN is unset. Otherwise:
//
//  1. Takes the KEN_DB_* settings LoadConfig read (loadDBConfig).
//  2. Pre-builds the defaultRepo WatchedIndex via the cache (so we
//     have a concrete swap target before Refresher needs one).
//  3. Runs db.IndexSchema once at startup; pushes the chunks via
//     wix.SetExtraChunks.
//  4. If KEN_DB_REINDEX_INTERVAL > 0, spawns refresher.Run(ctx) in a
//     goroutine for periodic refresh.
//  5. Installs SIGHUP handler (unix-only via watchSIGHUP) that calls
//     refresher.Refresh on each signal.
//
// Returns the *db.Refresher (or nil if Tier 2 wasn't enabled / initial
// setup failed) plus a cleanup func. The Refresher is forwarded to
// NewServer's Config.Reindex so the v0.8.0 reindex_db MCP tool
// (ADR-020 Part 2) can call TryRefresh. Cleanup is currently a no-op
// (the Refresher exits when ctx cancels naturally) but reserved as a
// future seam.
//
// Failure modes — all non-fatal (FS-only mode continues, server keeps
// running):
//   - DSN unset: silent no-op.
//   - DSN invalid (envDSN returns ""): warning already logged.
//   - DefaultRepo unset: warning, Tier 2 stays off ("DB chunks must
//     attach to a known repo").
//   - DefaultRepo is an http(s) URL: warning, Tier 2 stays off (eager
//     pre-build would shell out to git, which is too heavy for startup).
//   - Initial cache.Get fails: warning, Tier 2 stays off.
//   - Initial db.IndexSchema fails: warning, Tier 2 stays off (no
//     refresher started — agents shouldn't get stale empty chunks if
//     the DB was never reachable).
func wireDBTier2(ctx context.Context, logger *kenmcp.Logger, cache *kenmcp.Cache, defaultRepo string, extras *dbExtras, dbc DBConfig) (*mcpdb.Refresher, func()) {
	dsn := dbc.DSN
	if dsn == "" {
		return nil, nil
	}
	sampleRows, reindex, startupTimeout := dbc.SampleRows, dbc.ReindexInterval, dbc.StartupTimeout
	includeSchemas, excludeSchemas := dbc.IncludeSchemas, dbc.ExcludeSchemas

	if defaultRepo == "" {
		logger.Logf(kenmcp.LogWarn,
			"KEN_DB_DSN set but KEN_MCP_DEFAULT_REPO is empty — Tier 2 (DB indexing) needs "+
				"a default repo to attach DB chunks to; disabling Tier 2")
		return nil, nil
	}
	if strings.HasPrefix(defaultRepo, "http://") || strings.HasPrefix(defaultRepo, "https://") {
		logger.Logf(kenmcp.LogWarn,
			"KEN_DB_DSN set but KEN_MCP_DEFAULT_REPO=%q is an http(s) URL — Tier 2 only "+
				"attaches to local-path repos (URL repos would require shelling out to git "+
				"during startup); disabling Tier 2", defaultRepo)
		return nil, nil
	}

	// Pre-warm the default repo's WatchedIndex so its first build is paid
	// here, not on the agent's first search. onExtras below re-resolves it
	// through the cache on each refresh (audit db/mcp §1) rather than
	// capturing this pointer, so an LRU eviction self-heals.
	if _, err := cache.Get(ctx, defaultRepo); err != nil {
		logger.Logf(kenmcp.LogWarn, "Tier 2: cannot pre-build default repo %q: %v — disabling Tier 2", defaultRepo, err)
		return nil, nil
	}

	enableListen := dbc.EnableListen
	if enableListen {
		logger.Logf(kenmcp.LogInfo, "Tier 2: KEN_DB_LISTEN=1 (Postgres LISTEN/NOTIFY)")
	}
	logger.Logf(kenmcp.LogInfo, "Tier 2: introspecting %s (sample_rows=%d reindex=%s)",
		redactDSN(dsn), sampleRows, durOrOff(reindex))

	// v0.8.0 Part 3 addendum (ADR-020): use mcp/db's public Refresher
	// type so cmd/ken-mcp and SDK-author mcp.Run paths go through one
	// integration shape (mcp.DBIntegration). The Refresher's Start
	// method runs SetupTier2 internally; we supply the cmd/ken-mcp
	// onExtras callback that composes WatchedIndex.SetExtraChunks
	// with our preferred log line.
	refresher, err := mcpdb.Setup(ctx, mcpdb.Config{
		DSN:             dsn,
		SampleRows:      sampleRows,
		ReindexInterval: reindex,
		StartupTimeout:  startupTimeout,
		EnableListen:    enableListen,
		// v0.7.2: schema filtering (Postgres + MySQL; ignored by SQLite).
		IncludeSchemas: includeSchemas,
		ExcludeSchemas: excludeSchemas,
		LogWriter:      os.Stderr,
	})
	if err != nil {
		logger.Logf(kenmcp.LogWarn, "Tier 2: mcpdb.Setup failed: %v — disabling Tier 2", err)
		return nil, nil
	}
	if refresher == nil {
		// Empty DSN (shouldn't reach here — we returned earlier on
		// dsn=="" — but defense-in-depth for a future config-level
		// disable path).
		return nil, nil
	}

	onExtras := func(chunks []chunk.Chunk) {
		// Publish to the shared holder FIRST so that if the re-resolve
		// below has to rebuild an evicted default repo, the Builder sees
		// these chunks and applies them (audit db/mcp §1). Then apply to
		// the currently-cached index: cache.Get returns it cheaply when
		// present, or rebuilds+recovers it when it was evicted.
		extras.store(chunks)
		if wix, err := cache.Get(ctx, defaultRepo); err == nil {
			wix.SetExtraChunks(chunks)
		} else {
			logger.Logf(kenmcp.LogWarn, "Tier 2: could not resolve default repo %q to apply DB chunks: %v", defaultRepo, err)
		}
		logger.Logf(kenmcp.LogInfo, "Tier 2: indexed %d DB chunks into %q", len(chunks), defaultRepo)
	}
	cleanup, err := refresher.Start(ctx, onExtras)
	if err != nil {
		logger.Logf(kenmcp.LogWarn, "Tier 2: Refresher.Start failed: %v — disabling Tier 2", err)
		return nil, nil
	}

	// SIGHUP wiring stays in cmd/ken-mcp — CLI concern. mcpdb.Refresher
	// exposes Refresh (blocking variant) specifically for this path.
	watchSIGHUP(ctx, func() {
		logger.Logf(kenmcp.LogInfo, "Tier 2: SIGHUP received; refreshing DB chunks")
		if err := refresher.Refresh(ctx); err != nil {
			logger.Logf(kenmcp.LogWarn, "Tier 2: SIGHUP-driven refresh failed: %v", err)
		}
	})
	return refresher, cleanup
}

// redactDSN returns a DSN with the userinfo (and therefore the password)
// stripped, suitable for logging.
//
// Three accepted DSN shapes (matching what `envDSN` lets through):
//
//  1. URL form with scheme + userinfo:
//     "postgres://alice:s3cret@h/db" → "postgres://h/db"
//     "postgres://h/db?user=u&password=s3cret" → "postgres://h/db?password=REDACTED&user=u"
//     "mysql://alice:s3cret@tcp(h:3306)/db" → "mysql://tcp(h:3306)/db"
//  2. Native go-sql-driver/mysql form (no scheme):
//     "alice:s3cret@tcp(h:3306)/db" → "tcp(h:3306)/db"
//     "alice:s3cret@unix(/sock)/db" → "unix(/sock)/db"
//  3. SQLite (no userinfo to redact):
//     "sqlite:///path.db" → "sqlite:///path.db" (unchanged)
//
// M1 fix: the native MySQL form has no `://` so `url.Parse` interpreted
// it as a scheme-less URL with `Opaque="pass@tcp(...)/db"` and `u.User`
// nil — clearing `u.User` did nothing and the password survived in the
// startup log. The form is detected here explicitly: any input that
// (a) contains '@' AND (b) doesn't contain `://` is treated as a native
// driver DSN whose userinfo prefix gets stripped.
//
// On URL-parse failure for the scheme'd case, returns "<redacted>"
// rather than risking the original.
func redactDSN(dsn string) string {
	// Native driver DSN (no scheme): strip the userinfo. go-sql-driver's
	// grammar is `[user[:password]@][net[(addr)]]/dbname[?params]` and it
	// splits on the LAST '@' before the last '/' (so '@', ':' and '/' are all
	// legal inside the password). Cutting on the FIRST '@' (audit db/mcp #2)
	// leaked the password tail for a DSN like `svc:p@ss@tcp(h)/db`. Mirror the
	// driver: last '@' before the last '/'.
	if !strings.Contains(dsn, "://") {
		lastSlash := strings.LastIndex(dsn, "/")
		if lastSlash < 0 {
			lastSlash = len(dsn)
		}
		if i := strings.LastIndex(dsn[:lastSlash], "@"); i >= 0 {
			return dsn[i+1:]
		}
		return dsn // no userinfo to redact
	}
	u, err := url.Parse(dsn)
	if err != nil {
		return "<redacted>"
	}
	u.User = nil
	// pgx also takes the password as a query parameter (password=,
	// sslpassword=); blank the value of any parameter named like one.
	if q := u.Query(); len(q) > 0 {
		redacted := false
		for k := range q {
			if strings.Contains(strings.ToLower(k), "pass") {
				q.Set(k, "REDACTED")
				redacted = true
			}
		}
		if redacted {
			u.RawQuery = q.Encode()
		}
	}
	return u.String()
}

// withModelDirs tells the MCP server which model directories this process
// loads from, so its status tool reports on those rather than on the CLI's
// KEN_MODEL_DIR / KEN_RERANK_MODEL_DIR.
func withModelDirs(srvCfg *kenmcp.Config, cfg Config) {
	srvCfg.EmbedModelDir = cfg.ModelDir
	srvCfg.RerankModelDir = cfg.RerankModelDir
}

// redactURLUserinfo returns a clone URL with any userinfo (user:token@)
// replaced by "REDACTED@", for the log.
func redactURLUserinfo(s string) string {
	u, err := url.Parse(s)
	if err != nil || u.User == nil {
		return s
	}
	u.User = nil
	return strings.Replace(u.String(), "://", "://REDACTED@", 1)
}

// durOrOff renders a Go duration for log output, but renders the zero
// value as "off" so operators see "reindex=off" rather than
// "reindex=0s" in the startup line.
func durOrOff(d time.Duration) string {
	if d <= 0 {
		return "off"
	}
	return d.String()
}

// forcedExitCode is the shell convention for death by signal: 128 + the signal
// number (SIGINT → 130, SIGTERM → 143). Falls back to 1 for a non-POSIX signal.
func forcedExitCode(s os.Signal) int {
	if sig, ok := s.(syscall.Signal); ok {
		return 128 + int(sig)
	}
	return 1
}
