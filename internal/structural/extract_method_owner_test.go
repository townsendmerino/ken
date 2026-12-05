package structural

import (
	"testing"
)

// labelChange is one fixture's Arm B label as the extractor gives it
// (after) and as it reads when the structural facts under it are wrong
// (before), with changed saying whether the two differ. before is
// documentation: checkLabels compares the extractor with after, and
// checks before against after only for agreement with changed.
type labelChange struct {
	file, before, after string
	changed             bool
}

// checkLabels builds each fixture's label and compares it with after.
func checkLabels(t *testing.T, fixtures map[string]string, table []labelChange) {
	t.Helper()
	for _, c := range table {
		src, ok := fixtures[c.file]
		if !ok {
			t.Errorf("no fixture %s", c.file)
			continue
		}
		fs := ExtractFile(c.file, []byte(src))
		got := ""
		if fs != nil {
			got = EnrichFromFileStruct(fs, EnrichOptions{})
		}
		if got != c.after {
			t.Errorf("label(%s) = %q, want %q", c.file, got, c.after)
		}
		if c.changed == (c.before == c.after) {
			t.Errorf("label(%s): before %q and after %q contradict changed=%v", c.file, c.before, c.after, c.changed)
		}
	}
}

var methodOwnerFixtures = map[string]string{
	"stack.go":  "package stack\n\ntype Stack[T any] struct{ items []T }\n\nfunc (s *Stack[T]) Push(v T) { grow() }\n\nfunc (s Stack[T]) Len() int { return count() }\n\nfunc New[T any]() *Stack[T] { return alloc() }\n",
	"widget.cc": "void ui::Widget::draw() {\n    paint();\n}\n\ntemplate <class T> void Box<T>::put(T v) {\n    store(v);\n}\n",
}

// A Go method's receiver type is found through a pointer to a generic type.
func TestExtractGo_PointerToGenericReceiver(t *testing.T) {
	ix := buildFromFiles(t, methodOwnerFixtures)
	for q, line := range map[string]int{"Stack.Push": 5, "Stack.Len": 7} {
		got := ix.Definition(q)
		if len(got) != 1 || got[0].Line != line || got[0].Kind != DefinitionKindMethod {
			t.Errorf("Definition(%s) = %+v, want the method at stack.go:%d", q, got, line)
		}
	}
	if sites := ix.Callers("grow"); len(sites) != 1 || len(sites[0].Calls) != 1 || sites[0].Calls[0].Caller != "Stack.Push" {
		t.Errorf("Callers(grow) = %+v, want one call in Stack.Push", sites)
	}
}

// A C++ method defined out of line belongs to the innermost scope's class:
// `ui::Widget::draw` to Widget, `Box<T>::put` to Box.
func TestExtractCpp_OutOfLineMethodClass(t *testing.T) {
	ix := buildFromFiles(t, methodOwnerFixtures)
	for q, line := range map[string]int{"Widget.draw": 1, "Box.put": 5} {
		got := ix.Definition(q)
		if len(got) != 1 || got[0].Line != line {
			t.Errorf("Definition(%s) = %+v, want the method at widget.cc:%d", q, got, line)
		}
	}
	for _, fn := range ix.File("widget.cc").Functions {
		if !fn.IsMethod || (fn.EnclosingClass != "Widget" && fn.EnclosingClass != "Box") {
			t.Errorf("function %+v, want a method of Widget or Box", fn)
		}
	}
}

func TestEnrichLabel_MethodOwner(t *testing.T) {
	checkLabels(t, methodOwnerFixtures, []labelChange{
		{"stack.go", "# ken: func: Push | calls: grow, count, alloc\n", "# ken: func: New | calls: grow, count, alloc\n", true},
		{"widget.cc", "# ken: func: put | calls: paint, store\n", "# ken: func: draw | calls: paint, store\n", true},
	})
}
