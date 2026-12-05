package structural

import (
	"strings"

	"github.com/odvcencio/gotreesitter"
)

// extractGo walks a tree-sitter-Go AST and fills FileStruct with the
// structural facts the M0d/M0e enrichment + Track 2 tools need:
//
//   - Functions: every function_declaration (top-level funcs) AND
//     every method_declaration. Methods have IsMethod=true and
//     EnclosingClass = receiver type name (the leaf name from
//     `func (u *User) Foo()` is "User").
//   - Classes (Go-flavored): every type_declaration whose body is
//     a struct_type or interface_type. Stored as ClassDef so the
//     Track 2 `outline` tool can render `type T struct{...}` and
//     `type T interface{...}` with their methods.
//   - Imports: bound local names from import_declaration. `import
//     "fmt"` binds "fmt"; `import f "fmt"` binds "f"; `import
//     . "fmt"` is treated as binding nothing distinctive (skipped).
//   - Calls: every distinct callee leaf name from call_expression.
//     `foo(...)` → "foo"; `obj.Bar(...)` → "Bar" (via
//     selector_expression's .field), with Receiver "obj" (the operand's
//     text). The Arm B label reads only the callee names.
//   - Package: the package clause's name (FileStruct.Package), for
//     package-qualified Definition lookups (`pkg.Func`).
//   - Raises: Go doesn't have a raise statement. `panic(err)` is
//     captured as a CALL of "panic" — uniform with Python's stop-
//     word filter; if "panic" feels noisy in the enrichment, the
//     stopword list can drop it. Same goes for the runtime/error
//     idioms (errors.New is captured as a call to "New").
//
// Tree-sitter-Go field-name invariants used here (see
// internal/structural/debug_go_test.go for the AST dump that
// established these):
//
//   - function_declaration: name (identifier), parameters
//     (parameter_list), result (type or parameter_list)
//   - method_declaration: receiver (parameter_list), name
//     (field_identifier), parameters, result
//   - parameter_list child: parameter_declaration with name +
//     type fields. Multiple names per type (a, b int) are
//     handled.
//   - type_declaration → type_spec: name (type_identifier),
//     type (struct_type / interface_type / ...)
//   - call_expression: function field (identifier or
//     selector_expression with .field for the leaf name)
//   - import_declaration → import_spec: path
//     (interpreted_string_literal), optional name (the alias)
//
// The walker is graceful on ERROR-recovered nodes — anything we
// don't recognize is skipped; the FileStruct just lacks that fact.
func extractGo(src []byte, root *gotreesitter.Node, lang *gotreesitter.Language, fs *FileStruct) {
	walkGo(src, root, lang, "", "", fs)
}

