// index_serialize.go — v0.8.3 pre-built embedded indices.
//
// Cold-start optimization for the v0.6.0 embedded-corpus build pattern
// (ADR-016). The expensive part of building an *Index is the per-chunk
// model.Encode call (linear in corpus size; the dominant cost for any
// semantic / hybrid mode). v0.8.3 serializes the built artifact —
// chunks slice + parallel embedding matrix — so SDK authors can ship a
// pre-built index alongside their //go:embed corpus and pay the build
// cost once (at `ken build-index` time) instead of every cold start.
//
// On-disk binary format (custom; not JSON / gob / protobuf — see
// ADR-024 for the rejection rationale):
//
//	[4]byte    magic = "KEN1"
//	uint32 LE  formatVersion (current = 1)
//	string LP  kenVersion (informational; e.g. "v0.8.3")
//	uint8      mode (0=ModeBM25, 1=ModeSemantic, 2=ModeHybrid)
//	string LP  chunker name
//	uint32 LE  numChunks
//	uint32 LE  embedDim (0 iff mode == ModeBM25)
//	uint32 LE  chunks-section length, then that many bytes:
//	             For each chunk:
//	               string LP   file
//	               uint32 LE   startLine
//	               uint32 LE   endLine
//	               uint8       tombstoned (0/1)
//	               string LP   text
//	uint32 LE  vecs-section length (0 iff mode == ModeBM25), then that
//	           many bytes: numChunks × embedDim × float32 LE.
//	uint32 LE  CRC32 IEEE over every byte above (corruption trailer).
//
// "string LP" = uint32 LE length prefix + UTF-8 bytes.
//
// The chunks + vecs sections are length-prefixed for two reasons: (1)
// corruption isolation — a mis-sized section is caught before the CRC
// trailer is read; (2) forward-compat slack — a future format version
// that appends a third section can be read by older code via simple
// section-skipping (the format-version gate already errors first today,
// but the section framing keeps the option open).
//
// BM25 internals are NOT serialized. BuildIndex re-tokenizes every chunk
// on load and rebuilds postings + df + docLen from the chunks slice —
// deterministic by construction (the chunk order is itself deterministic
// because repo.WalkFS returns paths in lexical order, and BuildIndex
// iterates that slice). The cost is negligible compared to the embedding
// matrix; see ADR-024's "BM25 rebuild on load" alternative.
//
// Model reference at load time: semantic / hybrid search REQUIRES a
// model at query time because ix.Search re-encodes the user's query
// string into a vector to compare against the precomputed corpus matrix.
// LoadOptions.Model is therefore mandatory for non-BM25 modes (returns
// a typed error if missing). For BM25 mode, Model is ignored. The
// resulting *Index carries the supplied model, so WithExtraChunks works
// on loaded indices the same way it works on freshly-built ones.

package search

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
	"math"
	"strings"

	"github.com/townsendmerino/aikit/v2/chunk"
	"github.com/townsendmerino/aikit/v2/embed"
	"github.com/townsendmerino/ken/internal/binfmt"
	"github.com/townsendmerino/ken/internal/repo"
)

const (
	// serializeMagic is the 4-byte file header. "KEN1" — 'K','E','N',
	// followed by a digit so successive format families (KEN2, ...) can
	// be distinguished by readers that don't speak this one.
	serializeMagic = "KEN1"

	// serializeFormatVersion is the on-disk format revision. Bump on
	// any incompatible change to the byte layout above. Different ken
	// versions can read the SAME format version — the kenVersion
	// header field is informational only.
	//
	// v2 (audit R4-2): the enrichment label switched to the sentinel form
	// "# ken: …" (was "# func: …"). Chunk.Text in a v1 blob carries the old
	// label, which StripLabel's new sentinel-anchored regex no longer removes —
	// so a v1 .ken/index.bin would serve a synthetic first line as real source.
	// Bumping the version makes LoadSerializedIndex reject every pre-sentinel
	// prebuilt (ErrFormatVersion → live rebuild); the SnapshotConfigKey v2 bump
	// already covers the .ken/snapshot.{bin,manifest} artifact.
	serializeFormatVersion uint32 = 2

	// serializedKenVersion is the informational ken-version string
	// stamped into every serialized index. Helps diagnose stale
	// builds ("this binary was built against ken v0.8.3") without
	// gating loadability. Bump on each ken release.
	serializedKenVersion = "v1.0.1"

	// minSerializedChunkBytes is the minimum on-disk size of a single
	// serialized chunk: 4 (file LP len) + 0 (empty file bytes) + 4
	// (startLine) + 4 (endLine) + 1 (tombstoned) + 4 (text LP len) + 0
	// (empty text bytes) = 17. Used at load time to bound a header-
	// supplied numChunks against the actual chunks section size — a
	// hostile blob claiming numChunks=2^31 with a 0-byte chunks body
	// would otherwise request ~96 GB during the pre-allocation in
	// deserializeChunks + deserializeVecs before any chunk decoding
	// runs. Real chunks have non-empty file/text and are far larger
	// than 17 bytes; using the structural minimum is the safe bound
	// that never rejects a legitimate file.
	minSerializedChunkBytes = 17
)

