package structural

import (
	"slices"
	"testing"
)

var nestingFixtures = map[string]string{
	"acct.dart":    "class Account {\n  void deposit(int amount) {\n    validate(amount);\n  }\n}\n\nvoid topLevel() {\n  helper();\n}\n",
	"nested.py":    "class Foo:\n    def m(self):\n        def local():\n            go()\n        local()\n",
	"nested.kt":    "class Foo {\n    fun m() {\n        fun local() { go() }\n        local()\n    }\n}\n",
	"nested.scala": "class Foo {\n  def m(): Unit = {\n    def local(): Unit = go()\n    local()\n  }\n}\n",
	"nested.rs":    "struct Foo;\nimpl Foo {\n    fn m(&self) {\n        fn local() { go(); }\n        local();\n    }\n}\n",
	"nested.swift": "class Foo {\n    func m() {\n        func local() { go() }\n        local()\n    }\n}\n",
	"nested.dart":  "class Foo {\n  void m() {\n    void local() { go(); }\n    local();\n  }\n}\n",
	"nested.ts":    "class Foo {\n  m() {\n    function local() { go(); }\n    local();\n  }\n}\n",
}

// Each Dart function is recorded once, with its class.
func TestExtractDart_ClassBodyWalkedOnce(t *testing.T) {
	var got []string
	for _, fn := range ExtractFile("acct.dart", []byte(nestingFixtures["acct.dart"])).Functions {
		got = append(got, qualifySymbol(fn.EnclosingClass, fn.Name))
	}
	if want := []string{"Account.deposit", "topLevel"}; !slices.Equal(got, want) {
		t.Errorf("Dart functions = %v, want %v", got, want)
	}
}

// A function defined inside a method is not a method of the class: no
// Foo.local, and calls in it name local as their caller.
func TestExtract_NestedFunctionIsNotAMethod(t *testing.T) {
	ix := buildFromFiles(t, nestingFixtures)
	if got := ix.Definition("Foo.local"); len(got) != 0 {
		t.Errorf("Definition(Foo.local) = %+v, want none", got)
	}
	for file := range nestingFixtures {
		if file == "acct.dart" {
			continue
		}
		for _, fn := range ix.File(file).Functions {
			if fn.Name == "local" && (fn.IsMethod || fn.EnclosingClass != "") {
				t.Errorf("%s: local = %+v, want a plain function", file, fn)
			}
		}
	}
	for _, site := range ix.Callers("go") {
		for _, c := range site.Calls {
			if c.Caller != "local" {
				t.Errorf("%s: go called from %q, want local", site.File, c.Caller)
			}
		}
	}
}

// The label names a file's first top-level function; a function nested in
// another one is not top-level.
func TestEnrichLabel_Nesting(t *testing.T) {
	same := "# ken: func: m | calls: go, local\n"
	checkLabels(t, nestingFixtures, []labelChange{
		{"acct.dart", "# ken: func: deposit | calls: validate, helper\n", "# ken: func: topLevel | calls: validate, helper\n", true},
		{"nested.py", same, same, false},
		{"nested.kt", same, same, false},
		{"nested.scala", same, same, false},
		{"nested.rs", same, same, false},
		{"nested.swift", same, same, false},
		{"nested.dart", same, same, false},
		{"nested.ts", "# ken: func: local | calls: go, local\n", same, true},
	})
}
