package structural

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// buildFromFiles writes files into a temp dir and builds the structural
// index over it.
func buildFromFiles(t *testing.T, files map[string]string) *Index {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ix, err := Build(dir)
	if err != nil {
		t.Fatal(err)
	}
	return ix
}

// fixFixtures are the sources the tests below build over. Their Arm B
// labels are pinned in TestEnrichLabel_FixturesPinned.
var fixFixtures = map[string]string{
	"invoice.rb": `class Invoice
  def total
    1
  end
end
`,
	"foo.rs": `use std::collections::{HashMap, HashSet as HS};
use std::io::{self, prelude::{Read, Write as W}};

pub struct Foo { x: u8 }

impl Foo {
    pub fn bar(&self) -> u8 { compute(self.x) }
}

impl Display for Bar {
    fn fmt(&self) { render(); }
}
`,
	"widget.cpp": `#include "widget.h"

class Fwd;

void Widget::draw() {
    paint();
}

Widget::Widget() { setup(); }
`,
	"acct.swift": `class Account {
    func a() {}
}

extension Account {
    func extra() { helperX() }
}
`,
	"Color.java": `enum Color {
    RED;
    int code() { return compute(); }
    Color() { setup(); }
}
`,
	"point.h": `struct point { int x, y; };

typedef struct { int a; } anon_t;

typedef struct named_s { int b; } named_t;

struct shape { int n; } default_shape;
`,
	"use.c": `#include "point.h"

static const struct ops default_ops = { 0 };

struct point *make(struct point *src);

int area(void) {
    struct point q;
    struct other *o = get_other();
    return compute(q.x);
}
`,
	"fwd.hpp": `class Widget;
void render(Widget *w);
`,
	"a.dart": `import 'dart:async';

class Account extends Base {
  final int id;
  Account(this.id);
  Account.named(int x) : id = x {
    init(x);
  }

  Future<void> deposit(int amount) async {
    validate(amount);
    if (amount < 0) throw ArgumentError('neg');
    await repo.save(this);
  }

  int get balance => compute();
}

void topLevel() {
  helper();
  throw StateError('x');
}

mixin Loggable { void log2() { emit(); } }
`,
	"alias.go": `package alias

import "strings"

type Builder = strings.Builder

type (
	ID   = string
	Pair struct{ a, b int }
)

func Use() { strings.ToUpper("x") }
`,
}

// Outline lists every method the extractor recorded, including those it
// did not also put in ClassDef.Methods: Ruby methods, Rust impl methods,
// C++ out-of-line methods, Swift extension methods, Java enum members.
// A method whose class is declared in another file goes under a class
// entry with no lines.
func TestOutline_ListsMethodsMissingFromClassMethods(t *testing.T) {
	ix := buildFromFiles(t, fixFixtures)
	type entry struct {
		name, container string
		kind            DefinitionKind
		start           int
	}
	for file, want := range map[string][]entry{
		"invoice.rb": {{"Invoice", "", DefinitionKindClass, 1}, {"total", "Invoice", DefinitionKindFunction, 2}},
		"foo.rs": {
			{"Foo", "", DefinitionKindClass, 4}, {"bar", "Foo", DefinitionKindFunction, 7},
			{"Bar", "", DefinitionKindClass, 0}, {"fmt", "Bar", DefinitionKindFunction, 11},
		},
		"widget.cpp": {
			{"Widget", "", DefinitionKindClass, 0},
			{"draw", "Widget", DefinitionKindFunction, 5},
			{"Widget", "Widget", DefinitionKindFunction, 9},
		},
		"acct.swift": {{"Account", "", DefinitionKindClass, 1}, {"a", "Account", DefinitionKindFunction, 2}, {"extra", "Account", DefinitionKindFunction, 6}},
		"Color.java": {{"Color", "", DefinitionKindClass, 1}, {"code", "Color", DefinitionKindFunction, 3}, {"Color", "Color", DefinitionKindFunction, 4}},
	} {
		var got []entry
		for _, e := range ix.Outline(file) {
			got = append(got, entry{e.Name, e.Container, e.Kind, e.StartLine})
		}
		if !slices.Equal(got, want) {
			t.Errorf("Outline(%s) =\n  %v\nwant\n  %v", file, got, want)
		}
	}
}

