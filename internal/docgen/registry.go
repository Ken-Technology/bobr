// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package docgen

import (
	"bufio"
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
)

func init() {
	register(Generator{Name: "registry", Run: func(in Input) ([]File, error) {
		page, err := registryPage(in.Root, filepath.Join("internal", "core"))
		if err != nil {
			return nil, err
		}
		return []File{{Path: "reference/registry.md", Content: page}}, nil
	}})
}

// goPkg is one parsed package of the module.
type goPkg struct {
	path  string      // its import path
	name  string      // its package name
	files []*ast.File // its non-test files, by file name
	types map[string]*ast.TypeSpec
	in    map[string]*ast.File // the file that declares each type
	docs  map[string]string    // the doc comment of each type
	enums map[string][]string  // the values of the constants of each named type, in source order
}

// typeKey names a type of the module.
type typeKey struct{ pkg, name string }

// registryGen reads the registry's kinds and spec types from the Go source of a module.
type registryGen struct {
	root, module string
	first        string            // the import path of the package the page is about
	pkgs         map[string]*goPkg // by import path
	queue        []typeKey         // the struct types the specs reach, in the order first reached
	queued       map[typeKey]bool
	visiting     map[typeKey]bool // the named types other than structs being written, so one that holds itself ends
}

// enums are the values, each in inline code, of the constants of the named types a field's type leads to: those of
// its map's keys, and those of its map's values or of the type itself.
type enums struct {
	keys, vals []string
	mapped     bool // the type is a map, so the description names keys and values
}

// note is the sentence enums adds to a field's description, or "".
func (e enums) note() string {
	if !e.mapped {
		return oneOf("One of", e.vals)
	}
	return strings.TrimSpace(oneOf("Keys: one of", e.keys) + " " + oneOf("Values: one of", e.vals))
}

// oneOf is lead and the values, comma separated, as a sentence, or "" when there are none.
func oneOf(lead string, vals []string) string {
	if len(vals) == 0 {
		return ""
	}
	return lead + " " + strings.Join(vals, ", ") + "."
}

// fieldRow is a struct's row for one JSON field, and how deep in embedded structs the field is.
type fieldRow struct {
	name  string
	depth int
	cells []string
}

// regKind is one kind of AllKinds.
type regKind struct {
	value, comment string
	spec           typeKey
}

// registryPage makes reference/registry.md from the package in dir, relative to root, the root of its module.
func registryPage(root, dir string) ([]byte, error) {
	module, err := modulePath(filepath.Join(root, "go.mod"))
	if err != nil {
		return nil, err
	}
	r := &registryGen{root: root, module: module, pkgs: map[string]*goPkg{}, queued: map[typeKey]bool{}, visiting: map[typeKey]bool{}}
	r.first = path.Join(module, filepath.ToSlash(dir))
	core, err := r.load(r.first)
	if err != nil {
		return nil, err
	}
	kinds, others, err := r.kinds(core)
	if err != nil {
		return nil, err
	}
	specs := map[typeKey]bool{}
	for _, k := range kinds {
		specs[k.spec] = true
	}

	var b strings.Builder
	b.WriteString("The commands that read and write them (`get`, `list`, `set`, `apply` and `export`) are on [the CLI page](../cli.md).\n")
	for _, k := range kinds {
		b.WriteString("\n## " + k.value + "\n\n")
		b.WriteString("Spec type " + code(r.typeName(k.spec)) + ".\n\n")
		if c := sentence(k.comment); c != "" {
			b.WriteString(text(c) + "\n\n")
		}
		section, err := r.structSection(k.spec)
		if err != nil {
			return nil, fmt.Errorf("kind %s: %w", k.value, err)
		}
		b.WriteString(section)
	}
	b.WriteString("\n## Types\n")
	for i := 0; i < len(r.queue); i++ {
		t := r.queue[i]
		if specs[t] {
			continue
		}
		b.WriteString("\n### " + r.typeName(t) + "\n\n")
		section, err := r.structSection(t)
		if err != nil {
			return nil, err
		}
		b.WriteString(section)
	}
	if len(others) > 0 {
		var names []string
		for _, o := range others {
			names = append(names, code(o))
		}
		closing := "Changes also use the kinds " + joinAnd(names) + ", which are not registry objects."
		if len(names) == 1 {
			closing = "Changes also use the kind " + names[0] + ", which is not a registry object."
		}
		b.WriteString("\n## Change-only kinds\n\n" + closing + "\n")
	}
	return Page("Registry objects reference",
		"Every field of every registry object's spec, from the types in `internal/core`.", b.String()), nil
}