// Typed errors returned by LoadSerializedIndex so callers (notably
// mcp.Run) can decide whether to take the lazy-fallback rebuild path
// or surface the error to the operator. errors.Is matches each
// sentinel.
var (
	// ErrCorrupt covers magic mismatch, CRC mismatch, short read,
	// invalid section lengths, and any other "the bytes are wrong"
	// failure. mcp.Run treats it as a soft signal to rebuild.
	ErrCorrupt = errors.New("search: serialized index is corrupt")

	// ErrFormatVersion fires when the on-disk format version doesn't
	// match what this ken build knows how to read. mcp.Run treats it
	// as "rebuild — the SDK author bumped ken versions and didn't
	// regenerate the pre-built index."
	ErrFormatVersion = errors.New("search: serialized index has incompatible format version")

	// ErrModeMismatch fires when LoadOptions.ExpectedMode is non-empty
	// and doesn't match the serialized index's mode. mcp.Run uses this
	// to detect "SDK author switched Options.Mode between build-time
	// and runtime."
	ErrModeMismatch = errors.New("search: serialized index mode doesn't match expected mode")

	// ErrChunkerMismatch fires when LoadOptions.ExpectedChunker is
	// non-empty and doesn't match the serialized index's chunker name.
	// Same triage as ErrModeMismatch.
	ErrChunkerMismatch = errors.New("search: serialized index chunker doesn't match expected chunker")

	// ErrModelRequired fires when the serialized index needs a model
	// at query time (mode = semantic / hybrid) but LoadOptions.Model
	// is nil. Distinct from ErrCorrupt — the file isn't broken, the
	// caller forgot to supply a model.
	ErrModelRequired = errors.New("search: serialized index requires a model at query time; pass LoadOptions.Model")
)

// BuildOptions configures BuildAndSerializeIndex. Mirrors the FromFS
// argument shape so SDK authors can pass through the same Mode /
// Chunker / Model they'd otherwise pass to FromFSWithModel.
type BuildOptions struct {
	// Mode is the retrieval mode the index is built under.
	// ModeBM25 / ModeSemantic / ModeHybrid.
	Mode Mode

	// Chunker is the registered chunker name (e.g. "regex",
	// "markdown", "treesitter", "line"). See chunk.Names.
	Chunker string

	// Model is the Model2Vec model used to encode each chunk into a
	// vector. Required for ModeSemantic / ModeHybrid; ignored for
	// ModeBM25. The model is consumed at build time; the resulting
	// embedding matrix is serialized, but the model itself is NOT —
	// callers reload the model independently at load time
	// (LoadOptions.Model).
	Model *embed.StaticModel

	// Walk carries the walker's limits (see FSOptions.Walk). The zero
	// value is the walker's defaults.
	Walk repo.Options

	// DisableEnrichment builds the index without the Arm B enrichment
	// label (see FSOptions.DisableEnrichment). There is no dense-retriever
	// field: the file stores full-precision vectors and the retriever is
	// chosen when it is loaded (LoadOptions.DenseRetriever).
	DisableEnrichment bool
}

