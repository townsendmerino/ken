package db

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

// TestWithSampleRecover confirms a panic in fn is caught + logged (audit
// §26) rather than propagating (which would crash ken-mcp), and that the
// happy path runs fn normally.
func TestWithSampleRecover(t *testing.T) {
	buf := &bytes.Buffer{}
	opts := Options{LogWriter: buf}

	ran := false
	withSampleRecover(opts, "ok_table", func() { ran = true })
	if !ran {
		t.Error("withSampleRecover should run fn on the happy path")
	}

	// A panic must be swallowed and logged, not propagated.
	withSampleRecover(opts, "bad_table", func() { panic("boom") })
	if !strings.Contains(buf.String(), "bad_table") || !strings.Contains(buf.String(), "boom") {
		t.Errorf("panic should be logged with table label + value; got %q", buf.String())
	}
}

// rows.Values() hands formatCell pgx's own decoded types. Each cell here is
// decoded from PostgreSQL's text form through pgx's type map, exactly as
// Values() decodes it, and must render back as that SQL text rather than as
// a Go struct or byte-array dump.
func TestFormatCell_PgxDecodedValues(t *testing.T) {
	m := pgtype.NewMap()
	cases := []struct {
		oid        uint32
		text, want string
	}{
		{pgtype.NumericOID, "12.50", "12.50"},
		{pgtype.NumericOID, "-0.0001", "-0.0001"},
		{pgtype.UUIDOID, "6ba7b810-9dad-11d1-80b4-00c04fd430c8", "6ba7b810-9dad-11d1-80b4-00c04fd430c8"},
		{pgtype.IntervalOID, "1 day 02:00:00", "1 day 02:00:00"},
		{pgtype.TimeOID, "13:45:00", "13:45:00.000000"},
		{pgtype.TextOID, "hello", "hello"},
		{pgtype.Int8OID, "42", "42"},
		{pgtype.BoolOID, "true", "true"},
	}
	for _, tc := range cases {
		typ, ok := m.TypeForOID(tc.oid)
		if !ok {
			t.Fatalf("no pgtype for oid %d", tc.oid)
		}
		v, err := typ.Codec.DecodeValue(m, tc.oid, pgtype.TextFormatCode, []byte(tc.text))
		if err != nil {
			t.Fatalf("decode %q: %v", tc.text, err)
		}
		if got := formatCell(v); got != tc.want {
			t.Errorf("oid %d: formatCell(%T) = %q, want %q", tc.oid, v, got, tc.want)
		}
	}
}

func TestFormatCell_Scalars(t *testing.T) {
	ts := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	cases := []struct {
		in   any
		want string
	}{
		{nil, "NULL"},
		{[]byte{0, 1, 2}, "<3 bytes>"},
		{"x", "x"},
		{int64(7), "7"},
		{ts, ts.String()},
		{pgtype.Numeric{}, "NULL"}, // Valid=false
	}
	for _, c := range cases {
		if got := formatCell(c.in); got != c.want {
			t.Errorf("formatCell(%#v) = %q, want %q", c.in, got, c.want)
		}
	}
}
