package db

import (
	"fmt"
	"strings"

	"github.com/townsendmerino/aikit/v2/chunk"
)

// maxViewBodyLines mirrors internal/sql/emit.go: caps a view body so a
// huge analytics CTE doesn't dominate the index as one chunk.
const maxViewBodyLines = 50

// dbChunkPath builds a DB chunk's synthetic File path. When schema is empty
// (SQLite is single-schema — sqlite.go leaves it unset) the dot is omitted
// so the path is `<prefix>/users`, not `<prefix>/.users` (audit §25) —
// matching qualifiedName's rule for the chunk BODY. Non-empty schemas
// (Postgres/MySQL, including "public") keep `<prefix>/<schema>.<name>`
// unchanged so existing paths are stable.
func dbChunkPath(pathPrefix, schema, name string) string {
	if schema == "" {
		return pathPrefix + "/" + name
	}
	return pathPrefix + "/" + schema + "." + name
}

// renderTableChunk produces the denormalized "TABLE / columns / indexes
// / FK-referenced-by" chunk for one table. Header is the freshness line
// (always first). Path is `db://<engine-host>/<schema>.<table>`.
//
// Column rendering: "  <name>  <type>  <modifiers>" — modifiers are
// PK / NOT NULL / UNIQUE / DEFAULT / FK keywords composed in a stable
// order so successive reindexes produce byte-identical output for the
// same schema (modulo freshness header).
func renderTableChunk(t tableDef, header, pathPrefix string) chunk.Chunk {
	var b strings.Builder
	b.WriteString(header)
	b.WriteByte('\n')
	fmt.Fprintf(&b, "TABLE %s\n", qualifiedName(t.schema, t.name))
	for _, c := range t.columns {
		mods := columnModifiers(c)
		if mods == "" {
			fmt.Fprintf(&b, "  %s  %s\n", c.name, c.dataType)
		} else {
			fmt.Fprintf(&b, "  %s  %s  %s\n", c.name, c.dataType, mods)
		}
	}
	if len(t.indexes) > 0 {
		b.WriteByte('\n')
		for _, idx := range t.indexes {
			// pg_indexes.indexdef looks like:
			//   CREATE [UNIQUE] INDEX <name> ON <schema>.<table> USING <method> (<cols>)
			// Render the trailing "(<cols>)" portion plus the index name
			// for compactness; full indexdef is overkill in the chunk.
			cols := extractIndexColumns(idx.indexdef)
			prefix := "  INDEX"
			if idx.unique {
				prefix = "  UNIQUE INDEX"
			}
			if cols == "" {
				fmt.Fprintf(&b, "%s %s\n", prefix, idx.name)
			} else {
				fmt.Fprintf(&b, "%s %s ON (%s)\n", prefix, idx.name, cols)
			}
		}
	}
	if len(t.fkReferenced) > 0 {
		// "FK referenced by: sessions(user_id), audit_log(actor_id)"
		// — gives the agent the inverse navigation that's normally
		// expensive to compute from the source code alone.
		parts := make([]string, 0, len(t.fkReferenced))
		for _, ref := range t.fkReferenced {
			parts = append(parts, fmt.Sprintf("%s(%s)",
				qualifiedName(ref.fromSchema, ref.fromTable), ref.fromColumn))
		}
		fmt.Fprintf(&b, "  FK referenced by: %s\n", strings.Join(parts, ", "))
	}
	if len(t.sampleRows) > 0 {
		// "Sample rows (3 of ~12,847):" then one parenthesized row per line.
		// The "of ~N" is omitted when approxRowCount is 0 (table never analyzed).
		b.WriteByte('\n')
		if t.approxRowCount > 0 {
			fmt.Fprintf(&b, "  Sample rows (%d of ~%s):\n", len(t.sampleRows), formatApproxCount(t.approxRowCount))
		} else {
			fmt.Fprintf(&b, "  Sample rows (%d):\n", len(t.sampleRows))
		}
		for _, row := range t.sampleRows {
			fmt.Fprintf(&b, "    (%s)\n", strings.Join(row, ", "))
		}
	}
	return chunk.Chunk{
		File: dbChunkPath(pathPrefix, t.schema, t.name),
		// StartLine/EndLine are 1 — DB chunks have no source byte range.
		// We use 1/N where N is the rendered line count so any
		// downstream UI that expects monotonic positive lines doesn't
		// trip on zero.
		StartLine: 1,
		EndLine:   strings.Count(b.String(), "\n"),
		Text:      b.String(),
	}
}