// LoadOptions configures LoadSerializedIndex. The Expected fields are
// validated against the on-disk header; any mismatch returns a typed
// error so callers can decide whether to fall back or hard-fail.
type LoadOptions struct {
	// ExpectedMode, if non-empty, must match the serialized index's
	// mode. Accepts the same strings as search.ParseMode: "bm25",
	// "semantic", "hybrid". Empty means "load whatever mode was
	// serialized, no check."
	ExpectedMode string

	// ExpectedChunker, if non-empty, must match the serialized
	// chunker name. Empty means no check. (The chunker isn't actually
	// re-run at load time — the chunks were already produced at build
	// time — so this is purely a sanity check that the file's
	// chunking matches the caller's expectation.)
	ExpectedChunker string

	// Model is the Model2Vec model the loaded index will use to
	// encode queries at search time. Required for serialized indices
	// in semantic / hybrid mode; ignored for BM25 mode. Pass the SAME
	// model that was used at build time — mismatched models produce
	// nonsense rankings (the corpus vectors live in one model's
	// space, the query vector in another's). v0.8.3 does not embed a
	// model fingerprint in the file format; trust the caller.
	Model *embed.StaticModel

	// DenseRetriever selects the dense-arm implementation built over the
	// loaded vectors: "" (exact ann.Flat), "flat-i8" or "flat-binary-i8"
	// (see FSOptions.DenseRetriever). The loaded Index keeps the file's
	// full-precision vectors beside a quantized retriever, so on this
	// path the choice changes query speed, not memory.
	DenseRetriever string
}

// BuildAndSerializeIndex builds an index from fsys and returns the
// serialized bytes ready to write to disk or embed via //go:embed.
//
// Internally a thin wrapper around walkAndChunkFSWithModel +
// serializeIndex — propagates any build error verbatim.
//
// Reproducibility (ADR-040, #35): with the "treesitter" chunker the output is
// byte-identical across rebuilds only when the treesitter chunker is registered
// with the wall-clock parse timeout DISABLED. The `ken build-index` CLI does
// this (see cmd/ken's init), so the canonical embedded-index path is
// reproducible. A program calling BuildAndSerializeIndex directly inherits
// whatever its binary registered — aikit's 1s default unless it registers
// `treesitter.New(treesitter.WithParseTimeoutMicros(0))` — under which a
// borderline file can flap between AST and line chunking across loaded rebuilds.
func BuildAndSerializeIndex(fsys fs.FS, opts BuildOptions) ([]byte, error) {
	// ModeHybridRerank serializes identically to ModeHybrid (rerank
	// state is per-process, attached post-load via SetReranker).
	if opts.Mode != ModeBM25 && opts.Mode != ModeSemantic && opts.Mode != ModeHybrid && opts.Mode != ModeHybridRerank {
		return nil, fmt.Errorf("search: BuildAndSerializeIndex: unknown mode %d", opts.Mode)
	}
	if opts.Mode.needsModel() && opts.Model == nil {
		return nil, fmt.Errorf("search: BuildAndSerializeIndex: mode %v requires Options.Model", opts.Mode)
	}
	chunks, vecs, _, _, err := walkAndChunkFSWithModel(context.Background(), fsys, opts.Mode, opts.Chunker, opts.Model, FSOptions{Walk: opts.Walk, DisableEnrichment: opts.DisableEnrichment})
	if err != nil {
		return nil, fmt.Errorf("search: BuildAndSerializeIndex: %w", err)
	}
	return serializeIndex(chunks, vecs, opts.Mode, opts.Chunker)
}

// LoadSerializedIndex deserializes index bytes (produced by
// BuildAndSerializeIndex) into a usable *Index. The returned *Index
// is functionally equivalent to one built by FromFSWithModel against
// the same corpus: it carries the supplied model, supports Search /
// FindRelated / ResolveChunk, and works with WithExtraChunks.
//
// Returns one of the typed errors above on header mismatch or
// corruption so callers (mcp.Run in particular) can take the
// lazy-fallback build-from-corpus path.
func LoadSerializedIndex(data []byte, opts LoadOptions) (*Index, error) {
	return deserializeIndex(data, opts)
}

