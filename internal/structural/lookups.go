package structural

import (
	pathpkg "path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
)

// ReferenceKind tags the syntactic context of a reference. Track 2 v0
// returns reference sites without distinguishing kinds in the wire
// format, but the kind is carried internally so future tooling (e.g.
// a Track 2 `callers` tool that filters to ReferenceKindCall) can
// build on the same index.
//
// Tree-sitter-grade: we identify the kind by the parse-tree context
// at the reference site, NOT by type analysis. A call to `parse` and
// a use of `parse` as a function argument are both ReferenceKindCall
// or ReferenceKindName respectively — same name, different syntactic
// contexts, no resolution that this `parse` is the same function as
// any specific definition.
type ReferenceKind uint8

const (
	// ReferenceKindUnknown is the zero value — every concrete
	// reference has a more specific kind.
	ReferenceKindUnknown ReferenceKind = iota

	// ReferenceKindCall: identifier appears as the callee of a
	// call expression (`foo(...)` or `obj.foo(...)`'s leaf
	// `foo`). Captured by the extractor's `case "call"` handling.
	ReferenceKindCall

	// ReferenceKindImport: identifier is brought into local scope
	// by an import statement (`import X`, `from m import X as Y`
	// where the bound name is Y).
	ReferenceKindImport

	// ReferenceKindRaise: identifier appears as the exception
	// class in a raise statement.
	ReferenceKindRaise

	// ReferenceKindAnnotation: identifier appears in a type
	// annotation (parameter type, return type). Stage 8 v0 does
	// NOT capture annotation references — left for a future
	// expansion of the extractor.
	ReferenceKindAnnotation

	// ReferenceKindName: bare identifier in code (variable
	// reference, function argument, etc.). Stage 8 v0 does NOT
	// systematically capture these — too noisy without scope
	// analysis. Reserved for a future pass.
	ReferenceKindName
)

// Reference is one location in the corpus where a name appears in a
// recognized syntactic context (call, import, raise). Returned by
// Index.References for the Track 2 `references` MCP tool.
//
// File is the path relative to the corpus root the index was built
// over. Kind is the syntactic context the reference was found in.
// There is one Reference per (File, Kind).
type Reference struct {
	File string
	Kind ReferenceKind

	// Lines is, for a ReferenceKindCall reference, the lines of the
	// calls in File, ascending, each once — the same lines as the
	// matching CallSite.Calls. It is nil for imports and raises: the
	// extractors don't record where those occur.
	Lines []int
}

// References returns every recognized reference to name across the
// indexed corpus. Tree-sitter-grade: returns all syntactic
// occurrences in the categories the extractor captures (calls +
// imports + raises in Stage 8 v0). Sorted by file then kind for
// stable iteration.
//
// Distinct names with identical spelling (e.g. `parse` defined in
// two different modules) collapse into a single result list — name
// resolution is not type-aware. The MCP tool description must say so.
func (ix *Index) References(name string) []Reference {
	var out []Reference

	// Call sites — the same matching as Callers, qualified names included.
	for _, c := range ix.Callers(name) {
		var lines []int
		for _, call := range c.Calls {
			if len(lines) == 0 || lines[len(lines)-1] != call.Line {
				lines = append(lines, call.Line)
			}
		}
		out = append(out, Reference{File: c.File, Kind: ReferenceKindCall, Lines: lines})
	}

	// Import + raise sites — walk per-file metadata. Imports and
	// raises are infrequent enough that a linear scan is fine for
	// a 14k-file corpus (sub-ms in practice).
	for path, fs := range ix.files {
		if slices.Contains(fs.Imports, name) {
			out = append(out, Reference{File: path, Kind: ReferenceKindImport})
		}
		if slices.Contains(fs.Raises, name) {
			out = append(out, Reference{File: path, Kind: ReferenceKindRaise})
		}
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].File != out[j].File {
			return out[i].File < out[j].File
		}
		return out[i].Kind < out[j].Kind
	})
	return out
}