// modulePath reads the module line of a go.mod file.
func modulePath(gomod string) (string, error) {
	data, err := os.ReadFile(gomod)
	if err != nil {
		return "", err
	}
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(sc.Text()), "module "); ok {
			return strings.Trim(strings.TrimSpace(rest), `"`), nil
		}
	}
	return "", fmt.Errorf("%s: no module line", gomod)
}

// load parses the package of the module at import path p once.
func (r *registryGen) load(p string) (*goPkg, error) {
	if pkg := r.pkgs[p]; pkg != nil {
		return pkg, nil
	}
	rel, ok := strings.CutPrefix(p, r.module)
	if !ok || (rel != "" && rel[0] != '/') {
		return nil, fmt.Errorf("package %s is outside the module %s", p, r.module)
	}
	dir := filepath.Join(r.root, filepath.FromSlash(strings.TrimPrefix(rel, "/")))
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	pkg := &goPkg{path: p, types: map[string]*ast.TypeSpec{}, in: map[string]*ast.File{}, docs: map[string]string{}, enums: map[string][]string{}}
	fset := token.NewFileSet()
	for _, e := range entries { // os.ReadDir sorts by name
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, filepath.Join(dir, name), nil, parser.ParseComments)
		if err != nil {
			return nil, err
		}
		pkg.name = f.Name.Name
		pkg.files = append(pkg.files, f)
		for _, decl := range f.Decls {
			gd, ok := decl.(*ast.GenDecl)
			if !ok {
				continue
			}
			for _, spec := range gd.Specs {
				switch s := spec.(type) {
				case *ast.TypeSpec:
					pkg.types[s.Name.Name] = s
					pkg.in[s.Name.Name] = f
					doc := s.Doc
					if doc == nil && len(gd.Specs) == 1 {
						doc = gd.Doc
					}
					pkg.docs[s.Name.Name] = oneLine(doc.Text())
				case *ast.ValueSpec:
					if gd.Tok != token.CONST || s.Type == nil {
						continue
					}
					typ, ok := s.Type.(*ast.Ident)
					if !ok {
						continue
					}
					for _, v := range s.Values {
						if lit, ok := v.(*ast.BasicLit); ok {
							pkg.enums[typ.Name] = append(pkg.enums[typ.Name], literal(lit))
						}
					}
				}
			}
		}
	}
	if len(pkg.files) == 0 {
		return nil, fmt.Errorf("%s: no Go files", dir)
	}
	r.pkgs[p] = pkg
	return pkg, nil
}