// serializeIndex is the in-package primitive that produces a
// well-formed serialized index from a chunks slice + parallel vecs
// slice. Called by BuildAndSerializeIndex; exported in the package for
// testability (the determinism regression test calls it directly).
func serializeIndex(chunks []chunk.Chunk, vecs [][]float32, mode Mode, chunkerName string) ([]byte, error) {
	// Same allow-list as BuildAndSerializeIndex (ModeHybridRerank shares
	// ModeHybrid's serialization shape — reranker is per-process state).
	if mode != ModeBM25 && mode != ModeSemantic && mode != ModeHybrid && mode != ModeHybridRerank {
		return nil, fmt.Errorf("search: serializeIndex: unknown mode %d", mode)
	}
	// Sanity check: vecs and chunks must align in semantic / hybrid
	// mode. In BM25 mode vecs is allowed to be nil OR a length-0
	// slice (the caller may have passed nothing).
	if mode != ModeBM25 {
		if len(vecs) != len(chunks) {
			return nil, fmt.Errorf("search: serializeIndex: vec count %d != chunk count %d", len(vecs), len(chunks))
		}
	}
	var embedDim uint32
	if mode != ModeBM25 && len(vecs) > 0 {
		embedDim = uint32(len(vecs[0]))
		for i, v := range vecs {
			if uint32(len(v)) != embedDim {
				return nil, fmt.Errorf("search: serializeIndex: vec %d has dim %d, expected %d", i, len(v), embedDim)
			}
		}
	}
	return serializeIndexWithRows(chunks, mode, chunkerName, embedDim, func(i int, _ []float32) []float32 {
		return vecs[i]
	})
}

// serializeIndexFromStore serializes chunks and vectors directly from a
// denseStore one row at a time via WriteRowF32, without calling model.Encode
// or allocating a duplicate [][]float32 matrix (K17 / ADR-049).
func serializeIndexFromStore(chunks []chunk.Chunk, ds denseStore, mode Mode, chunkerName string) ([]byte, error) {
	if mode != ModeBM25 && mode != ModeSemantic && mode != ModeHybrid && mode != ModeHybridRerank {
		return nil, fmt.Errorf("search: serializeIndex: unknown mode %d", mode)
	}
	var embedDim uint32
	if mode != ModeBM25 && len(chunks) > 0 {
		if ds == nil {
			return nil, fmt.Errorf("search: serializeIndex: dense store is nil for mode %v with %d chunks", mode, len(chunks))
		}
		if ds.Len() != len(chunks) {
			return nil, fmt.Errorf("search: serializeIndex: dense store count %d != chunk count %d", ds.Len(), len(chunks))
		}
		embedDim = uint32(ds.Dim())
	}
	return serializeIndexWithRows(chunks, mode, chunkerName, embedDim, func(i int, scratch []float32) []float32 {
		return ds.WriteRowF32(i, scratch)
	})
}

func serializeIndexWithRows(
	chunks []chunk.Chunk,
	mode Mode,
	chunkerName string,
	embedDim uint32,
	rowAt func(i int, scratch []float32) []float32,
) ([]byte, error) {
	var buf bytes.Buffer
	buf.Grow(estimatedSize(chunks, int(embedDim)))

	// --- Header ---
	buf.WriteString(serializeMagic)
	binfmt.WriteU32(&buf, serializeFormatVersion)
	binfmt.WriteLPString(&buf, serializedKenVersion)
	buf.WriteByte(byte(mode))
	binfmt.WriteLPString(&buf, chunkerName)
	binfmt.WriteU32(&buf, uint32(len(chunks)))
	binfmt.WriteU32(&buf, embedDim)

	// --- Chunks section ---
	// Write the body DIRECTLY into buf and back-patch its length, instead
	// of building a separate chunksBody buffer and copying it in (audit
	// §21): the separate bodies doubled peak memory (chunksBody + vecsBody
	// alive simultaneously alongside the growing buf).
	chunksLenOff := buf.Len()
	binfmt.WriteU32(&buf, 0) // length placeholder, back-patched below
	chunksStart := buf.Len()
	for i, c := range chunks {
		// L4 (defensive bound): line numbers are 1-based per the
		// chunk.Chunk contract; negative inputs would round-trip
		// as 0xFFFFFFFF and deserialize as -1 on 32-bit / 4294967295
		// on 64-bit (cross-arch asymmetry). In practice every
		// chunker emits StartLine ≥ 1, but reject upstream to keep
		// the on-disk format unambiguous.
		if c.StartLine < 0 || c.EndLine < 0 {
			return nil, fmt.Errorf("search: serializeIndex: chunk[%d] has negative line numbers (StartLine=%d EndLine=%d)",
				i, c.StartLine, c.EndLine)
		}
		binfmt.WriteLPString(&buf, c.File)
		binfmt.WriteU32(&buf, uint32(c.StartLine))
		binfmt.WriteU32(&buf, uint32(c.EndLine))
		if c.Tombstoned {
			buf.WriteByte(1)
		} else {
			buf.WriteByte(0)
		}
		binfmt.WriteLPString(&buf, c.Text)
	}
	binary.LittleEndian.PutUint32(buf.Bytes()[chunksLenOff:], uint32(buf.Len()-chunksStart))

	// --- Vecs section --- (empty body iff mode == ModeBM25)
	vecsLenOff := buf.Len()
	binfmt.WriteU32(&buf, 0) // length placeholder
	vecsStart := buf.Len()
	if mode != ModeBM25 && len(chunks) > 0 {
		// Write one row at a time through a ~1 KB reusable scratch (audit §21):
		// the prior code accumulated the ENTIRE vecs section into a second
		// full-size []byte before buf.Write, so both it and the pre-grown buf
		// were live at once (~2× the vecs size — ~64 MB extra on a 64k×256
		// index). buf was already grown to estimatedSize, so each row Write
		// appends without reallocating; peak is now buf + one row scratch.
		f32Scratch := make([]float32, int(embedDim))
		row := make([]byte, int(embedDim)*4)
		for idx := range len(chunks) {
			v := rowAt(idx, f32Scratch)
			if len(v)*4 != len(row) { // ragged (shouldn't happen); resize
				row = make([]byte, len(v)*4)
			}
			for i, f := range v {
				binary.LittleEndian.PutUint32(row[i*4:], math.Float32bits(f))
			}
			buf.Write(row)
		}
	}
	binary.LittleEndian.PutUint32(buf.Bytes()[vecsLenOff:], uint32(buf.Len()-vecsStart))

	// --- CRC32 trailer ---
	crc := crc32.ChecksumIEEE(buf.Bytes())
	binfmt.WriteU32(&buf, crc)

	return buf.Bytes(), nil
}