// DefinitionSite is one location where a name (function, class, or
// method) is defined. Returned by Index.Definition for the Track 2
// `definition` MCP tool.
//
// For methods (Kind == DefinitionKindMethod), QName carries the
// qualified Type.method form (e.g. "User.Login") so the agent can
// disambiguate when the same bare method name lives on multiple
// types. For top-level functions and classes, QName is empty (the
// bare name uniquely identifies the definition within a file).
type DefinitionSite struct {
	File  string
	Kind  DefinitionKind
	QName string // qualified Type.method name; empty for non-methods
	// Line is the 1-based line the definition starts on, or 0 when the
	// extractor didn't record a span. Lets an agent chain `definition`
	// straight into `find_related` (which needs a line) without a
	// read-the-file round-trip in between.
	Line int

	// EndLine is the declaration's last line, inclusive, or 0 when the
	// extractor didn't record a span. [Line, EndLine] is the
	// declaration node as tree-sitter reports it (see "Spans" in the package doc).
	EndLine int

	// DocLine is, for Go, the first line of the comment block directly
	// above the declaration (no blank line between), else equal to
	// Line. 0 for other languages.
	DocLine int
}

// span is a definition's recorded lines; the zero value means "not
// recorded".
type span struct {
	start, end, doc int
}

func funcSpan(f FuncDef) span   { return span{f.StartLine, f.EndLine, f.DocLine} }
func classSpan(c ClassDef) span { return span{c.StartLine, c.EndLine, c.DocLine} }

// defSpan returns the span of the definition named `name` of `kind` in fs,
// or the zero span if fs is nil, the span wasn't recorded, or no match is
// found. For methods, enclosingClass narrows to a specific class ("" matches
// any). `name` is the bare name (for a method, the method name, not the
// qualified Type.method form). For a class it prefers a ClassDef with a
// recorded span over a Go method-grouping shell of the same name.
func defSpan(fs *FileStruct, name string, kind DefinitionKind, enclosingClass string) span {
	if fs == nil {
		return span{}
	}
	if kind == DefinitionKindClass {
		var found span
		for _, c := range fs.Classes {
			if c.Name == name {
				if c.StartLine > 0 {
					return classSpan(c)
				}
				found = classSpan(c)
			}
		}
		return found
	}
	for _, f := range fs.Functions {
		if f.Name != name {
			continue
		}
		if kind == DefinitionKindMethod && !f.IsMethod {
			continue
		}
		if kind == DefinitionKindFunction && f.IsMethod {
			continue
		}
		if enclosingClass != "" && f.EnclosingClass != enclosingClass {
			continue
		}
		return funcSpan(f)
	}
	return span{}
}

// DefinitionKind tags what kind of definition was found at a site.
type DefinitionKind uint8

const (
	// DefinitionKindUnknown is the zero value.
	DefinitionKindUnknown DefinitionKind = iota
	// DefinitionKindFunction: a top-level function (no receiver
	// type / no enclosing class).
	DefinitionKindFunction
	// DefinitionKindClass: a class (Python) or named type
	// (Go struct/interface/etc).
	DefinitionKindClass
	// DefinitionKindMethod: a method defined on a class/type.
	// Stage 8 v0+: methods are queryable by bare name OR
	// qualified Type.method form. A site returned with Method
	// kind carries the qualified form in DefinitionSite.QName.
	DefinitionKindMethod
)