// kinds returns the kinds of AllKinds in its order, each with its spec type from DecodeSpec, and the values of the
// other Kind constants: the file that declares AllKinds first, then the others by name.
func (r *registryGen) kinds(core *goPkg) ([]regKind, []string, error) {
	type kindConst struct{ value, comment string }
	consts := map[string]kindConst{}
	var allKinds []ast.Expr
	var decode *ast.FuncDecl
	var decodeFile *ast.File
	var first, rest []string // Kind constant names in source order: of the file that declares AllKinds, of the others
	for _, f := range core.files {
		var names []string
		hasAll := false
		for _, decl := range f.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				if d.Recv == nil && d.Name.Name == "DecodeSpec" {
					decode, decodeFile = d, f
				}
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					s, ok := spec.(*ast.ValueSpec)
					if !ok {
						continue
					}
					if d.Tok == token.VAR && len(s.Names) == 1 && s.Names[0].Name == "AllKinds" && len(s.Values) == 1 {
						if lit, ok := s.Values[0].(*ast.CompositeLit); ok {
							allKinds, hasAll = lit.Elts, true
						}
					}
					if typ, ok := s.Type.(*ast.Ident); d.Tok == token.CONST && ok && typ.Name == "Kind" {
						for i, name := range s.Names {
							if i < len(s.Values) {
								if lit, ok := s.Values[i].(*ast.BasicLit); ok && lit.Kind == token.STRING {
									consts[name.Name] = kindConst{literal(lit), oneLine(s.Comment.Text())}
									names = append(names, name.Name)
								}
							}
						}
					}
				}
			}
		}
		if hasAll {
			first = append(first, names...)
		} else {
			rest = append(rest, names...)
		}
	}
	order := append(first, rest...)
	if allKinds == nil {
		return nil, nil, fmt.Errorf("%s: no var AllKinds = []Kind{...}", core.path)
	}
	if decode == nil {
		return nil, nil, fmt.Errorf("%s: no func DecodeSpec", core.path)
	}

	// The spec type of each kind constant, or why it has none.
	specOf := map[string]typeKey{}
	failOf := map[string]string{}
	ast.Inspect(decode.Body, func(n ast.Node) bool {
		sw, ok := n.(*ast.SwitchStmt)
		if !ok {
			return true
		}
		if tag, ok := sw.Tag.(*ast.Ident); !ok || tag.Name != "kind" {
			return true
		}
		for _, stmt := range sw.Body.List {
			cc := stmt.(*ast.CaseClause)
			key, why := r.caseSpec(core, decodeFile, cc.Body)
			for _, e := range cc.List {
				id, ok := e.(*ast.Ident)
				if !ok {
					continue
				}
				if why != "" {
					failOf[id.Name] = why
				} else {
					specOf[id.Name] = key
				}
			}
		}
		return false
	})

	var kinds []regKind
	inAll := map[string]bool{}
	for _, e := range allKinds {
		id, ok := e.(*ast.Ident)
		if !ok {
			return nil, nil, fmt.Errorf("AllKinds holds %s, not a Kind constant", types.ExprString(e))
		}
		c, ok := consts[id.Name]
		if !ok {
			return nil, nil, fmt.Errorf("AllKinds holds %s, not a Kind constant of %s", id.Name, core.path)
		}
		inAll[id.Name] = true
		if why := failOf[id.Name]; why != "" {
			return nil, nil, fmt.Errorf("kind %s: %s", c.value, why)
		}
		spec, ok := specOf[id.Name]
		if !ok {
			return nil, nil, fmt.Errorf("kind %s: DecodeSpec has no case %s", c.value, id.Name)
		}
		kinds = append(kinds, regKind{value: c.value, comment: c.comment, spec: spec})
	}
	var others []string
	for _, name := range order {
		if !inAll[name] {
			others = append(others, consts[name].value)
		}
	}
	return kinds, others, nil
}

// caseSpec returns the spec type a case of DecodeSpec assigns, v = new(XSpec) or v = &XSpec{}, or why it has none.
func (r *registryGen) caseSpec(pkg *goPkg, file *ast.File, body []ast.Stmt) (typeKey, string) {
	for _, stmt := range body {
		as, ok := stmt.(*ast.AssignStmt)
		if !ok || len(as.Rhs) != 1 {
			continue
		}
		var typ ast.Expr
		switch rhs := as.Rhs[0].(type) {
		case *ast.CallExpr:
			if fn, ok := rhs.Fun.(*ast.Ident); ok && fn.Name == "new" && len(rhs.Args) == 1 {
				typ = rhs.Args[0]
			}
		case *ast.UnaryExpr:
			if lit, ok := rhs.X.(*ast.CompositeLit); ok && rhs.Op == token.AND {
				typ = lit.Type
			}
		}
		switch t := typ.(type) {
		case *ast.Ident:
			return typeKey{pkg.path, t.Name}, ""
		case *ast.SelectorExpr:
			other, err := r.imported(file, t)
			if err != nil {
				return typeKey{}, err.Error()
			}
			return typeKey{other.path, t.Sel.Name}, ""
		}
	}
	return typeKey{}, "DecodeSpec's case is not v = new(XSpec) or v = &XSpec{}"
}

// imported loads the package of the module that the selector pkg.Name names in file.
func (r *registryGen) imported(file *ast.File, sel *ast.SelectorExpr) (*goPkg, error) {
	x, ok := sel.X.(*ast.Ident)
	if !ok {
		return nil, fmt.Errorf("%s is not pkg.Name", types.ExprString(sel))
	}
	for _, imp := range file.Imports {
		p, _ := strconv.Unquote(imp.Path.Value)
		name := path.Base(p)
		if imp.Name != nil {
			name = imp.Name.Name
		}
		if name != x.Name {
			continue
		}
		if p != r.module && !strings.HasPrefix(p, r.module+"/") {
			return nil, fmt.Errorf("%s is in package %s, outside the module %s", types.ExprString(sel), p, r.module)
		}
		return r.load(p)
	}
	return nil, fmt.Errorf("%s: no import of %s", types.ExprString(sel), x.Name)
}

