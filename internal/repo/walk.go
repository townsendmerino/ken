// Package repo acquires source files for indexing. Stage 1 implements a
// gitignore-respecting filesystem walk; the git-clone-and-cache path
// (clone.go) lands later.
//
// Scope note: this is a deliberately small gitignore matcher covering the
// common subset (comments, negation, anchored "/", dir-only "/" suffix,
// "*"/"?"/"**" globs, basename-at-any-depth). Nested `.gitignore` files
// are honored as of v0.5.0 (ADR-015) via a per-directory scope stack on
// top of this same engine. Full pathspec parity (rare edge cases inside
// the rule engine itself) is a documented future option to swap in
// github.com/sabhiram/go-gitignore; see docs/DESIGN.md §1.
package repo

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	gopath "path"
	"path/filepath"
	"strings"
)

// DefaultMaxFiles is the admission ceiling on indexable file COUNT — a
// backstop against a hostile or pathological repo (e.g. millions of tiny
// files) OOMing the process downstream, where every file becomes chunks +
// a live FileStruct. The per-file size cap and minified skip bound
// individual files; this bounds the aggregate. Generous enough never to
// fire on a real repo (the Linux kernel is ~80k files); hardened
// deployments lower it via KEN_MAX_FILES (0 = unlimited). WalkFS errors
// rather than silently truncating (a truncated index reads as complete).
const DefaultMaxFiles = 1_000_000

// ErrTooManyFiles is returned by WalkFS when the indexable file count
// exceeds the admission cap (KEN_MAX_FILES). errors.Is-checkable.
var ErrTooManyFiles = errors.New("repo: indexable file count exceeds the KEN_MAX_FILES admission cap (raise it to index this repo)")

// DefaultMaxFileBytes skips files larger than this (vendored blobs, data
// dumps, binaries) — they hurt code-search quality and bloat the index. 2 MiB
// comfortably holds any hand-written source file. Override with the
// KEN_MAX_FILE_BYTES env (byte count or 1MiB/512KiB-style suffix).
const DefaultMaxFileBytes = 2 << 20

const (
	// sniffBytes is the head read to classify a file as binary (NUL sniff)
	// and/or minified (average line length) in one pass. 32 KiB (vs git's
	// 8 KiB NUL window) so a bundle that leads with a short-lined license
	// banner and then a single multi-MB line is still caught (code review
	// §4) — the giant line lands within this window for any realistic
	// banner. A file whose one giant line starts past 32 KiB still evades,
	// but the per-file size cap bounds that blast radius.
	sniffBytes = 32 << 10

	// DefaultMaxAvgLineBytes: a file whose sampled head averages more than
	// this many bytes per line is treated as minified/generated (built
	// JS/CSS bundles, single-line JSON) and skipped — pathological for
	// chunking, BM25 postings, and embedding count. Hand-written source
	// averages ~30–40. Override/disable with KEN_MAX_AVG_LINE_BYTES (0 off).
	DefaultMaxAvgLineBytes = 1000

	// minMinifiedSample: don't judge minification on a head smaller than
	// this — a short single-line config file is legitimate.
	minMinifiedSample = 2048

	// generatedHeadBytes bounds how far into a file the generated-marker sniff
	// looks. Generated banners sit at the very top (often line 1, always within
	// the license header); bounding the scan keeps a stray "generated" mention
	// deep in real source from tripping the opt-in KEN_SKIP_GENERATED filter.
	generatedHeadBytes = 2048
)