// Definition returns the site(s) where the name is defined. Stage 8
// v0+ supports three lookup forms:
//
//   - Bare name like "Login": returns ALL definition sites — top-
//     level functions/classes with that name AND every method named
//     Login across the corpus's classes. Per-site Kind labels
//     distinguish (Function / Class / Method); for methods, QName
//     carries the "Type.method" form.
//   - Qualified name like "User.Login": returns ONLY the method
//     sites where the enclosing class is User and the method is
//     Login. The dotted form disambiguates when the same bare
//     method name exists on multiple types.
//   - Top-level type/function name: returns Function or Class sites
//     same as before; methods of unrelated types are NOT included
//     (the bare match is restricted to exact-name).
//
// Tree-sitter-grade: name-resolved, NOT type-resolved. Collisions
// across files (two unrelated classes both with a "User" type, two
// modules both defining a top-level "parse" function) return all
// matching sites in alphabetical-by-file order. Ordering does NOT
// reflect confidence; the agent reading the list cannot assume
// "first result is the right one." The MCP tool description spells
// this out.
func (ix *Index) Definition(name string) []DefinitionSite {
	// For qualified names ("Type.method"), only the methods map can
	// match — defs holds bare names. Short-circuit so we don't
	// accidentally pick up a top-level function or class whose
	// literal text happens to contain a dot (which can't happen in
	// any of Stage 8 v0's supported grammars, but is defensive).
	if indexOfDot(name) >= 0 {
		return ix.qualifiedDefinition(name)
	}

	// Bare name: merge top-level defs + method sites. Same file
	// may appear in both (e.g. file foo.go defines top-level
	// `Login()` AND class User with method Login). Dedup on
	// (File, Kind) so the response shows distinct kinds even when
	// they share a file; same (File, Kind) tuple at most once.
	type key struct {
		file string
		kind DefinitionKind
	}
	type siteInfo struct {
		qname string // qualified Type.method form; empty for non-methods
		span  span   // lines; zero if unrecorded
	}
	// Keyed on (file, kind) only — the line rides in the value so it doesn't
	// change the dedup identity (two same-name methods in one file still
	// collapse to one site, first wins).
	seen := make(map[key]siteInfo)
	var ordered []key

	// Top-level defs first. Kind is Function unless the file's
	// Classes table claims `name` as a class.
	for _, f := range ix.defs[name] {
		kind := DefinitionKindFunction
		if fs := ix.files[f]; fs != nil {
			for _, cls := range fs.Classes {
				if cls.Name == name {
					kind = DefinitionKindClass
					break
				}
			}
		}
		k := key{file: f, kind: kind}
		if _, dup := seen[k]; !dup {
			seen[k] = siteInfo{span: defSpan(ix.files[f], name, kind, "")}
			ordered = append(ordered, k)
		}
	}

	// Methods (bare-name lookup). The methods map under a bare
	// key holds files containing ≥1 method by that name; the
	// specific qualified form (which class's method) requires a
	// per-file walk of fs.Functions. Multiple classes in one
	// file can each have a method with this bare name — emit
	// one DefinitionSite per (file, class.method) pair so the
	// agent sees all of them.
	for _, f := range ix.methods[name] {
		fs := ix.files[f]
		if fs == nil {
			continue
		}
		for _, fn := range fs.Functions {
			if !fn.IsMethod || fn.Name != name {
				continue
			}
			// Could be a method whose qualified name is
			// "User.Login" with EnclosingClass="User". Emit
			// the qualified form so the agent can route a
			// follow-up call to a specific class's method.
			qname := name
			if fn.EnclosingClass != "" {
				qname = fn.EnclosingClass + "." + name
			}
			k := key{file: f, kind: DefinitionKindMethod}
			// Multiple methods with same bare name in the
			// same file collapse to one site (rare; would
			// require two classes in one file both defining
			// the same-named method). The first
			// EnclosingClass wins under that collision —
			// acceptable for v0; could split later.
			if _, dup := seen[k]; !dup {
				seen[k] = siteInfo{qname: qname, span: funcSpan(fn)}
				ordered = append(ordered, k)
			}
		}
	}

	if len(ordered) == 0 {
		return nil
	}

	// Stable alphabetical-by-file order. The MCP tool's response
	// emits this order so reads are reproducible across calls.
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].file != ordered[j].file {
			return ordered[i].file < ordered[j].file
		}
		return ordered[i].kind < ordered[j].kind
	})

	out := make([]DefinitionSite, 0, len(ordered))
	for _, k := range ordered {
		si := seen[k]
		out = append(out, DefinitionSite{
			File:    k.file,
			Kind:    k.kind,
			QName:   si.qname,
			Line:    si.span.start,
			EndLine: si.span.end,
			DocLine: si.span.doc,
		})
	}
	return out
}