// deserializeIndex is the inverse of serializeIndex. CRC is verified
// before any structural parsing — that way a mid-file corruption isn't
// misreported as a "field decode" failure deep into the read.
// deserializeCorpus parses + validates a serialized index and returns its raw
// chunks/vectors (plus the mode and the query-time model) WITHOUT building the
// runtime *Index. deserializeIndex and LoadSerializedCorpus both wrap it, so
// the CRC/format/config validation has a single source of truth; only the
// final BuildIndex differs.
func deserializeCorpus(data []byte, opts LoadOptions) ([]chunk.Chunk, [][]float32, Mode, *embed.StaticModel, error) {
	// Minimum viable size: magic (4) + formatVer (4) + crc trailer (4).
	if len(data) < 12 {
		return nil, nil, 0, nil, fmt.Errorf("%w: file too short (%d bytes)", ErrCorrupt, len(data))
	}

	// --- CRC trailer ---
	// CRC32 IEEE detects bit-flip / truncation. It is NOT a MAC and
	// provides zero tamper resistance — an attacker who controls
	// the bytes also controls the trailer. v0.8.3's threat model is
	// SDK authors embedding their own bytes via //go:embed corpus
	// (trusted producer); if ken ever acquires a path that loads
	// serialized indices from an untrusted source (e.g. a future
	// "download a pre-built index" feature), this check must be
	// supplemented or replaced with a real MAC or signature.
	bodyEnd := len(data) - 4
	gotCRC := binary.LittleEndian.Uint32(data[bodyEnd:])
	wantCRC := crc32.ChecksumIEEE(data[:bodyEnd])
	if gotCRC != wantCRC {
		return nil, nil, 0, nil, fmt.Errorf("%w: crc32 mismatch (got %08x want %08x)", ErrCorrupt, gotCRC, wantCRC)
	}

	r := bytes.NewReader(data[:bodyEnd])

	// --- Magic ---
	var magic [4]byte
	if _, err := io.ReadFull(r, magic[:]); err != nil {
		return nil, nil, 0, nil, fmt.Errorf("%w: read magic: %v", ErrCorrupt, err)
	}
	if string(magic[:]) != serializeMagic {
		return nil, nil, 0, nil, fmt.Errorf("%w: magic mismatch (got %q want %q)", ErrCorrupt, magic[:], serializeMagic)
	}

	// --- Format version ---
	formatVer, err := binfmt.ReadU32(r)
	if err != nil {
		return nil, nil, 0, nil, fmt.Errorf("%w: read format version: %v", ErrCorrupt, err)
	}
	if formatVer != serializeFormatVersion {
		return nil, nil, 0, nil, fmt.Errorf("%w: file format version %d (this ken supports %d)",
			ErrFormatVersion, formatVer, serializeFormatVersion)
	}

	// --- Ken version (informational) ---
	if _, err := binfmt.ReadLPString(r); err != nil {
		return nil, nil, 0, nil, fmt.Errorf("%w: read ken version: %v", ErrCorrupt, err)
	}

	// --- Mode ---
	modeByte, err := r.ReadByte()
	if err != nil {
		return nil, nil, 0, nil, fmt.Errorf("%w: read mode: %v", ErrCorrupt, err)
	}
	mode := Mode(modeByte)
	if mode != ModeBM25 && mode != ModeSemantic && mode != ModeHybrid && mode != ModeHybridRerank {
		return nil, nil, 0, nil, fmt.Errorf("%w: invalid mode byte %d", ErrCorrupt, modeByte)
	}

	// --- Chunker ---
	chunkerName, err := binfmt.ReadLPString(r)
	if err != nil {
		return nil, nil, 0, nil, fmt.Errorf("%w: read chunker name: %v", ErrCorrupt, err)
	}

	// --- NumChunks + EmbedDim ---
	numChunks, err := binfmt.ReadU32(r)
	if err != nil {
		return nil, nil, 0, nil, fmt.Errorf("%w: read numChunks: %v", ErrCorrupt, err)
	}
	embedDim, err := binfmt.ReadU32(r)
	if err != nil {
		return nil, nil, 0, nil, fmt.Errorf("%w: read embedDim: %v", ErrCorrupt, err)
	}

	// --- Expected-field validation (after the header is fully read,
	// so a mismatch error names the actual on-disk values). ---
	if opts.ExpectedChunker != "" && chunkerName != opts.ExpectedChunker {
		return nil, nil, 0, nil, fmt.Errorf("%w: file built with chunker=%q, expected %q",
			ErrChunkerMismatch, chunkerName, opts.ExpectedChunker)
	}
	if opts.ExpectedMode != "" {
		expMode, perr := ParseMode(opts.ExpectedMode)
		if perr != nil {
			return nil, nil, 0, nil, fmt.Errorf("search: LoadOptions.ExpectedMode invalid: %w", perr)
		}
		if mode != expMode {
			return nil, nil, 0, nil, fmt.Errorf("%w: file built with mode=%v, expected %v",
				ErrModeMismatch, mode, expMode)
		}
	}
	if mode.needsModel() && opts.Model == nil {
		return nil, nil, 0, nil, fmt.Errorf("%w (file mode=%v)", ErrModelRequired, mode)
	}

	// --- Chunks section ---
	chunksLen, err := binfmt.ReadU32(r)
	if err != nil {
		return nil, nil, 0, nil, fmt.Errorf("%w: read chunks section length: %v", ErrCorrupt, err)
	}
	if chunksLen > uint32(r.Len()) {
		return nil, nil, 0, nil, fmt.Errorf("%w: chunks section length %d > remaining %d", ErrCorrupt, chunksLen, r.Len())
	}
	// numChunks sanity bound. Header-supplied numChunks is otherwise
	// fed directly to make([]chunk.Chunk, 0, numChunks) in
	// deserializeChunks AND make([][]float32, numChunks) in
	// deserializeVecs — a hostile blob can request multi-GB
	// allocations before any decoding starts. Each real chunk needs at
	// least minSerializedChunkBytes (17) of body, so numChunks > chunksLen/17
	// is structurally impossible regardless of attacker intent.
	// uint64 math avoids overflow on hostile uint32 inputs.
	if uint64(numChunks)*uint64(minSerializedChunkBytes) > uint64(chunksLen) {
		return nil, nil, 0, nil, fmt.Errorf("%w: numChunks=%d exceeds chunks section capacity (%d bytes; min %d bytes/chunk)",
			ErrCorrupt, numChunks, chunksLen, minSerializedChunkBytes)
	}
	chunkBytes := make([]byte, chunksLen)
	if _, err := io.ReadFull(r, chunkBytes); err != nil {
		return nil, nil, 0, nil, fmt.Errorf("%w: read chunks section: %v", ErrCorrupt, err)
	}
	chunks, err := deserializeChunks(chunkBytes, int(numChunks))
	if err != nil {
		return nil, nil, 0, nil, err
	}

	// --- Vecs section ---
	vecsLen, err := binfmt.ReadU32(r)
	if err != nil {
		return nil, nil, 0, nil, fmt.Errorf("%w: read vecs section length: %v", ErrCorrupt, err)
	}
	if vecsLen > uint32(r.Len()) {
		return nil, nil, 0, nil, fmt.Errorf("%w: vecs section length %d > remaining %d", ErrCorrupt, vecsLen, r.Len())
	}
	var vecs [][]float32
	if vecsLen > 0 {
		if mode == ModeBM25 {
			return nil, nil, 0, nil, fmt.Errorf("%w: vecs section non-empty under BM25 mode", ErrCorrupt)
		}
		// H3 guard: uint32 multiplication silently wraps. A hostile
		// blob with e.g. numChunks=2, embedDim=2^29+1 wraps the
		// expected length to 8 as uint32; if vecsLen=8 the equality
		// check passes and deserializeVecs's inner loop panics with
		// an out-of-range slice index. uint64 arithmetic preserves
		// the true product so the mismatch is caught here.
		expected := uint64(numChunks) * uint64(embedDim) * 4
		if uint64(vecsLen) != expected {
			return nil, nil, 0, nil, fmt.Errorf("%w: vecs section length %d != numChunks*embedDim*4 (%d)",
				ErrCorrupt, vecsLen, expected)
		}
		vecBytes := make([]byte, vecsLen)
		if _, err := io.ReadFull(r, vecBytes); err != nil {
			return nil, nil, 0, nil, fmt.Errorf("%w: read vecs section: %v", ErrCorrupt, err)
		}
		vecs = deserializeVecs(vecBytes, int(numChunks), int(embedDim))
	} else if mode != ModeBM25 && numChunks > 0 {
		// H2 guard: a legitimately empty corpus (numChunks=0)
		// produces vecsLen=0 under semantic/hybrid mode too — that's
		// a valid round-trip, not ErrCorrupt. Only error when chunks
		// exist but their vecs are missing.
		return nil, nil, 0, nil, fmt.Errorf("%w: vecs section empty under non-BM25 mode %v (numChunks=%d)", ErrCorrupt, mode, numChunks)
	}

	// Anything left over after the vecs section but before the CRC
	// trailer is a structural error — a section we don't know about
	// or a length-prefix lie.
	if r.Len() != 0 {
		return nil, nil, 0, nil, fmt.Errorf("%w: %d trailing bytes after vecs section", ErrCorrupt, r.Len())
	}

	// Build the runtime *Index. BuildIndex re-tokenizes chunks and
	// builds BM25 + ann.Flat from scratch; the model is wired through
	// so semantic queries can encode at query time AND so
	// WithExtraChunks can embed new chunks on rebuild.
	var model *embed.StaticModel
	if mode != ModeBM25 {
		model = opts.Model
	}
	return chunks, vecs, mode, model, nil
}