// typeName is how the page names a struct type: its name, after its package's name when that is not the package
// the page is about.
func (r *registryGen) typeName(t typeKey) string {
	if t.pkg == r.first {
		return t.name
	}
	return r.pkgs[t.pkg].name + "." + t.name
}

// structSection is the doc comment of the struct type t and the table of its fields.
func (r *registryGen) structSection(t typeKey) (string, error) {
	pkg := r.pkgs[t.pkg]
	spec := pkg.types[t.name]
	if spec == nil {
		return "", fmt.Errorf("no type %s in %s", t.name, t.pkg)
	}
	st, ok := spec.Type.(*ast.StructType)
	if !ok {
		return "", fmt.Errorf("%s is not a struct type", t.name)
	}
	var b strings.Builder
	if doc := pkg.docs[t.name]; doc != "" {
		b.WriteString(text(doc) + "\n\n")
	}
	var found []fieldRow
	if err := r.fields(pkg, pkg.in[t.name], st, 0, &found); err != nil {
		return "", fmt.Errorf("%s: %w", t.name, err)
	}
	// Of the fields with one JSON name, encoding/json keeps the least deep: a field of the struct hides one an
	// embedded struct promotes.
	least := map[string]int{}
	for _, f := range found {
		if d, ok := least[f.name]; !ok || f.depth < d {
			least[f.name] = f.depth
		}
	}
	var rows [][]string
	for _, f := range found {
		if f.depth == least[f.name] {
			rows = append(rows, f.cells)
		}
	}
	if len(rows) == 0 {
		b.WriteString("No fields.\n")
	} else {
		b.WriteString(table([]string{"Field", "Type", "Description"}, rows))
	}
	return b.String(), nil
}

// fields adds a row per JSON field of st, a struct of pkg declared in file at depth embedded structs deep; an
// embedded struct with no JSON name adds its fields in its place, one deeper.
func (r *registryGen) fields(pkg *goPkg, file *ast.File, st *ast.StructType, depth int, rows *[]fieldRow) error {
	for _, f := range st.Fields.List {
		tag := ""
		if f.Tag != nil {
			raw, _ := strconv.Unquote(f.Tag.Value)
			tag = reflect.StructTag(raw).Get("json")
		}
		if tag == "-" {
			continue
		}
		jsonName, _, _ := strings.Cut(tag, ",")
		names := f.Names
		if len(names) == 0 { // embedded
			if jsonName == "" {
				epkg, efile, est := r.embedded(pkg, file, f.Type)
				if est != nil {
					if err := r.fields(epkg, efile, est, depth+1, rows); err != nil {
						return err
					}
					continue
				}
			}
			names = []*ast.Ident{ast.NewIdent(embeddedName(f.Type))}
		}
		typ, enum, err := r.typeText(pkg, file, f.Type)
		if err != nil {
			return err
		}
		desc := oneLine(f.Doc.Text() + " " + f.Comment.Text())
		if note := enum.note(); note != "" {
			if desc != "" {
				desc = sentence(desc) + " "
			}
			desc += note
		}
		for _, n := range names {
			if !ast.IsExported(n.Name) {
				continue
			}
			name := jsonName
			if name == "" {
				name = n.Name
			}
			*rows = append(*rows, fieldRow{name, depth, []string{code(name), typ, Cell(desc)}})
		}
	}
	return nil
}

// embedded returns the struct type an embedded field names, with its package and file, or a nil struct when it
// is not a struct of the module.
func (r *registryGen) embedded(pkg *goPkg, file *ast.File, e ast.Expr) (*goPkg, *ast.File, *ast.StructType) {
	if star, ok := e.(*ast.StarExpr); ok {
		e = star.X
	}
	name := ""
	switch t := e.(type) {
	case *ast.Ident:
		name = t.Name
	case *ast.SelectorExpr:
		other, err := r.imported(file, t)
		if err != nil {
			return nil, nil, nil
		}
		pkg, name = other, t.Sel.Name
	}
	if spec := pkg.types[name]; spec != nil {
		if st, ok := spec.Type.(*ast.StructType); ok {
			return pkg, pkg.in[name], st
		}
	}
	return nil, nil, nil
}

// embeddedName is the Go name of an embedded field.
func embeddedName(e ast.Expr) string {
	switch t := e.(type) {
	case *ast.StarExpr:
		return embeddedName(t.X)
	case *ast.SelectorExpr:
		return t.Sel.Name
	case *ast.Ident:
		return t.Name
	}
	return types.ExprString(e)
}

