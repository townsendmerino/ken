package structural

import (
	"slices"
	"testing"
)

var classKindFixtures = map[string]string{
	"repo.ts":       "abstract class Repo {\n  find() { return look(); }\n}\n",
	"single.kt":     "class Svc {\n    fun x() {}\n}\nobject Single { fun only() { once() } }\n",
	"color.kt":      "enum class Color {\n    RED, GREEN;\n    fun code(): Int { return compute() }\n}\n",
	"status.php":    "<?php\nenum Status: string {\n    case A = 'a';\n    public function label(): string { return fmt(); }\n}\n",
	"Anon.java":     "class Outer {\n  void m() {\n    Runnable r = new Runnable() {\n      public void run() { work(); }\n    };\n  }\n}\n",
	"Adapters.java": "class Adapters {\n  Adapters() { init(); }\n  static final Runnable R = new Runnable() {\n    public void run() { work(); }\n  };\n}\n",
	"anon.php":      "<?php\nclass Outer {\n  function m() {\n    $x = new class {\n      function run() { work(); }\n    };\n  }\n}\n",
	"throw.ts":      "function f() {\n  throw new errors.NotFound('x');\n}\n",
	"raise.rb":      "def f\n  raise Errors::NotFound.new('x')\nend\n",
	"gen.ts":        "function* gen() {\n  yield step();\n}\n",
	"gen.js":        "function* gen() {\n  yield step();\n}\n",
}

// A TypeScript abstract class, a one-line Kotlin object (which the grammar
// parses as an infix expression), a Kotlin enum class and a PHP enum are
// classes, and their functions are their methods.
func TestExtract_ClassKindsHoldTheirMethods(t *testing.T) {
	ix := buildFromFiles(t, classKindFixtures)
	for q, file := range map[string]string{"Repo.find": "repo.ts", "Single.only": "single.kt", "Color.code": "color.kt", "Status.label": "status.php"} {
		if got := ix.Definition(q); len(got) != 1 || got[0].File != file {
			t.Errorf("Definition(%s) = %+v, want the method in %s", q, got, file)
		}
	}
	for _, name := range []string{"Repo", "Single", "Color", "Status"} {
		if got := ix.Definition(name); len(got) == 0 || got[0].Kind != DefinitionKindClass {
			t.Errorf("Definition(%s) = %+v, want the class", name, got)
		}
	}
	if sites := ix.Callers("compute"); len(sites) != 1 || sites[0].Calls[0].Caller != "Color.code" {
		t.Errorf("Callers(compute) = %+v, want a call in Color.code", sites)
	}
}

// A method of an anonymous class belongs to no class, not to the class
// around it, and is still a method: in a field initializer it is not the
// file's top-level function.
func TestExtract_AnonymousClassMethodsHaveNoClass(t *testing.T) {
	ix := buildFromFiles(t, classKindFixtures)
	if got := ix.Definition("Outer.run"); len(got) != 0 {
		t.Errorf("Definition(Outer.run) = %+v, want none", got)
	}
	if got := ix.Definition("Adapters.run"); len(got) != 0 {
		t.Errorf("Definition(Adapters.run) = %+v, want none", got)
	}
	got := ix.Definition("run")
	if len(got) != 3 {
		t.Errorf("Definition(run) = %+v, want the three anonymous-class methods", got)
	}
	for _, d := range got {
		if d.Kind != DefinitionKindMethod {
			t.Errorf("Definition(run) %+v: an anonymous class's method is still a method", d)
		}
	}
}

// Raises of a qualified class and generator functions are recorded.
func TestExtract_QualifiedRaisesAndGenerators(t *testing.T) {
	for file, want := range map[string][]string{"throw.ts": {"NotFound"}, "raise.rb": {"NotFound"}} {
		if got := ExtractFile(file, []byte(classKindFixtures[file])).Raises; !slices.Equal(got, want) {
			t.Errorf("%s raises = %q, want %q", file, got, want)
		}
	}
	for _, file := range []string{"gen.ts", "gen.js"} {
		fs := ExtractFile(file, []byte(classKindFixtures[file]))
		if len(fs.Functions) != 1 || fs.Functions[0].Name != "gen" || fs.Functions[0].EndLine != 3 {
			t.Errorf("%s functions = %+v, want gen on lines 1-3", file, fs.Functions)
		}
		if len(fs.CallRefs) != 1 || fs.CallRefs[0].EnclosingSymbol != "gen" {
			t.Errorf("%s calls = %+v, want step called from gen", file, fs.CallRefs)
		}
	}
}

func TestEnrichLabel_ClassKinds(t *testing.T) {
	checkLabels(t, classKindFixtures, []labelChange{
		{"repo.ts", "# ken: func: find | calls: look\n", "# ken: func: find | calls: look\n", false},
		{"single.kt", "# ken: func: only | calls: once\n", "# ken: func: x | calls: once\n", true},
		{"color.kt", "", "# ken: func: code | calls: compute\n", true},
		{"status.php", "# ken: func: label | calls: fmt\n", "# ken: func: label | calls: fmt\n", false},
		{"Anon.java", "# ken: func: m | calls: Runnable, work\n", "# ken: func: m | calls: Runnable, work\n", false},
		{"anon.php", "# ken: func: m | calls: work\n", "# ken: func: m | calls: work\n", false},
		{"Adapters.java", "# ken: func: Adapters | calls: init, Runnable, work\n", "# ken: func: Adapters | calls: init, Runnable, work\n", false},
		{"throw.ts", "# ken: func: f\n", "# ken: func: f | raises: NotFound\n", true},
		{"raise.rb", "# ken: func: f\n", "# ken: func: f | raises: NotFound\n", true},
		{"gen.ts", "# ken: calls: step\n", "# ken: func: gen | calls: step\n", true},
		{"gen.js", "# ken: calls: step\n", "# ken: func: gen | calls: step\n", true},
	})
}