// deserializeIndex parses a serialized index and builds the runtime *Index
// (BM25 re-tokenize + ann.Flat build). LoadSerializedIndex's implementation.
func deserializeIndex(data []byte, opts LoadOptions) (*Index, error) {
	chunks, vecs, mode, model, err := deserializeCorpus(data, opts)
	if err != nil {
		return nil, err
	}
	return buildIndexFromDocs(chunks, tokenizeDocs(chunks, nil), vecs, mode, model, denseRetrieverKind(opts.DenseRetriever)), nil
}

// LoadSerializedCorpus returns the raw chunks + vectors from a serialized index
// WITHOUT building the queryable Index (no BM25 re-tokenize / ann.Flat build).
// Callers that will seed a WatchedIndex — which builds the index itself in
// buildUnionedIndexLocked — use this to skip the throwaway BuildIndex that
// LoadSerializedIndex would pay (cold-start M1: the everyday-cold clean-load and
// the drift reconcile both go through here). Runs the identical CRC / format /
// config validation as LoadSerializedIndex; the model is validated (required
// for non-BM25) but returned to the caller via LoadOptions, not here.
//
// The result is a FILE corpus, so database chunks (File "db://…") are
// dropped: their source re-injects them as extras on every boot, and a
// snapshot written before SnapshotBytes left extras out can hold them.
// Seeded into the file corpus they would be served twice and never
// tombstoned.
func LoadSerializedCorpus(data []byte, opts LoadOptions) ([]chunk.Chunk, [][]float32, error) {
	chunks, vecs, _, _, err := deserializeCorpus(data, opts)
	if err != nil {
		return chunks, vecs, err
	}
	chunks, vecs = dropDBChunks(chunks, vecs)
	return chunks, vecs, nil
}