// qualifiedDefinition resolves a dotted name (K14). The result is the union
// of:
//
//   - methods named exactly `name` ("Type.method", every language — the
//     pre-K14 behavior; Elixir-style dotted module names like
//     "MyApp.Account.deposit" match here too);
//   - for Go, "pkg.Name": a top-level function or type Name in a file whose
//     package clause is pkg;
//   - for Go, "pkg.Type.method": method on Type in a file of package pkg.
//
// Packages are matched by name, so two packages that share one (two
// `config` packages) both match; an external test package's name is its
// own (`pull_test`). Import aliases don't resolve. Other languages'
// module qualifiers (Python's `module.func`) aren't resolved. Sorted by
// file then kind; a site appears once.
func (ix *Index) qualifiedDefinition(name string) []DefinitionSite {
	var out []DefinitionSite
	seen := make(map[DefinitionSite]bool)
	add := func(s DefinitionSite) {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	method := func(file, qname, enclosing, leaf string) DefinitionSite {
		sp := defSpan(ix.files[file], leaf, DefinitionKindMethod, enclosing)
		return DefinitionSite{File: file, Kind: DefinitionKindMethod, QName: qname, Line: sp.start, EndLine: sp.end, DocLine: sp.doc}
	}

	last := strings.LastIndexByte(name, '.')
	for _, f := range ix.methods[name] {
		add(method(f, name, name[:last], name[last+1:]))
	}

	parts := strings.Split(name, ".")
	switch len(parts) {
	case 2: // pkg.Name
		pkg, leaf := parts[0], parts[1]
		for _, f := range ix.defs[leaf] {
			fs := ix.files[f]
			if fs == nil || fs.Package != pkg {
				continue
			}
			kind := DefinitionKindFunction
			for _, c := range fs.Classes {
				if c.Name == leaf && !isShell(c) {
					kind = DefinitionKindClass
					break
				}
			}
			sp := defSpan(fs, leaf, kind, "")
			add(DefinitionSite{File: f, Kind: kind, Line: sp.start, EndLine: sp.end, DocLine: sp.doc})
		}
	case 3: // pkg.Type.method
		pkg, qual := parts[0], parts[1]+"."+parts[2]
		for _, f := range ix.methods[qual] {
			if fs := ix.files[f]; fs != nil && fs.Package == pkg {
				add(method(f, qual, parts[1], parts[2]))
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].File != out[j].File {
			return out[i].File < out[j].File
		}
		return out[i].Kind < out[j].Kind
	})
	return out
}

// indexOfDot returns the index of the first '.' in s, or -1. Tiny
// helper kept here to avoid a strings import for a 4-line check.
func indexOfDot(s string) int {
	for i := 0; i < len(s); i++ {
		if s[i] == '.' {
			return i
		}
	}
	return -1
}

// OutlineEntry is one item in a file's structural outline. Functions
// and classes are emitted as top-level entries; methods of a class
// are emitted nested under their class with the class's Name set on
// the Container field. A method's Kind is DefinitionKindFunction (not
// DefinitionKindMethod, as Definition reports it); a non-empty
// Container is what marks it as a method.
type OutlineEntry struct {
	Name      string
	Kind      DefinitionKind
	Container string // for methods: enclosing class; for top-level: ""
	Params    []string

	// StartLine, EndLine are the entry's lines, 1-based inclusive — the
	// same span Definition reports for it (see "Spans" in the package doc). Both are
	// 0 when not recorded, and for a Go class entry that only groups
	// methods whose receiver type is declared in another file (a
	// "shell"): the type's own entry is in the file that declares it.
	StartLine int
	EndLine   int

	// DocLine is as DefinitionSite.DocLine: Go only, 0 elsewhere.
	DocLine int
}

// Outline returns the file's structural outline — every top-level
// function, every class, and every method of each class. Used by
// the Track 2 `outline` MCP tool to give an agent a structural
// overview without reading the file.
//
// Order: top-level entries appear in source order (the order the
// extractor populated fs.Functions / fs.Classes). Methods appear
// after their containing class in the order the extractor saw
// them.
//
// A method is listed once for every method FuncDef in fs.Functions,
// whether or not the extractor also put it in its ClassDef.Methods:
// Ruby classes, Rust impl blocks, C++ methods defined outside their
// class, Swift extensions and Java enum bodies record the method only
// in fs.Functions. Such a method goes under the class of its name whose
// span contains it, else the first class of that name in the file; when
// the file declares no class of that name (`impl Foo` or `void
// Foo::bar()` with Foo declared elsewhere), it goes under a class entry
// with no span, as Go methods of a type declared in another file do.
func (ix *Index) Outline(filePath string) []OutlineEntry {
	fs := ix.files[filePath]
	if fs == nil {
		return nil
	}
	var out []OutlineEntry

	// Walk in the order FileStruct stored them. For each top-level
	// function emit it directly. For a method (IsMethod=true)
	// skip — it'll be emitted via its containing class.
	for _, fn := range fs.Functions {
		if fn.IsMethod {
			continue
		}
		out = append(out, OutlineEntry{
			Name:      fn.Name,
			Kind:      DefinitionKindFunction,
			Params:    fn.Params,
			StartLine: fn.StartLine,
			EndLine:   fn.EndLine,
			DocLine:   fn.DocLine,
		})
	}

	// Pair each class's ClassDef.Methods with method FuncDefs (the k-th
	// method of a name in a class ↔ the k-th such FuncDef), marking the
	// FuncDefs used; the rest are placed after.
	q := methodQueue(fs)
	used := make([]bool, len(fs.Functions))
	listed := make([][]OutlineEntry, len(fs.Classes))
	for ci, cls := range fs.Classes {
		for _, m := range cls.Methods {
			sp := funcSpan(m)
			if i := q.next(cls.Name, m.Name); i >= 0 {
				used[i] = true
				sp = funcSpan(fs.Functions[i])
			}
			listed[ci] = append(listed[ci], methodEntry(cls.Name, m, sp))
		}
	}
	type orphanClass struct {
		name    string
		entries []OutlineEntry
	}
	var orphans []orphanClass
	for i, fn := range fs.Functions {
		if !fn.IsMethod || used[i] || fn.EnclosingClass == "" {
			continue // a method with no class name has nothing to go under
		}
		e := methodEntry(fn.EnclosingClass, fn, funcSpan(fn))
		if ci := methodHome(fs, fn); ci >= 0 {
			listed[ci] = append(listed[ci], e)
			continue
		}
		j := slices.IndexFunc(orphans, func(o orphanClass) bool { return o.name == fn.EnclosingClass })
		if j < 0 {
			orphans = append(orphans, orphanClass{name: fn.EnclosingClass})
			j = len(orphans) - 1
		}
		orphans[j].entries = append(orphans[j].entries, e)
	}

	for ci, cls := range fs.Classes {
		out = append(out, OutlineEntry{
			Name:      cls.Name,
			Kind:      DefinitionKindClass,
			StartLine: cls.StartLine,
			EndLine:   cls.EndLine,
			DocLine:   cls.DocLine,
		})
		out = append(out, listed[ci]...)
	}
	for _, o := range orphans {
		out = append(out, OutlineEntry{Name: o.name, Kind: DefinitionKindClass})
		out = append(out, o.entries...)
	}
	return out
}

// methodEntry is the outline entry of method m of class, with lines sp.
func methodEntry(class string, m FuncDef, sp span) OutlineEntry {
	return OutlineEntry{
		Name:      m.Name,
		Kind:      DefinitionKindFunction,
		Container: class,
		Params:    m.Params,
		StartLine: sp.start,
		EndLine:   sp.end,
		DocLine:   sp.doc,
	}
}

// methodHome returns the index in fs.Classes of the class method fn is
// listed under: the class named fn.EnclosingClass whose span contains fn,
// else the first class of that name; -1 when the file has none.
func methodHome(fs *FileStruct, fn FuncDef) int {
	first := -1
	for i, c := range fs.Classes {
		if c.Name != fn.EnclosingClass {
			continue
		}
		if first < 0 {
			first = i
		}
		if c.StartLine > 0 && fn.StartLine >= c.StartLine && fn.EndLine <= c.EndLine {
			return i
		}
	}
	return first
}

// SymbolSpan is one indexed symbol and its lines, as SymbolsAt returns it.
type SymbolSpan struct {
	Name      string         // bare name: "Size"
	QName     string         // "Model.Size" for a method, else Name
	Kind      DefinitionKind // function, class or method
	StartLine int            // 1-based, inclusive (see "Spans" in the package doc)
	EndLine   int
}

// SymbolsAt returns the indexed functions, methods and classes of filePath
// whose spans contain line, innermost (shortest span) first, and whether
// filePath is in the index at all — so a caller can tell file scope (ok,
// empty) from a file the index doesn't know (!ok). Spans are as recorded:
// a Go method is not nested in its type's span, so a line in it gives the
// method alone; a line in a Python method gives the method, then its
// class. Closures, lambdas and anonymous functions aren't indexed, so a
// line in one gives the named function around it. Symbols with no
// recorded span (a Go method-grouping shell) never match. Cost is
// proportional to the file's definitions.
func (ix *Index) SymbolsAt(filePath string, line int) ([]SymbolSpan, bool) {
	fs := ix.files[filePath]
	if fs == nil {
		return nil, false
	}
	out := []SymbolSpan{}
	if line < 1 {
		return out, true
	}
	for _, fn := range fs.Functions {
		if fn.StartLine == 0 || line < fn.StartLine || line > fn.EndLine {
			continue
		}
		s := SymbolSpan{Name: fn.Name, QName: fn.Name, Kind: DefinitionKindFunction, StartLine: fn.StartLine, EndLine: fn.EndLine}
		if fn.IsMethod {
			s.Kind = DefinitionKindMethod
			s.QName = qualifySymbol(fn.EnclosingClass, fn.Name)
		}
		out = append(out, s)
	}
	for _, c := range fs.Classes {
		if c.StartLine == 0 || line < c.StartLine || line > c.EndLine {
			continue
		}
		out = append(out, SymbolSpan{Name: c.Name, QName: c.Name, Kind: DefinitionKindClass, StartLine: c.StartLine, EndLine: c.EndLine})
	}
	// Innermost first: shortest span; then the later start; then a method
	// before a function before a class (one-line declarations that share a
	// line). Dart records a method both bare and qualified with one span:
	// keep the qualified one.
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if la, lb := a.EndLine-a.StartLine, b.EndLine-b.StartLine; la != lb {
			return la < lb
		}
		if a.StartLine != b.StartLine {
			return a.StartLine > b.StartLine
		}
		return kindOrder(a.Kind) < kindOrder(b.Kind)
	})
	return slices.CompactFunc(out, func(a, b SymbolSpan) bool {
		return a.Name == b.Name && a.StartLine == b.StartLine && a.EndLine == b.EndLine && a.Kind != DefinitionKindClass && b.Kind != DefinitionKindClass
	}), true
}

