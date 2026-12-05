package mcp

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// MaxRecentlyChangedCommits is the upper bound on the N argument.
// Higher values blow up the response payload without surfacing more
// useful "what's hot" signal — most agents are looking at the top
// 5-20 commits to understand recent activity.
const MaxRecentlyChangedCommits = 100

// DefaultRecentlyChangedCommits is N when the agent doesn't pass one.
const DefaultRecentlyChangedCommits = 10

// handleRecentlyChanged implements the `recently_changed` MCP tool.
// Opens the repo at the resolved path (or the repository containing it,
// including a linked worktree) via go-git, walks
// HEAD's history N commits back, and formats each commit + its
// file changes as markdown.
//
// Path filter: when args.Path is non-empty, commits whose file
// changes do NOT include a path starting with that prefix are
// dropped from the output. The N count is the number of commits
// CONSIDERED, not the number of commits returned post-filter — so
// "show me the last 50 commits that touched src/api" needs the
// agent to pass a generous N.
func handleRecentlyChanged(ctx context.Context, cfg *Config, args RecentlyChangedArgs) (*sdk.CallToolResult, any, error) {
	source, err := resolveRepo(cfg, args.Repo)
	if err != nil {
		return errorResult(args.Output, err.Error()), nil, nil
	}
	// gitDir is the working tree recently_changed reads. For a local-path repo
	// that's `source`; for a URL repo it's the temp clone dir the cache already
	// materialized — reached via the cache (WatchedIndex.Root()), NOT by
	// recomputing the clone path. Note the shallow-clone caveat: ken clones URL
	// repos depth-1, so their git history is typically just the tip commit.
	gitDir := source
	shallowNote := ""
	if strings.HasPrefix(source, "http://") || strings.HasPrefix(source, "https://") {
		if cfg.Cache == nil {
			return errorResult(args.Output,
				"recently_changed: this server can't resolve URL repos (no cache); clone the repo locally and pass its path.",
			), nil, nil
		}
		bundle, berr := cfg.Cache.GetBundle(ctx, source)
		if berr != nil {
			return errorResult(args.Output, fmt.Sprintf(
				"recently_changed: failed to prepare %s: %v", redactURLUserinfo(source), berr)), nil, nil
		}
		gitDir = bundle.workspace().Root()
		shallowNote = "_Note: URL repos are indexed from a shallow (depth-1) clone, so git history here is limited to the most recent commit(s). Clone the repo locally and pass its path for full history._"
	}
	if st, err := os.Stat(gitDir); err != nil || !st.IsDir() {
		return errorResult(args.Output, fmt.Sprintf(
			"recently_changed: %q is not a directory. Pass a local path containing a git working tree.",
			redactURLUserinfo(source))), nil, nil
	}

	n := args.N
	if n <= 0 {
		n = DefaultRecentlyChangedCommits
	}
	if n > MaxRecentlyChangedCommits {
		n = MaxRecentlyChangedCommits
	}

	// DetectDotGit: a subdirectory of a repository is a repository too (ken
	// indexes and searches one fine). EnableDotGitCommonDir: a linked
	// worktree's .git names a directory holding only HEAD; refs and objects
	// are in the main repository's common dir.
	repo, err := git.PlainOpenWithOptions(gitDir, &git.PlainOpenOptions{DetectDotGit: true, EnableDotGitCommonDir: true})
	if err != nil {
		return errorResult(args.Output, fmt.Sprintf(
			"recently_changed: %q is not a git repository: %v. Pass a directory that "+
				"contains a .git folder (or a worktree of one).",
			redactURLUserinfo(source), err)), nil, nil
	}
	// Commits name files from the repository root; when the repo argument is
	// a subdirectory, report (and filter) paths relative to it, like every
	// other tool does.
	subdir := repoSubdir(repo, gitDir)
	head, err := repo.Head()
	if err != nil {
		return errorResult(args.Output, fmt.Sprintf("recently_changed: cannot resolve HEAD: %v", err)), nil, nil
	}
	iter, err := repo.Log(&git.LogOptions{From: head.Hash()})
	if err != nil {
		return errorResult(args.Output, fmt.Sprintf("recently_changed: cannot iterate log: %v", err)), nil, nil
	}
	defer iter.Close()

	pathFilter := strings.TrimSpace(args.Path)

	type commitRow struct {
		Hash         plumbing.Hash
		ShortHash    string
		AuthorName   string
		AuthorEmail  string
		When         time.Time
		Subject      string
		ChangedFiles []string // sorted; filtered by Path if set
	}
	var rows []commitRow

	now := time.Now()
	considered := 0
	for considered < n {
		if ctx.Err() != nil {
			// Client cancelled / timed out — stop walking history and
			// return what we have. Tree-diffing more commits would just
			// burn CPU on an abandoned request (audit §5).
			break
		}
		c, err := iter.Next()
		if err != nil {
			break
		}
		considered++
		files, ferr := commitChangedFiles(ctx, c)
		if ferr != nil {
			continue
		}
		if subdir != "" {
			files = withinSubdir(files, subdir)
		}
		if pathFilter != "" {
			files = filterByPrefix(files, pathFilter)
		}
		if (pathFilter != "" || subdir != "") && len(files) == 0 {
			continue
		}
		rows = append(rows, commitRow{
			Hash:         c.Hash,
			ShortHash:    c.Hash.String()[:12],
			AuthorName:   c.Author.Name,
			AuthorEmail:  c.Author.Email,
			When:         c.Author.When,
			Subject:      firstLine(c.Message),
			ChangedFiles: files,
		})
	}

	// Structured response (json output mode) — built from the same rows
	// the markdown render uses, so the two formats can't drift.
	resp := &RecentlyChangedResponse{
		PathPrefix: pathFilter,
		Considered: considered,
		Commits:    make([]RecentlyChangedCommit, 0, len(rows)),
		Note:       strings.Trim(shallowNote, "_"),
	}
	for _, r := range rows {
		resp.Commits = append(resp.Commits, RecentlyChangedCommit{
			Hash:         r.Hash.String(),
			ShortHash:    r.ShortHash,
			Subject:      r.Subject,
			AuthorName:   r.AuthorName,
			AuthorEmail:  r.AuthorEmail,
			When:         r.When.Format(time.RFC3339),
			ChangedFiles: r.ChangedFiles,
		})
	}

	if len(rows) == 0 {
		msg := fmt.Sprintf(
			"No commits found in the last %d (empty repo or detached HEAD with no history).",
			considered)
		if pathFilter != "" {
			msg = fmt.Sprintf(
				"No commits in the last %d touched %q. Try a larger n or a less-specific path.",
				considered, pathFilter)
		}
		if pathFilter == "" && subdir != "" {
			msg = fmt.Sprintf(
				"No commits in the last %d touched this directory (%s in its repository). Try a larger n.",
				considered, subdir)
		}
		if shallowNote != "" {
			msg = shallowNote + "\n\n" + msg
		}
		return dispatchOutput(args.Output, resp, msg)
	}

	var b strings.Builder
	suffix := ""
	if pathFilter != "" {
		suffix = fmt.Sprintf(" touching %q (of %d considered)", pathFilter, considered)
	}
	fmt.Fprintf(&b, "# Recent commits (%d shown%s)\n\n", len(rows), suffix)
	if shallowNote != "" {
		fmt.Fprintf(&b, "%s\n\n", shallowNote)
	}
	for i, r := range rows {
		fmt.Fprintf(&b, "## %d. `%s` — %s\n", i+1, r.ShortHash, r.Subject)
		fmt.Fprintf(&b, "_%s, %s_\n\n", r.AuthorName, relativeTime(now, r.When))
		if len(r.ChangedFiles) > 0 {
			fmt.Fprintln(&b, "Changed files:")
			for _, f := range r.ChangedFiles {
				fmt.Fprintf(&b, "- `%s`\n", f)
			}
		}
		fmt.Fprintln(&b)
	}
	return dispatchOutput(args.Output, resp, strings.TrimRight(b.String(), "\n"))
}

