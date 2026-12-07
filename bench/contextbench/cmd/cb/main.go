//go:build bench

package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/townsendmerino/aikit/chunk/treesitter/v2"
	"github.com/townsendmerino/aikit/v2/chunk"
	"github.com/townsendmerino/ken/bench/contextbench"
	"github.com/townsendmerino/ken/bench/internal/benchenv"
	"github.com/townsendmerino/ken/internal/structural"
)

func defaultPath(sub ...string) string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	parts := append([]string{home}, sub...)
	return filepath.Join(parts...)
}

func main() {
	defaultTasks := defaultPath("tack-runs", "cb0", "ContextBench", "Context-Bench", "data", "full.parquet")
	defaultCache := defaultPath("tack-runs", "cb0", "repo_cache")
	defaultPython := defaultPath("tack-runs", "cb0", "venv-cb", "bin", "python")
	defaultCBDir := defaultPath("tack-runs", "cb0", "ContextBench", "Context-Bench")

	tasksPath := flag.String("tasks", defaultTasks, "Path to tasks parquet or jsonl file")
	sliceName := flag.String("slice", "pilot5", "Slice name: pilot5, S53, Lite, L100, or specific instance_id")
	armsFlag := flag.String("arms", "G,B,K,KT", "Comma-separated list of arms to run (G, B, K, KT, L1, L2)")
	budgetsFlag := flag.String("budgets", "2048,8192,16384", "Comma-separated token budgets")
	repoCache := flag.String("cache", defaultCache, "Path to shared repo_cache directory")
	pythonBin := flag.String("python", defaultPython, "Path to Python interpreter in evaluator venv")
	cbDir := flag.String("cb-dir", defaultCBDir, "Path to ContextBench repo for PYTHONPATH")
	goldPath := flag.String("gold", defaultTasks, "Path to gold parquet/json file for evaluate.py")
	outPath := flag.String("out", "", "Path to write scored JSONL results (optional)")
	runEval := flag.Bool("eval", true, "Run external evaluate.py for official metrics")
	leannRunner := flag.String("leann-runner", "", "Path to external LEANN runner script for L1/L2")
	modelDir := flag.String("model-dir", "", "Path to Model2Vec model directory (defaults to ~/.ken/model)")
	resume := flag.Bool("resume", false, "Run task by task, appending each task's records to -out and skipping tasks already complete there")
	evalCheckout := flag.Bool("evaluator-checkout", false, "With -resume: check each task out through the evaluator's own checkout first (fills the cache), and remove the worktree after")
	errPath := flag.String("errors", "", "With -resume: JSONL file for failed tasks (default <out>.errors.jsonl)")
	tsTimeoutMs := flag.Int("ts-timeout-ms", -1, "Re-register the treesitter chunker with this per-parse timeout in ms (0 = none); -1 keeps aikit's default (1 s)")
	rankedDir := flag.String("save-ranked", "", "Directory for each (task, arm)'s full ranked list before packing, with token counts (no text)")
	hitsDir := flag.String("save-hits", "", "Directory for each (task, arm, budget)'s packed hits as JSONL (no text)")
	breakdown := flag.Bool("breakdown", false, "Also print per-language, per-source and per-repository tables at 8,192 tokens")
	var provExtra kvFlag
	flag.Var(&provExtra, "prov", "key=value recorded in every result's provenance block (repeatable)")

	flag.Parse()

	fmt.Printf("ContextBench CB1 Benchmark Runner\n")
	fmt.Printf("Tasks:   %s (slice=%s)\n", *tasksPath, *sliceName)
	fmt.Printf("Cache:   %s\n", *repoCache)
	fmt.Printf("Python:  %s\n", *pythonBin)
	fmt.Printf("CB-Dir:  %s\n", *cbDir)

	// Parse budgets
	var budgets []int
	for bStr := range strings.SplitSeq(*budgetsFlag, ",") {
		bStr = strings.TrimSpace(bStr)
		if b, err := strconv.Atoi(bStr); err == nil && b > 0 {
			budgets = append(budgets, b)
		}
	}
	if len(budgets) == 0 {
		budgets = contextbench.DefaultBudgets
	}

	// Parse arms
	var arms []contextbench.Arm
	for aName := range strings.SplitSeq(*armsFlag, ",") {
		switch strings.ToUpper(strings.TrimSpace(aName)) {
		case "G":
			arms = append(arms, &contextbench.ArmGrep{})
		case "B":
			arms = append(arms, contextbench.NewArmB())
		case "K":
			arms = append(arms, contextbench.NewArmK())
		case "KT":
			arms = append(arms, contextbench.NewArmKT())
		case "BR":
			arms = append(arms, contextbench.NewArmBR())
		case "KA":
			arms = append(arms, contextbench.NewArmKA())
		case "KP":
			arms = append(arms, contextbench.NewArmKP())
		case "KBP":
			arms = append(arms, contextbench.NewArmKBP())
		case "KNS":
			arms = append(arms, contextbench.NewArmKNS())
		case "KS2":
			arms = append(arms, contextbench.NewArmKS2())
		case "KD8":
			arms = append(arms, contextbench.NewArmKD8())
		case "KNC":
			arms = append(arms, contextbench.NewArmKNC())
		case "L1":
			arms = append(arms, contextbench.NewArmLEANN("L1", *leannRunner, *pythonBin, "l1"))
		case "L2":
			arms = append(arms, contextbench.NewArmLEANN("L2", *leannRunner, *pythonBin, "l2"))
		default:
			fmt.Fprintf(os.Stderr, "Warning: unknown arm %q, skipping\n", aName)
		}
	}
	if len(arms) == 0 {
		fmt.Fprintf(os.Stderr, "Error: no valid arms specified\n")
		os.Exit(1)
	}

	// Load tasks
	tasks, err := contextbench.LoadTasks(*tasksPath, *sliceName, *pythonBin)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error loading tasks: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("Loaded %d tasks for slice %s\n", len(tasks), *sliceName)
	for i, t := range tasks {
		fmt.Printf("  [%d/%d] %s (%s, %s)\n", i+1, len(tasks), t.InstanceID, t.Repo, t.Language)
	}

	cfg := contextbench.RunnerConfig{
		RepoCache:       *repoCache,
		GoldPath:        *goldPath,
		PythonBin:       *pythonBin,
		ContextBenchDir: *cbDir,
		ModelDir:        *modelDir,
		Budgets:         budgets,
		Arms:            arms,
		Evaluate:        *runEval,
		ProvenanceExtra: provExtra,
		HitsDir:         *hitsDir,
		RankedDir:       *rankedDir,
	}
	if *rankedDir != "" {
		if err := os.MkdirAll(*rankedDir, 0o755); err != nil {
			fmt.Fprintf(os.Stderr, "Error: -save-ranked: %v\n", err)
			os.Exit(2)
		}
	}
	if *hitsDir != "" {
		if err := os.MkdirAll(*hitsDir, 0o755); err != nil {
			fmt.Fprintf(os.Stderr, "Error: -save-hits: %v\n", err)
			os.Exit(2)
		}
	}

	if *tsTimeoutMs >= 0 {
		chunk.Register("treesitter", treesitter.New(treesitter.WithParseTimeoutMicros(uint64(*tsTimeoutMs)*1000)))
		fmt.Printf("Treesitter chunker parse timeout: %d ms\n", *tsTimeoutMs)
	}
	benchenv.ApplyParseBudget(0) // KEN_ENRICH_FILE_BUDGET_MS, when set
	if b := os.Getenv("KEN_ENRICH_FILE_BUDGET_MS"); b != "" {
		fmt.Printf("Enrichment parse budget: KEN_ENRICH_FILE_BUDGET_MS=%s (skips are logged and counted per record)\n", b)
		structural.SetParseBudgetLogf(func(path string, d time.Duration) {
			fmt.Printf("    parse-budget skip: %s (%v)\n", path, d.Round(time.Millisecond))
		})
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var results []contextbench.TaskResult
	exitCode := 0
	if *resume {
		if *outPath == "" {
			fmt.Fprintf(os.Stderr, "Error: -resume needs -out\n")
			os.Exit(2)
		}
		ep := *errPath
		if ep == "" {
			ep = *outPath + ".errors.jsonl"
		}
		results, err = contextbench.RunResumable(ctx, cfg, tasks, contextbench.ResumeConfig{
			OutPath:           *outPath,
			ErrPath:           ep,
			EvaluatorCheckout: *evalCheckout,
			Logf: func(format string, args ...any) {
				fmt.Printf("  %s %s\n", time.Now().Format("15:04:05"), fmt.Sprintf(format, args...))
			},
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error executing CB1 run: %v\n", err)
			if results == nil {
				os.Exit(1)
			}
			exitCode = 1
		}
	} else {
		results, err = contextbench.RunBatch(ctx, cfg, tasks)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error executing CB1 batch: %v\n", err)
			os.Exit(1)
		}
	}
	defer func() { os.Exit(exitCode) }()

	// Write output JSONL if requested (RunResumable has already written it)
	if *outPath != "" && !*resume {
		f, err := os.Create(*outPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error opening output file: %v\n", err)
		} else {
			enc := json.NewEncoder(f)
			for _, r := range results {
				_ = enc.Encode(r)
			}
			_ = f.Close()
			fmt.Printf("Wrote %d results to %s\n", len(results), *outPath)
		}
	}

	// Print summary table per arm & budget
	fmt.Printf("\n=== CB1 Retrieval Summary (N=%d tasks) ===\n", len(tasks))
	fmt.Printf("%-6s | %-6s | %-10s | %-10s | %-10s | %-10s | %-12s | %-9s | %-10s\n",
		"Arm", "Budget", "LineCov", "SymCov", "FileCov", "LinePrec", "TokensToGold", "GoldFound", "Build(ms)")
	fmt.Println(strings.Repeat("-", 98))

	type key struct {
		Arm    string
		Budget int
	}
	type accum struct {
		lineCov      float64
		symCov       float64
		fileCov      float64
		linePrec     float64
		tokensToGold float64
		goldFound    int
		buildTimeMs  int64
		count        int
	}
	summary := make(map[key]*accum)

	for _, r := range results {
		k := key{Arm: r.Arm, Budget: r.Budget}
		acc, ok := summary[k]
		if !ok {
			acc = &accum{}
			summary[k] = acc
		}
		acc.lineCov += r.LineCoverage
		acc.symCov += r.SymbolCoverage
		acc.fileCov += r.FileCoverage
		acc.linePrec += r.LinePrecision
		if r.TokensToFirstGoldLine >= 0 {
			acc.tokensToGold += float64(r.TokensToFirstGoldLine)
			acc.goldFound++
		}
		acc.buildTimeMs += r.IndexBuildTimeMs
		acc.count++
	}

	for _, a := range arms {
		for _, b := range budgets {
			k := key{Arm: a.Name(), Budget: b}
			acc := summary[k]
			if acc == nil || acc.count == 0 {
				continue
			}
			n := float64(acc.count)
			avgTokGold := -1.0
			if acc.goldFound > 0 {
				avgTokGold = acc.tokensToGold / float64(acc.goldFound)
			}
			foundStr := fmt.Sprintf("%d/%d", acc.goldFound, acc.count)
			fmt.Printf("%-6s | %-6d | %9.4f | %9.4f | %9.4f | %9.4f | %12.1f | %9s | %9.1f\n",
				k.Arm, k.Budget,
				acc.lineCov/n,
				acc.symCov/n,
				acc.fileCov/n,
				acc.linePrec/n,
				avgTokGold,
				foundStr,
				float64(acc.buildTimeMs)/n,
			)
		}
	}
	fmt.Println("Note: TokensToGold averages over tasks where a gold line was retrieved (GoldFound; -1.0 when 0/N). PeakFootprintBytes in JSONL output is process-wide cumulative Maxrss.")

	// Pairwise comparisons at 8,192 primary budget
	fmt.Printf("\n=== Paired Bootstrap Differences (Primary Budget: 8,192 tokens) ===\n")
	pairs := [][2]string{
		{"K", "B"},
		{"KT", "K"},
		{"K", "G"},
	}

	var comparisons []contextbench.PairComparison
	for _, p := range pairs {
		var resA, resB []contextbench.TaskResult
		for _, r := range results {
			if r.Arm == p[0] {
				resA = append(resA, r)
			} else if r.Arm == p[1] {
				resB = append(resB, r)
			}
		}
		comp := contextbench.ComputePairComparison(resA, resB, "line_coverage", func(r contextbench.TaskResult) float64 {
			return r.LineCoverage
		}, contextbench.Budget8K, 42)
		comparisons = append(comparisons, comp)
	}

	fmt.Println(contextbench.FormatComparisonTable(comparisons))

	if *breakdown {
		printBreakdowns(results, arms, comparisons)
	}
}

// kvFlag collects repeated key=value flags.
type kvFlag map[string]string

func (k *kvFlag) String() string { return fmt.Sprint(map[string]string(*k)) }

func (k *kvFlag) Set(v string) error {
	key, val, ok := strings.Cut(v, "=")
	if !ok || key == "" {
		return fmt.Errorf("want key=value, got %q", v)
	}
	if *k == nil {
		*k = kvFlag{}
	}
	(*k)[key] = val
	return nil
}

// printBreakdowns prints mean line/file/symbol coverage per arm at the primary
// budget, grouped by language, source and repository, and the paired
// comparisons' intervals by language and source.
// groupTaskCounts counts the distinct tasks in each group at the primary
// budget, across all arms. Each arm's cell divides by its own count, so the
// Tasks column must not be any one arm's: with -resume the arms can hold
// different numbers of tasks, and taking whichever arm map iteration
// visited first printed a different count from run to run.
func groupTaskCounts(results []contextbench.TaskResult, key func(contextbench.TaskResult) string) map[string]int {
	seen := map[string]map[string]bool{}
	for _, r := range results {
		if r.Budget != contextbench.Budget8K {
			continue
		}
		k := key(r)
		if seen[k] == nil {
			seen[k] = map[string]bool{}
		}
		seen[k][r.InstanceID] = true
	}
	counts := make(map[string]int, len(seen))
	for k, ids := range seen {
		counts[k] = len(ids)
	}
	return counts
}

func printBreakdowns(results []contextbench.TaskResult, arms []contextbench.Arm, comparisons []contextbench.PairComparison) {
	groups := []struct {
		name string
		key  func(contextbench.TaskResult) string
	}{
		{"language", func(r contextbench.TaskResult) string { return r.Language }},
		{"source", func(r contextbench.TaskResult) string { return r.Source }},
		{"repository", func(r contextbench.TaskResult) string { return r.Repo }},
	}
	type acc struct {
		line, file, sym float64
		n               int
	}
	for _, g := range groups {
		cells := map[string]map[string]*acc{}
		tasks := groupTaskCounts(results, g.key)
		var keys []string
		for _, r := range results {
			if r.Budget != contextbench.Budget8K {
				continue
			}
			k := g.key(r)
			if cells[k] == nil {
				cells[k] = map[string]*acc{}
				keys = append(keys, k)
			}
			a := cells[k][r.Arm]
			if a == nil {
				a = &acc{}
				cells[k][r.Arm] = a
			}
			a.line += r.LineCoverage
			a.file += r.FileCoverage
			a.sym += r.SymbolCoverage
			a.n++
		}
		sort.Strings(keys)
		fmt.Printf("\n=== By %s at 8,192 tokens (Line / File / Sym) ===\n", g.name)
		fmt.Printf("| %s | Tasks |", g.name)
		for _, a := range arms {
			fmt.Printf(" %s |", a.Name())
		}
		fmt.Printf("\n|---|---:|%s\n", strings.Repeat("---|", len(arms)))
		for _, k := range keys {
			fmt.Printf("| %s | %d |", k, tasks[k])
			for _, arm := range arms {
				a := cells[k][arm.Name()]
				if a == nil || a.n == 0 {
					fmt.Printf(" — |")
					continue
				}
				d := float64(a.n)
				fmt.Printf(" %.4f / %.4f / %.4f |", a.line/d, a.file/d, a.sym/d)
			}
			fmt.Println()
		}
	}
	for _, c := range comparisons {
		for _, part := range []struct {
			name string
			m    map[string]contextbench.BootstrapCI
		}{{"language", c.ByLanguage}, {"source", c.BySource}} {
			var keys []string
			for k := range part.m {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			fmt.Printf("\n=== %s − %s line_coverage at 8,192 by %s ===\n", c.ArmA, c.ArmB, part.name)
			fmt.Println("| group | N | Mean delta | 95% CI |")
			fmt.Println("|---|---:|---:|---|")
			for _, k := range keys {
				ci := part.m[k]
				fmt.Printf("| %s | %d | %+.4f | [%+.4f, %+.4f] |\n", k, ci.N, ci.Mean, ci.Low, ci.High)
			}
		}
	}
}
