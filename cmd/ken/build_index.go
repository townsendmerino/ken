// build_index.go — v0.8.3 `ken build-index` subcommand.
//
// Builds a pre-built search index from a corpus directory and writes
// the serialized bytes to the output path. SDK authors typically point
// the output at <corpus_dir>/.ken/index.bin so the file is picked up
// by `//go:embed corpus` at build time and auto-discovered by
// mcp.Run at runtime — the cold-start optimization deferred from
// ADR-016 and closed by ADR-024 (#10).
//
// Usage:
//
//	ken build-index <corpus_dir> -o <output_path>
//	                [--mode bm25|semantic|hybrid] [--chunker regex|markdown|treesitter|line]
//	                [--model DIR]
//
// Model resolution priority order matches `ken index` / `ken search`
// (see cli.ResolveModelDir): --model flag → $KEN_MODEL_DIR → ~/.ken/model
// → ./testdata/model.

package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/townsendmerino/aikit/v2/embed"
	"github.com/townsendmerino/ken/cmd/ken/internal/cli"
	"github.com/townsendmerino/ken/engine"
	"github.com/townsendmerino/ken/internal/envcfg"
)

func cmdBuildIndex(args []string) int {
	// Output path is mandatory (no sane default — overwrites are a
	// destructive default in this category). Extract before
	// cli.CommonFlags so positional order doesn't matter. Try -o first,
	// then fall back to --output as a long alias.
	args, output, err := cli.ExtractFlag(args, "o", "")
	if err != nil {
		fmt.Fprintln(os.Stderr, "ken: "+err.Error())
		return 2
	}
	if output == "" {
		args, output, err = cli.ExtractFlag(args, "output", "")
		if err != nil {
			fmt.Fprintln(os.Stderr, "ken: "+err.Error())
			return 2
		}
	}
	if output == "" {
		fmt.Fprintln(os.Stderr, "ken: -o <output_path> is required")
		return 2
	}
	rest, chunker, modeStr, model, err := cli.CommonFlags(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, "ken: "+err.Error())
		cli.Usage()
		return 2
	}
	if len(rest) != 1 {
		fmt.Fprintln(os.Stderr, "ken: usage: ken build-index <corpus_dir> -o <output_path> [--mode ...] [--chunker ...] [--model DIR]")
		return 2
	}
	corpusDir := rest[0]

	// Validate corpus dir exists + is a directory before doing any
	// expensive work. os.DirFS on a missing path is lazy and the
	// failure would only surface inside FromFS as a vague walk error.
	info, err := os.Stat(corpusDir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "ken: corpus dir: "+err.Error())
		return 1
	}
	if !info.IsDir() {
		fmt.Fprintf(os.Stderr, "ken: corpus path %q is not a directory\n", corpusDir)
		return 1
	}

	mode, err := engine.ParseMode(modeStr)
	if err != nil {
		fmt.Fprintln(os.Stderr, "ken: "+err.Error())
		return 2
	}

	// Load the model only when semantic/hybrid actually need it.
	// cli.ResolveModelDir already picked a path inside cli.CommonFlags;
	// re-resolve here so the error message lists the exact path
	// that was tried (the same path FromFS would have used).
	var staticModel *embed.StaticModel
	if mode != engine.ModeBM25 {
		if model == "" {
			fmt.Fprintln(os.Stderr, "ken: mode requires --model <dir> or $KEN_MODEL_DIR (or run `ken download-model`)")
			return 1
		}
		m, lerr := embed.LoadFromFS(os.DirFS(model), ".")
		if lerr != nil {
			fmt.Fprintf(os.Stderr, "ken: load model from %s: %v\n", model, lerr)
			return 1
		}
		staticModel = m
	}

	fsys := os.DirFS(corpusDir)
	walk := envcfg.WalkLimits()
	data, err := engine.BuildIndexBytes(fsys, engine.BuildIndexOptions{
		Mode:    mode,
		Chunker: chunker,
		Model:   staticModel,
		// KEN_ENRICH. KEN_ANN has nothing to do here: the file stores
		// full-precision vectors and the retriever is chosen at load.
		DisableEnrichment: envcfg.EnrichDisabled(),
		MaxFileBytes:      walk.MaxFileBytes,
		MaxAvgLineBytes:   walk.MaxAvgLineBytes,
		MaxFiles:          walk.MaxFiles,
		SkipGenerated:     walk.SkipGenerated,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "ken: "+err.Error())
		return 1
	}

	// Ensure the parent dir exists (.ken/ inside the corpus typically
	// doesn't exist on a first run).
	if dir := filepath.Dir(output); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0755); err != nil {
			fmt.Fprintln(os.Stderr, "ken: mkdir -p "+dir+": "+err.Error())
			return 1
		}
	}

	// Atomic write: stage to a unique tmp, fsync the data, rename, then fsync
	// the parent dir (audit §27/R4-6). Avoids a half-written index file if the
	// process is interrupted (e.g. Ctrl-C during `go generate`), and — the part
	// the plain WriteFile+Rename missed — a crash that reaches the rename before
	// the bytes, which would publish a torn index.bin that passes its magic/CRC
	// check on next load only to fail deep in deserialization.
	outDir := filepath.Dir(output)
	f, err := os.CreateTemp(outDir, filepath.Base(output)+"-*.tmp")
	if err != nil {
		fmt.Fprintln(os.Stderr, "ken: create tmp: "+err.Error())
		return 1
	}
	tmpPath := f.Name()
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		fmt.Fprintln(os.Stderr, "ken: write tmp: "+err.Error())
		return 1
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		fmt.Fprintln(os.Stderr, "ken: sync tmp: "+err.Error())
		return 1
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath)
		fmt.Fprintln(os.Stderr, "ken: close tmp: "+err.Error())
		return 1
	}
	// Restore 0644 (audit R5-4): os.CreateTemp makes the tmp 0600, so without
	// this the shipped .ken/index.bin — an operator artifact baked into images
	// and //go:embed'd — becomes group/other-unreadable, and a container that
	// builds as root then drops to a non-root uid silently fails the prebuilt
	// load (EACCES swallowed) and pays the full cold walk+chunk+embed. The
	// pre-round-4 WriteFile+Rename produced 0644; the same-round modelfetch
	// conversion Chmod'd for exactly this reason.
	_ = os.Chmod(tmpPath, 0o644)
	if err := os.Rename(tmpPath, output); err != nil {
		_ = os.Remove(tmpPath)
		fmt.Fprintln(os.Stderr, "ken: rename to "+output+": "+err.Error())
		return 1
	}
	if d, derr := os.Open(outDir); derr == nil {
		_ = d.Sync()
		_ = d.Close()
	}

	fmt.Fprintf(os.Stderr, "ken: wrote %d bytes (mode=%s chunker=%s) to %s\n",
		len(data), modeStr, chunker, output)
	return 0
}