// Options configures a walk.
//
// Root is consumed by the deprecated Walk wrapper and by NewMatcher to
// construct an os.DirFS; WalkFS ignores it (the fs.FS already encodes the
// root). The limits apply to every entry point.
//
// This package does not read the environment. The KEN_MAX_FILE_BYTES,
// KEN_MAX_AVG_LINE_BYTES, KEN_MAX_FILES and KEN_SKIP_GENERATED variables
// are read at the edge (internal/envcfg.WalkLimits) and arrive here as
// these fields. In each numeric field 0 means "use the default", so
// switching a limit off is a negative value.
type Options struct {
	Root string // used by Walk and NewMatcher; ignored by WalkFS

	// MaxFileBytes is the per-file size cap. 0 ⇒ DefaultMaxFileBytes.
	MaxFileBytes int64

	// MaxAvgLineBytes is the minified-file threshold: a file whose sampled
	// head averages more bytes per line is skipped. 0 ⇒
	// DefaultMaxAvgLineBytes; negative ⇒ the heuristic is off.
	MaxAvgLineBytes int

	// MaxFiles is the admission cap on indexable file count; a walk that
	// exceeds it fails. 0 ⇒ DefaultMaxFiles; negative ⇒ unlimited.
	MaxFiles int

	// SkipGenerated also skips files whose header carries a
	// machine-generated-code marker (see looksGenerated). Off by default:
	// some corpora want their generated surface searchable.
	SkipGenerated bool
}