// formatApproxCount renders a float-ish reltuples count as a comma-
// separated integer string for display (12847 → "12,847"). Reltuples
// can be fractional in older Postgres but we always show as integer —
// agents don't care about decimals of an approximation.
func formatApproxCount(n float64) string {
	if n < 0 {
		return "0"
	}
	i := int64(n)
	s := fmt.Sprintf("%d", i)
	// Insert commas every 3 digits from the right.
	if len(s) <= 3 {
		return s
	}
	var b strings.Builder
	for k, c := range s {
		if k > 0 && (len(s)-k)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	return b.String()
}

// columnModifiers composes "PK NOT NULL UNIQUE DEFAULT x FK→target"
// in a stable order. Order chosen for readability: PK first (visually
// distinct), then nullability, then uniqueness, then default, then FK
// arrow.
func columnModifiers(c columnDef) string {
	var parts []string
	if c.isPrimaryKey {
		parts = append(parts, "PK")
	}
	if c.notNull {
		parts = append(parts, "NOT NULL")
	}
	if c.isUnique && !c.isPrimaryKey {
		// PK implies UNIQUE; don't double-print.
		parts = append(parts, "UNIQUE")
	}
	if c.defaultExpr != "" {
		parts = append(parts, "DEFAULT "+c.defaultExpr)
	}
	if c.fkTarget != "" {
		parts = append(parts, "→ "+c.fkTarget)
	}
	return strings.Join(parts, " ")
}

// extractIndexColumns pulls the column list out of a pg_indexes.indexdef
// string. The indexdef is a literal CREATE INDEX statement Postgres
// would emit; the column list is the first parenthesized group, taken up
// to its MATCHING ')'. Anything after it — a partial index's
// `WHERE (...)`, `INCLUDE (...)`, `WITH (...)` — is not part of the
// column list. Quotes are not tracked: the MySQL and SQLite engines build
// this string from unquoted catalog names, where a stray quote character
// in a name would otherwise swallow the rest of the string. Returns "" if
// there is no balanced group.
func extractIndexColumns(indexdef string) string {
	open, depth := -1, 0
	for i := 0; i < len(indexdef); i++ {
		switch indexdef[i] {
		case '(':
			if open < 0 {
				open = i
			}
			depth++
		case ')':
			if open < 0 {
				continue
			}
			depth--
			if depth == 0 {
				return strings.TrimSpace(indexdef[open+1 : i])
			}
		}
	}
	return ""
}

// renderViewChunk produces a VIEW chunk with the body truncated at
// maxViewBodyLines.
func renderViewChunk(v viewDef, header, pathPrefix string) chunk.Chunk {
	body := strings.TrimSpace(v.definition)
	lines := strings.Split(body, "\n")
	truncated := false
	if len(lines) > maxViewBodyLines {
		lines = lines[:maxViewBodyLines]
		truncated = true
	}
	var b strings.Builder
	b.WriteString(header)
	b.WriteByte('\n')
	fmt.Fprintf(&b, "VIEW %s AS\n", qualifiedName(v.schema, v.name))
	for _, ln := range lines {
		fmt.Fprintf(&b, "  %s\n", ln)
	}
	if truncated {
		fmt.Fprintf(&b, "  -- ... (view body truncated at %d lines)\n", maxViewBodyLines)
	}
	return chunk.Chunk{
		File:      dbChunkPath(pathPrefix, v.schema, v.name),
		StartLine: 1,
		EndLine:   strings.Count(b.String(), "\n"),
		Text:      b.String(),
	}
}

// renderFunctionChunk produces a one-line-ish FUNCTION chunk: signature
// only, no body. The signature is the high-signal target for an agent
// searching for "function that authenticates users by token".
func renderFunctionChunk(f functionDef, header, pathPrefix string) chunk.Chunk {
	var b strings.Builder
	b.WriteString(header)
	b.WriteByte('\n')
	if f.returnT != "" {
		fmt.Fprintf(&b, "FUNCTION %s%s RETURNS %s\n",
			qualifiedName(f.schema, f.name), f.argSig, f.returnT)
	} else {
		fmt.Fprintf(&b, "FUNCTION %s%s\n",
			qualifiedName(f.schema, f.name), f.argSig)
	}
	return chunk.Chunk{
		// Append the argument signature so overloaded functions
		// (public.upsert_user(int) vs (text)) get DISTINCT paths (audit
		// §12): otherwise both collapse to one Chunk.File, making
		// find_related ambiguous and letting file-saturation decay
		// suppress all but one overload from results.
		File:      dbChunkPath(pathPrefix, f.schema, f.name) + f.argSig,
		StartLine: 1,
		EndLine:   strings.Count(b.String(), "\n"),
		Text:      b.String(),
	}
}