func walkGo(src []byte, n *gotreesitter.Node, lang *gotreesitter.Language, enclosingType, enclosingSymbol string, fs *FileStruct) {
	if n == nil {
		return
	}
	switch n.Type(lang) {
	case "function_declaration":
		fn := extractGoFunc(src, n, lang, "")
		fn.fillSpan(n)
		fn.DocLine = goDocLine(src, n)
		fs.Functions = append(fs.Functions, fn)
		// Recurse into the body so nested calls land in fs.CallRefs
		// attributed to this function.
		sym := qualifySymbol("", fn.Name)
		body := n.ChildByFieldName("body", lang)
		if body != nil {
			nc := body.NamedChildCount()
			for i := range nc {
				walkGo(src, body.NamedChild(i), lang, enclosingType, sym, fs)
			}
		}
	case "method_declaration":
		recvType := goReceiverType(src, n, lang)
		fn := extractGoFunc(src, n, lang, recvType)
		fn.fillSpan(n)
		fn.DocLine = goDocLine(src, n)
		fs.Functions = append(fs.Functions, fn)
		// Methods are also recorded under their receiver type in
		// Classes — same shape Python uses for class methods.
		// Append on first encounter; a type that appears in a
		// type_declaration AND has methods will already have a
		// ClassDef from the type_declaration arm — link the
		// method into that one. Use linkMethodToClass to dedupe.
		if recvType != "" {
			linkMethodToClass(fs, recvType, fn)
		}
		sym := qualifySymbol(recvType, fn.Name)
		body := n.ChildByFieldName("body", lang)
		if body != nil {
			nc := body.NamedChildCount()
			for i := range nc {
				walkGo(src, body.NamedChild(i), lang, recvType, sym, fs)
			}
		}
	case "type_declaration":
		// `type_declaration` may contain multiple `type_spec`
		// children (parenthesized form: `type (A int; B string)`).
		nc := n.NamedChildCount()
		for i := range nc {
			c := n.NamedChild(i)
			if c == nil {
				continue
			}
			// type_alias is `type A = B` (also inside a grouped `type ( … )`).
			if t := c.Type(lang); t == "type_spec" || t == "type_alias" {
				if cls := extractGoType(src, c, lang); cls.Name != "" {
					cls.fillSpan(c)
					cls.DocLine = goDocLine(src, c)
					ensureClass(fs, cls)
				}
			}
		}
	case "package_clause":
		nc := n.NamedChildCount()
		for i := range nc {
			if c := n.NamedChild(i); c != nil && c.Type(lang) == "package_identifier" {
				fs.Package = nodeText(src, c)
				break
			}
		}
	case "call_expression":
		if name := goCalleeName(src, n, lang); name != "" && !goIsBuiltinOrNoise(name) {
			fs.appendCall(name, goCallReceiver(src, n, lang), n, enclosingSymbol)
		}
		nc := n.NamedChildCount()
		fn := n.ChildByFieldName("function", lang)
		for i := range nc {
			c := n.NamedChild(i)
			if c != nil && fn != nil && c.StartByte() == fn.StartByte() && c.EndByte() == fn.EndByte() &&
				c.Type(lang) == "selector_expression" {
				// The call target `x.M` is a call, not a value use: walk
				// only its operand (`a.b.M()` still has `a.b` to inspect).
				walkGo(src, c.ChildByFieldName("operand", lang), lang, enclosingType, enclosingSymbol, fs)
				continue
			}
			walkGo(src, c, lang, enclosingType, enclosingSymbol, fs)
		}
	case "selector_expression":
		// A selector outside call-target position: `x.M` passed, stored,
		// returned, or `T.M` as a method expression. No call expression,
		// so callers can't see it; record it as a value use.
		if field := n.ChildByFieldName("field", lang); field != nil {
			op := ""
			if o := n.ChildByFieldName("operand", lang); o != nil {
				op = nodeText(src, o)
			}
			fs.ValueRefs = append(fs.ValueRefs, CallRef{
				Callee:          nodeText(src, field),
				Receiver:        op,
				Line:            nodeStartLine(n),
				EnclosingSymbol: enclosingSymbol,
			})
		}
		nc := n.NamedChildCount()
		for i := range nc {
			walkGo(src, n.NamedChild(i), lang, enclosingType, enclosingSymbol, fs)
		}
	case "import_declaration":
		// `import_declaration` → one or more `import_spec`
		// children (parenthesized or single). Each spec has a
		// `path` (interpreted_string_literal) and optional
		// `name` (alias).
		nc := n.NamedChildCount()
		for i := range nc {
			c := n.NamedChild(i)
			if c == nil {
				continue
			}
			if c.Type(lang) == "import_spec" {
				if name := goImportBoundName(src, c, lang); name != "" {
					fs.Imports = dedupAppend(fs.Imports, name)
				}
			}
			// Some grammar variants nest specs under
			// `import_spec_list`; recurse so we hit any
			// inner specs.
			if c.Type(lang) == "import_spec_list" {
				dc := c.NamedChildCount()
				for j := range dc {
					sp := c.NamedChild(j)
					if sp != nil && sp.Type(lang) == "import_spec" {
						if name := goImportBoundName(src, sp, lang); name != "" {
							fs.Imports = dedupAppend(fs.Imports, name)
						}
					}
				}
			}
		}
	default:
		nc := n.NamedChildCount()
		for i := range nc {
			walkGo(src, n.NamedChild(i), lang, enclosingType, enclosingSymbol, fs)
		}
	}
}

// extractGoFunc returns the FuncDef for a function_declaration or
// method_declaration. enclosingType is the receiver type for methods
// (empty for top-level funcs).
func extractGoFunc(src []byte, n *gotreesitter.Node, lang *gotreesitter.Language, enclosingType string) FuncDef {
	fn := FuncDef{
		IsMethod:       enclosingType != "",
		EnclosingClass: enclosingType,
	}
	if name := n.ChildByFieldName("name", lang); name != nil {
		fn.Name = nodeText(src, name)
	}
	if params := n.ChildByFieldName("parameters", lang); params != nil {
		pc := params.NamedChildCount()
		for i := range pc {
			c := params.NamedChild(i)
			if c == nil || c.Type(lang) != "parameter_declaration" {
				continue
			}
			// parameter_declaration may have MULTIPLE name
			// children (Go's `a, b int` form). Walk children and
			// pick up every field=name occurrence — which here
			// means non-type fields whose own type is identifier.
			// Simplest path: any identifier child IS a name.
			// type_identifier children are types, not names.
			cc := c.NamedChildCount()
			for j := range cc {
				cn := c.NamedChild(j)
				if cn != nil && cn.Type(lang) == "identifier" {
					if pname := nodeText(src, cn); pname != "" && pname != "_" {
						fn.Params = append(fn.Params, pname)
					}
				}
			}
		}
	}
	if ret := n.ChildByFieldName("result", lang); ret != nil {
		fn.ReturnType = nodeText(src, ret)
	}
	return fn
}