// commitChangedFiles returns the set of paths a commit touched
// compared to its first parent. For root commits (no parent) we
// return all files in the tree — that's "this commit added
// everything" which is the right read for the first commit in a
// repo.
//
// Renames are reported under the new name only; deletes are
// reported under the now-gone name. Both shapes are useful for
// "what changed" — we keep them, dedupe, and sort.
//
// The non-root path uses a tree-level diff (object.DiffTreeWithOptions)
// rather than Commit.Stats()/parent.Patch(c): we only need the changed
// NAMES, and Stats()/Patch materialize + diff every blob's text — tens
// of seconds and hundreds of MB on a commit that bumps a lockfile or
// vendored tree (audit §5). The tree diff compares object hashes and
// honors ctx cancellation.
func commitChangedFiles(ctx context.Context, c *object.Commit) ([]string, error) {
	parent, err := c.Parent(0)
	if err != nil {
		// Root commit — list every file in the tree.
		tree, terr := c.Tree()
		if terr != nil {
			return nil, terr
		}
		var paths []string
		_ = tree.Files().ForEach(func(f *object.File) error {
			paths = append(paths, f.Name)
			return nil
		})
		sort.Strings(paths)
		return paths, nil
	}
	parentTree, err := parent.Tree()
	if err != nil {
		return nil, err
	}
	commitTree, err := c.Tree()
	if err != nil {
		return nil, err
	}
	changes, err := object.DiffTreeWithOptions(ctx, parentTree, commitTree, object.DefaultDiffTreeOptions)
	if err != nil {
		return nil, err
	}
	seen := map[string]struct{}{}
	for _, ch := range changes {
		// To.Name is the post-change path (add/modify/rename target);
		// From.Name covers deletes where To is empty. Empty for the
		// absent side of an add/delete.
		if ch.To.Name != "" {
			seen[ch.To.Name] = struct{}{}
		} else if ch.From.Name != "" {
			seen[ch.From.Name] = struct{}{}
		}
	}
	paths := make([]string, 0, len(seen))
	for p := range seen {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	return paths, nil
}

// repoSubdir is dir's slash-separated path below the root of repo's working
// tree, or "" when dir is that root (or the root can't be determined).
func repoSubdir(repo *git.Repository, dir string) string {
	wt, err := repo.Worktree()
	if err != nil {
		return ""
	}
	root, err1 := filepath.EvalSymlinks(wt.Filesystem.Root())
	abs, err2 := filepath.Abs(dir)
	if err1 != nil || err2 != nil {
		return ""
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		abs = real
	}
	rel, err := filepath.Rel(root, abs)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return ""
	}
	return filepath.ToSlash(rel)
}