// dropDBChunks removes database chunks and their parallel vectors (vecs may
// be nil). Returns the inputs unchanged when there are none.
func dropDBChunks(chunks []chunk.Chunk, vecs [][]float32) ([]chunk.Chunk, [][]float32) {
	n := 0
	for _, c := range chunks {
		if strings.HasPrefix(c.File, dbChunkPrefix) {
			n++
		}
	}
	if n == 0 {
		return chunks, vecs
	}
	keptC := make([]chunk.Chunk, 0, len(chunks)-n)
	var keptV [][]float32
	if vecs != nil {
		keptV = make([][]float32, 0, len(chunks)-n)
	}
	for i, c := range chunks {
		if strings.HasPrefix(c.File, dbChunkPrefix) {
			continue
		}
		keptC = append(keptC, c)
		if vecs != nil {
			keptV = append(keptV, vecs[i])
		}
	}
	return keptC, keptV
}

// deserializeChunks reads the chunks section. expectedN guards against
// a corrupt header lying about the chunk count — we count as we go and
// fail if the body doesn't produce exactly expectedN chunks.
func deserializeChunks(body []byte, expectedN int) ([]chunk.Chunk, error) {
	r := bytes.NewReader(body)
	chunks := make([]chunk.Chunk, 0, expectedN)
	for r.Len() > 0 {
		file, err := binfmt.ReadLPString(r)
		if err != nil {
			return nil, fmt.Errorf("%w: chunk[%d] file: %v", ErrCorrupt, len(chunks), err)
		}
		startLine, err := binfmt.ReadU32(r)
		if err != nil {
			return nil, fmt.Errorf("%w: chunk[%d] startLine: %v", ErrCorrupt, len(chunks), err)
		}
		endLine, err := binfmt.ReadU32(r)
		if err != nil {
			return nil, fmt.Errorf("%w: chunk[%d] endLine: %v", ErrCorrupt, len(chunks), err)
		}
		tombByte, err := r.ReadByte()
		if err != nil {
			return nil, fmt.Errorf("%w: chunk[%d] tombstoned: %v", ErrCorrupt, len(chunks), err)
		}
		if tombByte != 0 && tombByte != 1 {
			return nil, fmt.Errorf("%w: chunk[%d] tombstoned byte = %d (want 0 or 1)", ErrCorrupt, len(chunks), tombByte)
		}
		text, err := binfmt.ReadLPString(r)
		if err != nil {
			return nil, fmt.Errorf("%w: chunk[%d] text: %v", ErrCorrupt, len(chunks), err)
		}
		chunks = append(chunks, chunk.Chunk{
			File:       file,
			StartLine:  int(startLine),
			EndLine:    int(endLine),
			Tombstoned: tombByte == 1,
			Text:       text,
		})
	}
	if len(chunks) != expectedN {
		return nil, fmt.Errorf("%w: chunks section decoded %d entries, header said %d", ErrCorrupt, len(chunks), expectedN)
	}
	return chunks, nil
}