// extractGoType returns the ClassDef shell for a type_spec. Methods
// are attached separately when method_declarations are walked (Go
// allows methods to be declared far from the type body).
func extractGoType(src []byte, typeSpec *gotreesitter.Node, lang *gotreesitter.Language) ClassDef {
	cls := ClassDef{}
	if name := typeSpec.ChildByFieldName("name", lang); name != nil {
		cls.Name = nodeText(src, name)
	}
	return cls
}

// goReceiverType returns the receiver type's leaf name for a
// method_declaration node. `func (u *User) Foo()` → "User";
// `func (u User) Foo()` → "User"; `func (User) Foo()` → "User".
// Returns "" for shapes we can't resolve.
func goReceiverType(src []byte, methodNode *gotreesitter.Node, lang *gotreesitter.Language) string {
	recv := methodNode.ChildByFieldName("receiver", lang)
	if recv == nil {
		return ""
	}
	// The receiver is a parameter_list containing one
	// parameter_declaration. The declaration's `type` field is the
	// receiver type — typically pointer_type(*T) or just type_
	// identifier(T).
	pc := recv.NamedChildCount()
	for i := range pc {
		decl := recv.NamedChild(i)
		if decl == nil || decl.Type(lang) != "parameter_declaration" {
			continue
		}
		typ := decl.ChildByFieldName("type", lang)
		if typ == nil {
			continue
		}
		if name := goReceiverBaseName(src, typ, lang); name != "" {
			return name
		}
	}
	return ""
}

// goReceiverBaseName returns the type name a receiver type is written
// with: T, *T, T[K], *T[K] (a pointer to a generic type is a pointer_type
// around a generic_type) and parenthesised forms.
func goReceiverBaseName(src []byte, typ *gotreesitter.Node, lang *gotreesitter.Language) string {
	switch typ.Type(lang) {
	case "type_identifier":
		return nodeText(src, typ)
	case "pointer_type", "generic_type", "parenthesized_type":
		for j := range typ.NamedChildCount() {
			if inner := typ.NamedChild(j); inner != nil {
				if name := goReceiverBaseName(src, inner, lang); name != "" {
					return name
				}
			}
		}
	}
	return ""
}

// goCalleeName returns the callee leaf name for a call_expression
// node. `foo()` → "foo"; `obj.Bar()` → "Bar"; `pkg.New()` → "New".
// Unresolvable shapes (function-typed expressions, lambdas) → "".
func goCalleeName(src []byte, callNode *gotreesitter.Node, lang *gotreesitter.Language) string {
	fn := callNode.ChildByFieldName("function", lang)
	if fn == nil {
		return ""
	}
	switch fn.Type(lang) {
	case "identifier":
		return nodeText(src, fn)
	case "selector_expression":
		// selector_expression = operand . field
		// We want the field part — the rightmost name in
		// `pkg.func()` or `obj.method()`.
		if field := fn.ChildByFieldName("field", lang); field != nil {
			return nodeText(src, field)
		}
	}
	return ""
}

// goCallReceiver returns the text of the operand in a selector call:
// `pkg.New()` → "pkg", `s.store.Get()` → "s.store". "" for a bare call
// (`foo()`) and for shapes goCalleeName can't name. The text is all there
// is: a package name and a variable look the same.
func goCallReceiver(src []byte, callNode *gotreesitter.Node, lang *gotreesitter.Language) string {
	fn := callNode.ChildByFieldName("function", lang)
	if fn == nil || fn.Type(lang) != "selector_expression" {
		return ""
	}
	if op := fn.ChildByFieldName("operand", lang); op != nil {
		return nodeText(src, op)
	}
	return ""
}