// basicTypes are the JSON words of Go's basic types.
var basicTypes = map[string]string{
	"string": "string", "bool": "boolean", "float32": "number", "float64": "number",
	"int": "integer", "int8": "integer", "int16": "integer", "int32": "integer", "int64": "integer",
	"uint": "integer", "uint8": "integer", "uint16": "integer", "uint32": "integer", "uint64": "integer",
	"byte": "integer", "rune": "integer", "uintptr": "integer",
}

// typeText writes the type e, of a field of pkg in file, and the values of the constants of the named types it
// leads to. A struct type of the module it names joins the queue of ## Types.
func (r *registryGen) typeText(pkg *goPkg, file *ast.File, e ast.Expr) (string, enums, error) {
	switch t := e.(type) {
	case *ast.StarExpr:
		return r.typeText(pkg, file, t.X)
	case *ast.ArrayType:
		elem, enum, err := r.typeText(pkg, file, t.Elt)
		return "list of " + elem, enum, err
	case *ast.MapType:
		key, keys, err := r.typeText(pkg, file, t.Key)
		if err != nil {
			return "", enums{}, err
		}
		val, vals, err := r.typeText(pkg, file, t.Value)
		return "map of " + key + " to " + val, enums{keys: keys.vals, vals: vals.vals, mapped: true}, err
	case *ast.SelectorExpr:
		switch types.ExprString(t) {
		case "json.RawMessage":
			return "JSON", enums{}, nil
		case "time.Time":
			return "time (RFC 3339)", enums{}, nil
		}
		x, ok := t.X.(*ast.Ident)
		if !ok {
			break
		}
		for _, imp := range file.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			name := path.Base(p)
			if imp.Name != nil {
				name = imp.Name.Name
			}
			if name == x.Name && (p == r.module || strings.HasPrefix(p, r.module+"/")) {
				other, err := r.load(p)
				if err != nil {
					return "", enums{}, err
				}
				return r.named(other, t.Sel.Name, e)
			}
		}
	case *ast.Ident:
		if w, ok := basicTypes[t.Name]; ok {
			return w, enums{}, nil
		}
		if pkg.types[t.Name] != nil {
			return r.named(pkg, t.Name, e)
		}
	}
	return code(types.ExprString(e)), enums{}, nil
}

// named writes the type name declared in pkg: a struct as its name, a type over a basic type as that type with
// the values of its constants, an alias or another type as what it stands for. e is how the field wrote it, and
// what a type that holds itself is written as where it comes back.
func (r *registryGen) named(pkg *goPkg, name string, e ast.Expr) (string, enums, error) {
	spec := pkg.types[name]
	if spec == nil {
		return code(types.ExprString(e)), enums{}, nil
	}
	key := typeKey{pkg.path, name}
	switch u := spec.Type.(type) {
	case *ast.StructType:
		if !r.queued[key] {
			r.queued[key] = true
			r.queue = append(r.queue, key)
		}
		return code(r.typeName(key)), enums{}, nil
	case *ast.Ident:
		if w, ok := basicTypes[u.Name]; ok {
			var vals []string
			for _, v := range pkg.enums[name] {
				vals = append(vals, code(v))
			}
			return w, enums{vals: vals}, nil
		}
	case *ast.ArrayType, *ast.MapType, *ast.StarExpr, *ast.SelectorExpr:
	default:
		return code(types.ExprString(e)), enums{}, nil
	}
	if spec.TypeParams != nil || r.visiting[key] {
		return code(types.ExprString(e)), enums{}, nil
	}
	r.visiting[key] = true
	defer delete(r.visiting, key)
	return r.typeText(pkg, pkg.in[name], spec.Type)
}

// literal is the value of a constant's literal: a string unquoted, written "" when it is empty.
func literal(lit *ast.BasicLit) string {
	if lit.Kind != token.STRING {
		return lit.Value
	}
	s, err := strconv.Unquote(lit.Value)
	if err != nil {
		return lit.Value
	}
	if s == "" {
		return `""`
	}
	return s
}

// joinAnd joins items as "a, b and c".
func joinAnd(items []string) string {
	if len(items) <= 1 {
		return strings.Join(items, "")
	}
	return strings.Join(items[:len(items)-1], ", ") + " and " + items[len(items)-1]
}