// deserializeVecs reads the vecs section. Caller has already validated
// that vecsLen == numChunks * embedDim * 4, so this is a tight loop.
func deserializeVecs(body []byte, numChunks, embedDim int) [][]float32 {
	vecs := make([][]float32, numChunks)
	for i := range numChunks {
		v := make([]float32, embedDim)
		for j := range embedDim {
			off := (i*embedDim + j) * 4
			v[j] = math.Float32frombits(binary.LittleEndian.Uint32(body[off : off+4]))
		}
		vecs[i] = v
	}
	return vecs
}

// The KEN1 magic/version/LP-string/CRC framing shares its low-level primitives
// with the KNRC and KMAN formats via internal/binfmt (see that package's doc).

// estimatedSize is a rough hint for bytes.Buffer.Grow. Doesn't need to
// be exact — wrong estimates just cost an extra realloc.
func estimatedSize(chunks []chunk.Chunk, embedDim int) int {
	// Fixed header is ~50 bytes; each chunk is ~24 bytes of fixed
	// fields plus file + text; each vec is 4*embedDim.
	n := 64
	for _, c := range chunks {
		n += 24 + len(c.File) + len(c.Text)
	}
	if embedDim > 0 {
		n += len(chunks) * embedDim * 4
	}
	return n
}