// withinSubdir keeps the repository-root-relative paths under subdir and
// returns them relative to subdir.
func withinSubdir(paths []string, subdir string) []string {
	prefix := subdir + "/"
	out := paths[:0]
	for _, p := range paths {
		if rest, ok := strings.CutPrefix(p, prefix); ok {
			out = append(out, rest)
		}
	}
	return out
}

func filterByPrefix(paths []string, prefix string) []string {
	out := paths[:0]
	for _, p := range paths {
		if strings.HasPrefix(p, prefix) {
			out = append(out, p)
		}
	}
	return out
}

func firstLine(msg string) string {
	if before, _, ok := strings.Cut(msg, "\n"); ok {
		return strings.TrimSpace(before)
	}
	return strings.TrimSpace(msg)
}

// relativeTime formats `then` relative to `now` in human terms:
// "12s ago", "3m ago", "5h ago", "2d ago", "3w ago", "2mo ago",
// "1y ago". Beyond a year we fall back to the calendar date so the
// output stays useful for old commits.
func relativeTime(now, then time.Time) string {
	d := now.Sub(then)
	if d < 0 {
		return then.Format("2006-01-02")
	}
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds ago", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	case d < 7*24*time.Hour:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	case d < 30*24*time.Hour:
		return fmt.Sprintf("%dw ago", int(d.Hours()/(24*7)))
	case d < 365*24*time.Hour:
		return fmt.Sprintf("%dmo ago", int(d.Hours()/(24*30)))
	default:
		years := d.Hours() / (24 * 365)
		if years < 2 {
			return then.Format("2006-01-02")
		}
		return fmt.Sprintf("%dy ago", int(years))
	}
}
