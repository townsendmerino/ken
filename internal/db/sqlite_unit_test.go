package db

import (
	"context"
	"database/sql"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/townsendmerino/aikit/v2/chunk"
)

// sqliteSchemaChunks applies stmts to a fresh SQLite file and indexes it
// through IndexSchema, the entry point ken-mcp's Tier 2 uses.
func sqliteSchemaChunks(t *testing.T, stmts ...string) []chunk.Chunk {
	t.Helper()
	file := filepath.Join(t.TempDir(), "app.db")
	conn, err := sql.Open("sqlite", file)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range stmts {
		if _, err := conn.Exec(s); err != nil {
			t.Fatalf("exec %q: %v", s, err)
		}
	}
	_ = conn.Close()
	chunks, err := IndexSchema(context.Background(), Options{DSN: "sqlite://" + file, LogWriter: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	return chunks
}

func chunkByPathSuffix(chunks []chunk.Chunk, suffix string) (chunk.Chunk, bool) {
	for _, c := range chunks {
		if strings.HasSuffix(c.File, suffix) {
			return c, true
		}
	}
	return chunk.Chunk{}, false
}

// The usual layout puts AS at the end of the first line. Searching for
// " as " missed "AS\n" and cut the body at the first column alias instead.
func TestSQLiteViewBody_ASFollowedByNewline(t *testing.T) {
	chunks := sqliteSchemaChunks(t,
		`CREATE TABLE users (id INTEGER PRIMARY KEY, email TEXT)`,
		"CREATE VIEW contacts AS\nSELECT id, email AS contact FROM users",
	)
	v, ok := chunkByPathSuffix(chunks, "/contacts")
	if !ok {
		t.Fatal("no chunk for view contacts")
	}
	if !strings.Contains(v.Text, "  SELECT id, email AS contact FROM users\n") {
		t.Fatalf("view body:\n%s", v.Text)
	}
}

func TestSQLiteViewBody(t *testing.T) {
	cases := map[string]string{
		"CREATE VIEW v AS SELECT 1":                                   "SELECT 1",
		"CREATE VIEW v AS\nSELECT a AS b FROM t":                      "SELECT a AS b FROM t",
		"CREATE VIEW v\tAS\tSELECT 1":                                 "SELECT 1",
		"create temp view if not exists v as select 1":                "select 1",
		"CREATE VIEW alias_vas (as_x, y) AS SELECT 1, 2":              "SELECT 1, 2",
		`CREATE VIEW "as" AS SELECT 1`:                                "SELECT 1",
		"CREATE VIEW [has as] AS SELECT 1":                            "SELECT 1",
		"CREATE VIEW `as` AS(SELECT 1)":                               "(SELECT 1)",
		"CREATE VIEW main.recent_orders AS\n  SELECT * FROM orders\n": "SELECT * FROM orders",
	}
	for in, want := range cases {
		if got := sqliteViewBody(in); got != want {
			t.Errorf("sqliteViewBody(%q) = %q, want %q", in, got, want)
		}
	}
}

// '_' is a LIKE wildcard: an unescaped NOT LIKE 'sqlite_%' also dropped user
// tables such as sqlite3_settings. Only SQLite's own sqlite_ tables go.
func TestSQLiteListTables_OnlyReservedPrefixExcluded(t *testing.T) {
	chunks := sqliteSchemaChunks(t,
		`CREATE TABLE sqlite3_settings (key TEXT PRIMARY KEY, value TEXT)`,
		`CREATE TABLE counters (id INTEGER PRIMARY KEY AUTOINCREMENT)`, // creates sqlite_sequence
	)
	if _, ok := chunkByPathSuffix(chunks, "/sqlite3_settings"); !ok {
		t.Errorf("user table sqlite3_settings missing")
	}
	if _, ok := chunkByPathSuffix(chunks, "/sqlite_sequence"); ok {
		t.Errorf("internal table sqlite_sequence indexed")
	}
}

// SQLite identifiers are case-insensitive: REFERENCES users names the table
// declared as Users, so the FK resolves to its real PK and the parent lists
// the inbound edge.
func TestSQLiteForeignKey_ParentNameCaseInsensitive(t *testing.T) {
	chunks := sqliteSchemaChunks(t,
		`CREATE TABLE Users (user_id INTEGER PRIMARY KEY, email TEXT)`,
		`CREATE TABLE orders (id INTEGER PRIMARY KEY, owner INTEGER REFERENCES users)`,
	)
	o, _ := chunkByPathSuffix(chunks, "/orders")
	if !strings.Contains(o.Text, "owner  integer  → users(user_id)") {
		t.Errorf("FK target should be the parent's real PK:\n%s", o.Text)
	}
	u, _ := chunkByPathSuffix(chunks, "/Users")
	if !strings.Contains(u.Text, "FK referenced by: orders(owner)") {
		t.Errorf("parent should list its inbound FK:\n%s", u.Text)
	}
}