// kindOrder ranks kinds for SymbolsAt's tie-break: method, function, class.
func kindOrder(k DefinitionKind) int {
	switch k {
	case DefinitionKindMethod:
		return 0
	case DefinitionKindFunction:
		return 1
	default:
		return 2
	}
}

// methodQueueT hands out a file's method FuncDefs, as indexes into
// fs.Functions keyed by (class, method name), in the order fs.Functions
// recorded them. Most extractors build ClassDef.Methods with a separate
// pass that records no span, while the FuncDef in fs.Functions carries
// it; matching the k-th method of a name in a class to the k-th such
// FuncDef recovers it, and keeps overloads (Java, C#, C++) apart.
type methodQueueT map[[2]string][]int

func methodQueue(fs *FileStruct) methodQueueT {
	q := methodQueueT{}
	for i, fn := range fs.Functions {
		if fn.IsMethod {
			k := [2]string{fn.EnclosingClass, fn.Name}
			q[k] = append(q[k], i)
		}
	}
	return q
}

// next pops the next FuncDef index for (class, name), or -1.
func (q methodQueueT) next(class, name string) int {
	k := [2]string{class, name}
	s := q[k]
	if len(s) == 0 {
		return -1
	}
	q[k] = s[1:]
	return s[0]
}

// Symbols returns every top-level name (function or class) defined
// anywhere in the indexed corpus. Used by the Track 2 `symbols`
// tool when called with an empty path (list every top-level symbol)
// or via SymbolsInPath for a subdirectory filter. Sorted lexically
// for stable output.
func (ix *Index) Symbols() []string {
	out := make([]string, 0, len(ix.defs))
	for name := range ix.defs {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// SymbolsInPath returns the top-level names defined in files whose path
// starts with path: an exact file, a directory, or a plain string prefix
// that ends inside a file name ("pkg/residency" matches residency.go and
// residency_build.go). Empty path returns the same as Symbols(). Used by
// the Track 2 `symbols` tool for "what's defined under foo/bar/?".
func (ix *Index) SymbolsInPath(path string) []string {
	if path == "" || path == "." {
		return ix.Symbols()
	}
	matches := make(map[string]struct{})
	for name, files := range ix.defs {
		for _, f := range files {
			if strings.HasPrefix(f, path) {
				matches[name] = struct{}{}
				break
			}
		}
	}
	out := make([]string, 0, len(matches))
	for n := range matches {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// NearestDir returns the longest parent directory of path (with a trailing
// slash) that holds at least one indexed file, or "" for the repo root. It
// is for explaining a zero-match path argument.
func (ix *Index) NearestDir(path string) string {
	for dir := pathpkg.Dir(path); dir != "." && dir != "/" && dir != ""; dir = pathpkg.Dir(dir) {
		prefix := dir + "/"
		for f := range ix.files {
			if strings.HasPrefix(f, prefix) {
				return prefix
			}
		}
	}
	return ""
}

// FilesUnderPath returns every indexed file under the given path
// prefix. Used internally by SymbolsInPath and externally by the
// Track 2 outline tool when given a directory instead of a single
// file. Sorted by path.
func (ix *Index) FilesUnderPath(path string) []string {
	if path == "" || path == "." {
		out := make([]string, 0, len(ix.files))
		for p := range ix.files {
			out = append(out, p)
		}
		sort.Strings(out)
		return out
	}
	prefix := path
	if !strings.HasSuffix(prefix, "/") {
		prefix = prefix + "/"
	}
	var out []string
	for p := range ix.files {
		if strings.HasPrefix(p, prefix) || p == path {
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out
}

// NormalizePath canonicalizes a user-supplied path argument to the
// form the index stores: forward slashes, no leading "./", no
// trailing slash. Mirrors filepath.Clean behavior but always emits
// forward slashes regardless of OS — the MCP wire format and the
// index are both unix-shaped.
//
// TRUST BOUNDARY: this is a canonicalizer for index LOOKUP KEYS, not a
// path sanitizer. filepath.Clean does NOT strip a leading "../", so the
// result can still contain traversal segments. That is harmless today
// because every caller uses it only as an in-memory lookup key
// (Outline / SymbolsInPath / Symbol lookups), never to open a file — a
// "../../etc/passwd" argument simply matches no index key. If you ever
// use the result for filesystem access, add explicit containment checks
// first (reject paths that escape the corpus root); the name does not
// promise that guarantee.
func NormalizePath(p string) string {
	return strings.TrimPrefix(filepath.ToSlash(filepath.Clean(p)), "./")
}