// WalkFS returns repo-relative, slash-separated paths of indexable files
// from fsys, in deterministic lexical order. Directories named ".git"
// and anything matched by an applicable .gitignore are pruned; binary
// files and files over the size cap are skipped. Subdirectories below
// the root that contain their own .git entry (nested clones/submodules
// or linked git worktrees) are pruned as well.
//
// Nested `.gitignore` files are honored (ADR-015): rules in
// `subdir/.gitignore` are evaluated relative to `subdir/` and apply
// only to paths inside it. Outer scopes evaluate first; inner scopes
// can both add new ignores and re-include via `!pattern`. The union
// is evaluated last-match-wins.
//
// This is the canonical entry point as of v0.5.0. The deprecated Walk
// wraps WalkFS(os.DirFS(opts.Root), opts) for callers still using a
// concrete path.
func WalkFS(fsys fs.FS, opts Options) ([]string, error) {
	maxBytes := resolveMaxFileBytes(opts.MaxFileBytes)
	maxAvgLine := resolveMaxAvgLineBytes(opts.MaxAvgLineBytes)
	maxFiles := resolveMaxFiles(opts.MaxFiles)
	skipGenerated := opts.SkipGenerated
	rootHasGit, rootGitErr := hasNestedGitEntry(fsys, ".")
	if rootGitErr != nil {
		return nil, rootGitErr
	}

	// Active scope stack — outer-first, inner-last. Lazily extended
	// each time fs.WalkDir descends into a new directory; truncated on
	// the way back out via pruneScopes at each visit.
	//
	// pushScopes loads both ignore families for `dir`: .gitignore plus
	// the ken family (.kenignore / .sembleignore, ADR-038). Families are
	// evaluated independently by matchScopes, so a .kenignore never
	// re-includes a git-ignored path.
	var scopes []scopedGitignore
	pushScopes := func(dir string) {
		gitPath := ".gitignore"
		if dir != "" {
			gitPath = gopath.Join(dir, ".gitignore")
		}
		if gi := loadGitignoreFS(fsys, gitPath); len(gi.rules) > 0 {
			scopes = append(scopes, scopedGitignore{dir: dir, gi: gi, family: familyGit})
		}
		if gi := loadKenIgnoreFS(fsys, dir); len(gi.rules) > 0 {
			scopes = append(scopes, scopedGitignore{dir: dir, gi: gi, family: familyKen})
		}
	}
	pushScopes("")

	var files []string
	err := fs.WalkDir(fsys, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			// An entry deleted between its directory's read and its own stat
			// (an editor's swap file, a build temp) is simply gone: skip it
			// rather than fail the whole walk. Any other error still fails.
			if path != "." && errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if path == "." {
			return nil
		}
		// fs.WalkDir already hands back slash-separated paths relative
		// to the FS root, so no filepath.Rel / ToSlash dance is needed.
		scopes = pruneScopes(scopes, path)
		if d.IsDir() {
			// Prune .git (the upstream-VCS prune) and .ken (v0.8.3
			// pre-built-index directory — the file at
			// `<corpus>/.ken/index.bin` is loaded by mcp.Run as a
			// build-time artifact, not chunked into the corpus). Both
			// are convention-over-configuration: no env var, no opt-in.
			name := d.Name()
			if name == ".git" || name == ".ken" || matchScopes(scopes, path, true) {
				return fs.SkipDir
			}
			// A nested repository or linked worktree carries its own .git
			// directory or file. Skip the whole subtree so it does not
			// index a duplicate copy of the parent's sources. This check
			// is only for subdirectories; the root's .git is allowed.
			if rootHasGit {
				if nested, nerr := hasNestedGitEntry(fsys, path); nerr != nil {
					return nerr
				} else if nested {
					return fs.SkipDir
				}
			}
			// Push this directory's ignore files (if any) so its children
			// see them. Doing the load AFTER the prune-check above is
			// intentional: a directory's own ignore file never applies
			// to the directory itself, only to its contents.
			pushScopes(path)
			return nil
		}
		if !d.Type().IsRegular() || matchScopes(scopes, path, false) {
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil {
			if errors.Is(ierr, fs.ErrNotExist) {
				return nil // deleted since the directory was read
			}
			return ierr
		}
		if info.Size() > maxBytes {
			return nil
		}
		if binary, minified, generated := sniffFS(fsys, path, maxAvgLine, skipGenerated); binary || minified || generated {
			return nil
		}
		files = append(files, path)
		// Admission cap (code review §5): reject rather than let an
		// unbounded file list (and the chunks/FileStructs downstream) OOM
		// the process. Erroring here bounds memory at maxFiles entries.
		if maxFiles > 0 && len(files) > maxFiles {
			return ErrTooManyFiles
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return files, nil
}

// Walk is the real-filesystem entry point — a thin wrapper around
// WalkFS that resolves `opts.Root` to an `os.DirFS`. Use this when
// you already have a string path; use WalkFS directly when you have
// an `fs.FS` (e.g. an embedded `//go:embed` filesystem).
//
// 1.0-stable. The deprecation marker was dropped after the 1.0 audit
// confirmed both entry points are useful and stable. Keeping both
// is cheap (Walk is 1 line) and saves callers a `os.DirFS(...)`
// wrap at every invocation.
func Walk(opts Options) ([]string, error) {
	return WalkFS(os.DirFS(opts.Root), opts)
}

// hasNestedGitEntry reports whether dir contains a .git entry, either a
// directory (nested clone or submodule) or a file (linked worktree).
// A missing entry is not an error; other stat failures are returned so the
// walk does not silently index a subtree it could not inspect.
func hasNestedGitEntry(fsys fs.FS, dir string) (bool, error) {
	_, err := fs.Stat(fsys, gopath.Join(dir, ".git"))
	if err == nil {
		return true, nil
	}
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return false, err
}

// Matcher caches the per-root indexability rules (every .gitignore in
// the tree + size cap + binary heuristic) so a file watcher can re-ask
// "would Walk have included this path?" cheaply on each fsnotify event,
// without reloading + recompiling rules. v0.3 incremental indexing
// (internal/search/watch.go) holds one Matcher per WatchedIndex.
//
// Freshness caveat: NewMatcher walks the tree once at construction time
// to collect every .gitignore. `.gitignore` files added, modified, or
// removed AFTER construction are NOT reflected in subsequent
// ShouldIndex calls — a full re-index (restart `ken index`) is
// required. Tracked for a future release; the watch path is not the
// place to redo a tree walk on every event.
type Matcher struct {
	root            string
	rootHasGit      bool
	scopes          []scopedGitignore
	maxFileBytes    int64
	maxAvgLineBytes int
	skipGenerated   bool
}

// NewMatcher walks opts.Root once, collecting every .gitignore into a
// scope stack, and returns a reusable filter. Same defaults as
// Walk(opts). See ADR-015 for nested-gitignore semantics.
func NewMatcher(opts Options) *Matcher {
	rootHasGit := false
	if _, err := os.Stat(filepath.Join(opts.Root, ".git")); err == nil {
		rootHasGit = true
	}
	return &Matcher{
		root:            opts.Root,
		rootHasGit:      rootHasGit,
		scopes:          collectGitignores(os.DirFS(opts.Root)),
		maxFileBytes:    resolveMaxFileBytes(opts.MaxFileBytes),
		maxAvgLineBytes: resolveMaxAvgLineBytes(opts.MaxAvgLineBytes),
		skipGenerated:   opts.SkipGenerated,
	}
}

// MaxFileBytes is the size ceiling this matcher enforces (the resolved
// KEN_MAX_FILE_BYTES / DefaultMaxFileBytes). Exposed so the watch path can
// bound its own re-read defensively (audit search §15).
func (m *Matcher) MaxFileBytes() int64 {
	if m == nil {
		return DefaultMaxFileBytes
	}
	return m.maxFileBytes
}

// ShouldDescend reports whether the walker would descend INTO the directory
// relDir (slash-separated, relative to the matcher's root) - i.e. it isn't
// .git/.ken, isn't a nested git repository/worktree carrying its own .git
// entry, and isn't excluded by a directory-scoped ignore rule (or nested
// under one). The watcher uses this to skip watching + walking a newly
// created/moved-in directory that gitignore excludes (audit R9): without it,
// `npm install` creating ~30k node_modules/ subdirs each triggers a full
// recursive watch + WalkDir inline on the event loop, exhausting the inotify
// watch table. Empty / "." (the root) always descends.
// ancestorDirExcluded reports whether any ANCESTOR directory of p (slash-
// separated) is excluded by a directory-scoped rule (e.g. `node_modules/`
// excluding everything beneath it). Each ancestor is checked with isDir=true.
// The caller checks p itself separately — as a directory in ShouldDescend, as a
// file in ShouldIndex — so this handles only the shared ancestor-prune walk
// (WalkFS gets that for free via fs.SkipDir; the Matcher answers paths directly
// with no walk, so it synthesizes the same pruning here).
func (m *Matcher) ancestorDirExcluded(p string) bool {
	for i := strings.LastIndex(p, "/"); i > 0; i = strings.LastIndex(p[:i], "/") {
		if matchScopes(m.scopes, p[:i], true) {
			return true
		}
	}
	return false
}

// nestedGitAt reports whether the directory relDir (slash-separated,
// relative to the matcher's root) contains a .git entry (directory for a
// nested clone/submodule or file for a linked worktree).
func (m *Matcher) nestedGitAt(relDir string) bool {
	if !m.rootHasGit {
		return false
	}
	abs := filepath.Join(m.root, filepath.FromSlash(relDir))
	_, err := os.Stat(filepath.Join(abs, ".git"))
	return err == nil
}

// ancestorHasNestedGit reports whether any directory strictly below the
// root on the path to relPath contains a .git entry. The root's own .git
// is intentionally ignored.
func (m *Matcher) ancestorHasNestedGit(relPath string) bool {
	for i := strings.IndexByte(relPath, '/'); i >= 0; {
		if m.nestedGitAt(relPath[:i]) {
			return true
		}
		next := strings.IndexByte(relPath[i+1:], '/')
		if next < 0 {
			break
		}
		i += 1 + next
	}
	return false
}

func (m *Matcher) ShouldDescend(relDir string) bool {
	if m == nil {
		return false
	}
	if relDir == "" || relDir == "." {
		return true
	}
	if relDir == ".git" || strings.HasPrefix(relDir, ".git/") ||
		relDir == ".ken" || strings.HasPrefix(relDir, ".ken/") {
		return false
	}
	// The dir itself, plus every ancestor, checked as a directory: a
	// dir-scoped rule like `node_modules/` excludes the dir and its subtree.
	if matchScopes(m.scopes, relDir, true) || m.ancestorDirExcluded(relDir) {
		return false
	}
	// Nested git metadata (clones, submodules, linked worktrees) is pruned
	// just like the root .git directory, but only when the indexed root is
	// itself a git repository.
	if m.nestedGitAt(relDir) || m.ancestorHasNestedGit(relDir) {
		return false
	}
	return true
}

// ShouldIndex reports whether Walk would have included relPath
// (slash-separated, relative to the matcher's root). Mirrors Walk's
// rules: not under .git/ or below a nested git entry, not matched by any
// applicable .gitignore scope, regular file, not binary, within the size cap.
// A missing file (deleted since the event fired) returns false - the watcher
// treats those as "remove from index" via the event op, not via this
// check.
//
// Returns false (don't index) for any error; the watcher's filter is
// fail-closed so a stat error doesn't accidentally trigger a reindex.
func (m *Matcher) ShouldIndex(relPath string) bool {
	if m == nil {
		return false
	}
	// .git directory check matches Walk's directory-level prune.
	// .ken matches the v0.8.3 pre-built-index directory prune (mirrors
	// WalkFS); operators with a literal `.ken/` directory of indexable
	// content lose those files. Documented as a convention.
	if relPath == ".git" || strings.HasPrefix(relPath, ".git/") ||
		relPath == ".ken" || strings.HasPrefix(relPath, ".ken/") {
		return false
	}
	// Dir-prune simulation: a dir-only rule like `node_modules/` must exclude
	// files INSIDE that directory (see ancestorDirExcluded).
	if m.ancestorDirExcluded(relPath) {
		return false
	}
	// Then check the file itself (e.g. `*.log` non-dir rules).
	if matchScopes(m.scopes, relPath, false) {
		return false
	}
	// Files below a nested clone/submodule or linked worktree are pruned
	// by WalkFS when the root is a git repository, and must not be indexed
	// by the watcher either.
	if m.ancestorHasNestedGit(relPath) {
		return false
	}
	abs := filepath.Join(m.root, filepath.FromSlash(relPath))
	// M6 (code review §3): Lstat, not Stat. WalkFS rejects symlinks via the
	// ReadDir entry's ModeSymlink type; ShouldIndex must match it. os.Stat
	// follows the link and reports the TARGET's mode, so a symlink → regular
	// file (e.g. `secret.go -> ../../../etc/passwd` added mid-watch, firing
	// an fsnotify Create) would pass IsRegular and get its out-of-root target
	// contents indexed. Lstat reports the link itself (ModeSymlink), so it's
	// rejected here — before sniffOS (which os.Opens and would follow it).
	info, err := os.Lstat(abs)
	if err != nil {
		return false
	}
	if !info.Mode().IsRegular() {
		return false
	}
	// Lstat checks only the last component; the OS follows a symlink in any
	// directory above it. WalkFS never descends a symlinked directory, so a
	// path reached through one (Refresh given "ext/x" where ext -> /etc, or a
	// watched dir swapped for a link) is outside what the walk would index,
	// and its target may be outside the root. Every ancestor must be a real
	// directory.
	if !m.ancestorsAreDirs(relPath) {
		return false
	}
	if info.Size() > m.maxFileBytes {
		return false
	}
	if binary, minified, generated := sniffOS(abs, m.maxAvgLineBytes, m.skipGenerated); binary || minified || generated {
		return false
	}
	return true
}

// ancestorsAreDirs reports whether every directory above relPath (slash-
// separated, relative to the root) is a real directory, not a symlink. One
// Lstat per path component; only the per-path gate (ShouldIndex) pays it,
// never WalkFS.
func (m *Matcher) ancestorsAreDirs(relPath string) bool {
	for i := strings.IndexByte(relPath, '/'); i >= 0; {
		info, err := os.Lstat(filepath.Join(m.root, filepath.FromSlash(relPath[:i])))
		if err != nil || !info.IsDir() {
			return false
		}
		next := strings.IndexByte(relPath[i+1:], '/')
		if next < 0 {
			break
		}
		i += 1 + next
	}
	return true
}

// resolveMaxFileBytes picks the per-file size cap: optsMax if positive,
// else DefaultMaxFileBytes.
func resolveMaxFileBytes(optsMax int64) int64 {
	if optsMax > 0 {
		return optsMax
	}
	return DefaultMaxFileBytes
}

// resolveMaxAvgLineBytes maps Options.MaxAvgLineBytes to the walker's
// threshold, where 0 means "heuristic off": 0 ⇒ DefaultMaxAvgLineBytes,
// negative ⇒ 0.
func resolveMaxAvgLineBytes(opt int) int {
	switch {
	case opt > 0:
		return opt
	case opt < 0:
		return 0
	}
	return DefaultMaxAvgLineBytes
}

// resolveMaxFiles maps Options.MaxFiles to the walker's cap, where 0 means
// "unlimited": 0 ⇒ DefaultMaxFiles, negative ⇒ 0.
func resolveMaxFiles(opt int) int {
	switch {
	case opt > 0:
		return opt
	case opt < 0:
		return 0
	}
	return DefaultMaxFiles
}

// looksGenerated reports whether a sampled file head carries a machine-
// generated-code marker: the tool-agnostic `@generated` tag, or a "Code
// generated … DO NOT EDIT" banner (Go's convention, also emitted by protoc,
// stringer, mockgen, client-go, and many others). Conservative on purpose — it
// requires the "do not edit" anchor to co-occur with a generated-by phrase, so
// a hand-written file that merely says "DO NOT EDIT below this line" is not
// flagged. Only the top generatedHeadBytes are scanned.
func looksGenerated(sample []byte) bool {
	head := sample
	if len(head) > generatedHeadBytes {
		head = head[:generatedHeadBytes]
	}
	// @generated is a standalone, tool-agnostic marker (Buck/Bazel, protoc,
	// many codegen tools) — strong enough on its own.
	if bytes.Contains(head, []byte("@generated")) {
		return true
	}
	lower := bytes.ToLower(head)
	if !bytes.Contains(lower, []byte("do not edit")) {
		return false
	}
	return bytes.Contains(lower, []byte("code generated")) ||
		bytes.Contains(lower, []byte("generated by")) ||
		bytes.Contains(lower, []byte("autogenerated")) ||
		bytes.Contains(lower, []byte("auto-generated")) ||
		bytes.Contains(lower, []byte("generated file"))
}

// looksMinified reports whether a sampled file head reads as minified /
// generated — its average line length exceeds maxAvgLine. maxAvgLine <= 0
// disables the check; samples below minMinifiedSample are never flagged
// (too little signal, and short single-line files are legitimate).
func looksMinified(sample []byte, maxAvgLine int) bool {
	if maxAvgLine <= 0 || len(sample) < minMinifiedSample {
		return false
	}
	newlines := bytes.Count(sample, []byte{'\n'})
	avg := len(sample) / (newlines + 1)
	return avg > maxAvgLine
}

// sniffOS reads the first sniffBytes of a real file once and classifies it:
// binary (NUL byte, git's heuristic), minified (looksMinified), and — when
// skipGenerated is on — generated (looksGenerated). An unreadable file is
// reported binary so it isn't indexed. Real-FS variant for Matcher.ShouldIndex.
func sniffOS(path string, maxAvgLine int, skipGenerated bool) (binary, minified, generated bool) {
	f, err := os.Open(path)
	if err != nil {
		return true, false, false // unreadable ⇒ don't index
	}
	defer f.Close()
	var buf [sniffBytes]byte
	n, _ := f.Read(buf[:])
	b := buf[:n]
	if bytes.IndexByte(b, 0) >= 0 {
		return true, false, false
	}
	return false, looksMinified(b, maxAvgLine), skipGenerated && looksGenerated(b)
}

// sniffFS is the fs.FS variant of sniffOS, used by WalkFS. skipGenerated gates
// the (opt-in) generated-header check; the binary + minified checks always run.
func sniffFS(fsys fs.FS, path string, maxAvgLine int, skipGenerated bool) (binary, minified, generated bool) {
	f, err := fsys.Open(path)
	if err != nil {
		return true, false, false
	}
	defer f.Close()
	var buf [sniffBytes]byte
	n, _ := f.Read(buf[:])
	b := buf[:n]
	if bytes.IndexByte(b, 0) >= 0 {
		return true, false, false
	}
	return false, looksMinified(b, maxAvgLine), skipGenerated && looksGenerated(b)
}