// In C and C++ only a class/struct/union with a body defines a type: a
// bodiless use (`struct point q;`, `static struct ops x = {…};`, a
// parameter) or a forward declaration (`class Widget;`) is not a
// definition. A typedef'd anonymous struct takes the typedef's name, and a
// struct defined inside a declaration is still a definition.
func TestExtractCpp_OnlyABodyDefinesAType(t *testing.T) {
	ix := buildFromFiles(t, fixFixtures)
	for name, want := range map[string][]string{
		"point":   {"point.h"},
		"anon_t":  {"point.h"},
		"named_s": {"point.h"},
		"shape":   {"point.h"},
		"ops":     nil,
		"other":   nil,
		"Fwd":     nil,
	} {
		var got []string
		for _, d := range ix.Definition(name) {
			if d.Kind == DefinitionKindClass {
				got = append(got, d.File)
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("class definitions of %s = %v, want %v", name, got, want)
		}
	}
	// A forward declaration in one file and a use of the type elsewhere
	// leave Widget with no class definition at all here.
	for _, d := range ix.Definition("Widget") {
		if d.Kind == DefinitionKindClass {
			t.Errorf("Widget has a class definition at %s:%d; only a forward declaration and out-of-line methods are indexed", d.File, d.Line)
		}
	}
}

// A Dart function's body is the sibling after its signature: the span
// covers it, and calls in it name the function as their caller.
func TestExtractDart_SpanCoversBodyAndCallsNameTheirCaller(t *testing.T) {
	ix := buildFromFiles(t, fixFixtures)
	for _, d := range ix.Definition("topLevel") {
		if d.Line != 19 || d.EndLine != 22 {
			t.Errorf("Definition(topLevel) span = %d-%d, want 19-22", d.Line, d.EndLine)
		}
	}
	for _, d := range ix.Definition("Account.deposit") {
		if d.Line != 10 || d.EndLine != 14 {
			t.Errorf("Definition(Account.deposit) span = %d-%d, want 10-14", d.Line, d.EndLine)
		}
	}
	if got := ix.Callees("topLevel"); len(got) != 1 || got[0].Name != "helper" || got[0].Line != 20 {
		t.Errorf("Callees(topLevel) = %+v, want the helper call at line 20", got)
	}
	if syms, _ := ix.SymbolsAt("a.dart", 11); len(syms) < 2 || syms[0].QName != "Account.deposit" || syms[len(syms)-1].Name != "Account" {
		t.Errorf("SymbolsAt(a.dart, 11) = %+v, want Account.deposit then Account", syms)
	}
	for callee, caller := range map[string]string{
		"helper":   "topLevel",
		"validate": "Account.deposit",
		"save":     "Account.deposit",
		"init":     "Account.Account",
		"emit":     "Loggable.log2",
	} {
		sites := ix.Callers(callee)
		if len(sites) != 1 || len(sites[0].Calls) != 1 || sites[0].Calls[0].Caller != caller {
			t.Errorf("Callers(%s) = %+v, want one call in %s", callee, sites, caller)
		}
	}
}

// A Go type alias, alone or in a grouped declaration, is a type definition.
func TestExtractGo_TypeAliasIsADefinition(t *testing.T) {
	ix := buildFromFiles(t, fixFixtures)
	for name, line := range map[string]int{"Builder": 5, "ID": 8, "Pair": 9} {
		got := ix.Definition(name)
		if len(got) != 1 || got[0].Kind != DefinitionKindClass || got[0].Line != line {
			t.Errorf("Definition(%s) = %+v, want a class at alias.go:%d", name, got, line)
		}
	}
}

// In a grouped Rust use, the names come from the list; the path before it
// binds nothing.
func TestExtractRust_GroupedUseBindsOnlyTheList(t *testing.T) {
	ix := buildFromFiles(t, fixFixtures)
	got := ix.File("foo.rs").Imports
	want := []string{"HashMap", "HS", "Read", "W"}
	if !slices.Equal(got, want) {
		t.Errorf("Imports = %q, want %q", got, want)
	}
	if refs := ix.References("collections"); len(refs) != 0 {
		t.Errorf("References(collections) = %+v, want none", refs)
	}
}

// The fixes above change classes, spans, callers' enclosing symbols and
// imports, none of which the Arm B label reads. This pins each fixture's
// label to what it was before them, byte for byte.
func TestEnrichLabel_FixturesPinned(t *testing.T) {
	want := map[string]string{
		"Color.java": "# ken: func: code | calls: compute, setup\n",
		"a.dart":     "# ken: func: deposit | calls: init, validate, save, compute, helper, emit | raises: ArgumentError, StateError\n",
		"acct.swift": "# ken: func: a | calls: helperX\n",
		"alias.go":   "# ken: func: Use | calls: ToUpper\n",
		"foo.rs":     "# ken: func: bar | calls: compute, render\n",
		"fwd.hpp":    "# ken: func: render\n",
		"invoice.rb": "# ken: func: total\n",
		"point.h":    "",
		"use.c":      "# ken: func: make | calls: get_other, compute\n",
		"widget.cpp": "# ken: func: draw | calls: paint, setup\n",
	}
	for file, src := range fixFixtures {
		fs := ExtractFile(file, []byte(src))
		got := ""
		if fs != nil {
			got = EnrichFromFileStruct(fs, EnrichOptions{})
		}
		if w, ok := want[file]; !ok || got != w {
			t.Errorf("label(%s) = %q, want %q", file, got, w)
		}
	}
}