// goImportBoundName returns the bound local name for an import_spec
// node. `import "fmt"` → "fmt" (last path component);
// `import f "fmt"` → "f"; `import _ "x"` → ""; `import . "x"` → "".
func goImportBoundName(src []byte, spec *gotreesitter.Node, lang *gotreesitter.Language) string {
	// If an alias (`name` field) is present, that's the bound name
	// — unless it's "_" (blank import) or "." (dot import).
	if name := spec.ChildByFieldName("name", lang); name != nil {
		nm := nodeText(src, name)
		if nm == "_" || nm == "." {
			return ""
		}
		if nm != "" {
			return nm
		}
	}
	// No alias: derive from the path. Path is an
	// interpreted_string_literal like "\"crypto/sha256\""; we
	// want the last segment ("sha256").
	if path := spec.ChildByFieldName("path", lang); path != nil {
		raw := nodeText(src, path)
		// Strip surrounding quotes.
		if len(raw) >= 2 && raw[0] == '"' && raw[len(raw)-1] == '"' {
			raw = raw[1 : len(raw)-1]
		}
		// Last path segment after the final "/".
		if idx := lastSlash(raw); idx >= 0 {
			raw = raw[idx+1:]
		}
		return raw
	}
	return ""
}

// goDocLine returns the first line of the comment block directly above
// node n — `//` lines, or a `/* … */` block, with no blank line between
// it and n's first line — or n's own start line when there is none. Read
// from the source text rather than the tree's comment siblings, so it
// needs no parent links.
func goDocLine(src []byte, n *gotreesitter.Node) int {
	line := nodeStartLine(n)
	i := int(n.StartByte())
	if i > len(src) {
		return line
	}
	for i > 0 && src[i-1] != '\n' {
		i--
	}
	// prevLine returns the line ending just before byte i (the '\n' at
	// i-1), trimmed, and the offset where it starts.
	prevLine := func(i int) (string, int) {
		end := i - 1
		j := end
		for j > 0 && src[j-1] != '\n' {
			j--
		}
		return strings.TrimSpace(string(src[j:end])), j
	}
	doc := line
	for i > 0 {
		text, j := prevLine(i)
		switch {
		case strings.HasPrefix(text, "//"):
			doc--
			i = j
			continue
		case strings.HasSuffix(text, "*/"):
			// Walk up to the line that opens the block.
			k, d := j, doc-1
			for !strings.Contains(text, "/*") {
				if k == 0 {
					return doc // unterminated: leave the doc line where it was
				}
				text, k = prevLine(k)
				d--
			}
			doc = d
			i = k
			continue
		}
		break
	}
	return doc
}

func lastSlash(s string) int {
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] == '/' {
			return i
		}
	}
	return -1
}

// linkMethodToClass appends fn as a method of the named receiver
// type's ClassDef. Creates the ClassDef if no type_declaration for
// the receiver type has been walked yet (methods declared in a
// different file than the type, or before the type in file order).
func linkMethodToClass(fs *FileStruct, typeName string, fn FuncDef) {
	for i := range fs.Classes {
		if fs.Classes[i].Name == typeName {
			fs.Classes[i].Methods = append(fs.Classes[i].Methods, fn)
			return
		}
	}
	// New class shell — method seen before its type definition.
	fs.Classes = append(fs.Classes, ClassDef{
		Name:    typeName,
		Methods: []FuncDef{fn},
	})
}

// ensureClass adds cls to fs.Classes if not already present. If a
// ClassDef with the same Name exists (e.g. created earlier by
// linkMethodToClass, for methods that come before their type in the
// file), the existing entry stays and its Methods are preserved; if it
// has no span yet — it was a shell — it takes cls's, so it counts as
// the type's declaration.
func ensureClass(fs *FileStruct, cls ClassDef) {
	for i := range fs.Classes {
		if fs.Classes[i].Name == cls.Name {
			if fs.Classes[i].StartLine == 0 {
				fs.Classes[i].StartLine = cls.StartLine
				fs.Classes[i].EndLine = cls.EndLine
				fs.Classes[i].DocLine = cls.DocLine
			}
			return
		}
	}
	fs.Classes = append(fs.Classes, cls)
}

// goIsBuiltinOrNoise returns true for Go names whose presence as a
// call target carries no retrieval signal. Mirrors Python's
// pyIsBuiltin. Conservative: includes only the truly ubiquitous Go
// builtins. domain-specific noise (panic, recover) is included since
// every other function calls them — they don't bridge query vocab.
func goIsBuiltinOrNoise(name string) bool {
	switch name {
	case "len", "cap", "append", "make", "new", "copy", "delete",
		"panic", "recover", "close", "print", "println",
		"complex", "real", "imag",
		"true", "false", "nil",
		// Common error idioms — appears in nearly every
		// function but doesn't help retrieval.
		"Errorf", "Error", "Sprintf", "Printf", "Println":
		return true
	}
	return false
}
