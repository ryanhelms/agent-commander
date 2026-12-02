// Package kernelcheck holds the kernel check of the plugin platform (item 5.17,
// design/PLUGIN-PLATFORM-IMPLEMENTATION.md): a test that fails when a kernel
// file names a feature. The app and service owner maps say which files are
// kernel and which feature owns the rest. Each allow-list records the
// references its lane still has to move, grouped by the item that moves
// them. The lists can only shrink: a reference it does not hold fails, and so does an entry that
// no longer matches a reference.
//
// The matching rule. A kernel file names a feature when it refers to a
// declaration that a feature file makes. Words in comments and strings never
// count, and neither does a name that merely looks like a feature.
//
//   - Go, same package: the package is type-checked with go/types, and each
//     identifier a kernel file uses is resolved to its object. The reference
//     counts when that object is a package-level declaration, or a method,
//     declared in a feature file. Locals, parameters, struct fields and
//     composite-literal keys resolve to other objects and never count. A
//     method is named Type.method.
//
//   - Go, another package: a selector pkg.Name in a kernel file counts when
//     the module package's file that declares Name belongs to a feature. A
//     blank import of a package with feature files counts as `import _ "path"`.
//     Imports from outside the module are not type-checked and never count.
//
//   - Swift: one module, so a top-level type name is unique. Feature symbols
//     are the top-level struct, class, enum, protocol, actor and typealias
//     names of feature files, except private and fileprivate ones. Comments
//     (nested block comments too) and string literals (single-line,
//     multi-line and raw) are blanked first. A kernel file counts a word that
//     equals a feature symbol, unless a dot comes before it (a member or a
//     nested type) or the kernel file declares that name itself at any level.
//
//   - Swift extensions: a member that a feature file adds with a top-level,
//     non-private extension (a function, a property or a nested type, of a
//     kernel type, a feature type or a framework type) is a feature symbol
//     named Type.member, when its name is declared nowhere else in the module.
//     A kernel file counts it after a dot, and as a bare word when the kernel
//     file declares or extends that type (implicit self), unless the bare word
//     is an argument label. So a client route cannot leave the allow-list by
//     moving into extension ServiceClient in a plugin's file while a kernel
//     file still calls it.
//
// Known gaps, chosen to keep false positives out: code inside a Swift string
// interpolation \(...) is blanked with its string; an extension member whose
// name is declared more than once in the module (an overload, or the same name
// on another type) is not counted, and neither is one in frameworkMembers,
// whose name a framework type also declares; top-level Swift functions and
// constants are not feature symbols; a Go struct field declared in a feature
// file is not counted on its own.
package kernelcheck

import (
	"bufio"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

const modulePath = "agentcommander"

// goRoots and swiftRoots are the folders the check reads, from the repository root.
var (
	goRoots    = []string{"cmd", "internal", "harness", "plugin-api"}
	swiftRoots = []string{"Sources"}
)

// Owners that are not features.
const (
	ownerKernel = "kernel"
	ownerRoot   = "root"
	ownerExempt = "exempt"
)

// features are the system plugins of design/PLUGIN-PLATFORM.md, "System
// plugins: every nav option as a plugin", plus the backend features of item
// 5.14 and the MQTT panel of item 3.14.
var features = map[string]bool{
	"agents": true, "needs-you": true, "hosts": true, "network": true, "people": true,
	"teams": true, "harnesses": true, "plugins": true, "appearance": true, "settings": true, "inbox": true,
	"linear": true, "companions": true, "core-tools": true, "operations": true, "mqtt": true,
}

// sections are the allow-list's groups in file order: the phase 5 item that
// removes each entry, and two groups that no phase 5 item owns yet.
var sections = []struct{ key, title string }{
	{"5.2", "Agents and Projects, app half"},
	{"5.3", "Agents and Projects, service half"},
	{"5.4", "Needs you, app half"},
	{"5.5", "Needs you, service half"},
	{"5.6", "Network and the tray, app half"},
	{"5.7", "Network, service half"},
	{"5.8", "People"},
	{"5.9", "Teams, app half"},
	{"5.10", "Teams, service half"},
	{"5.11", "Hosts, app half"},
	{"5.12", "Hosts, service half"},
	{"5.13", "Plugins, Settings and Appearance"},
	{"5.14", "Linear, companions and core tools as contributions"},
	{"5.15", "agentctl subcommands as contributions"},
	{"5.16", "One generated service client and one stream client"},
	{"harnesses", "Harnesses: no phase 5 item owns these yet"},
	{"inbox", "AC Chat Inbox"},
	{"3.14", "MQTT panel: item 3.14 removes it and waits for the user's word"},
}

// featureItems maps a feature to the item that moves it: app half, service half.
var featureItems = map[string][2]string{
	"agents":     {"5.2", "5.3"},
	"needs-you":  {"5.4", "5.5"},
	"network":    {"5.6", "5.7"},
	"people":     {"5.8", "5.8"},
	"teams":      {"5.9", "5.10"},
	"hosts":      {"5.11", "5.12"},
	"plugins":    {"5.13", "5.13"},
	"settings":   {"5.13", "5.13"},
	"appearance": {"5.13", "5.13"},
	"linear":     {"5.14", "5.14"},
	"companions": {"5.14", "5.14"},
	"core-tools": {"5.14", "5.14"},
	"operations": {"5.14", "5.14"},
	"harnesses":  {"harnesses", "harnesses"},
	"inbox":      {"inbox", "inbox"},
	"mqtt":       {"3.14", "3.14"},
}

// serviceClientFiles assigns the app's shared owner transports to plan item 5.16.
var serviceClientFiles = map[string]bool{
	"Sources/AgentCommander/ServiceClient.swift":      true,
	"Sources/AgentCommander/ServiceEventStream.swift": true,
}

// itemFor names the allow-list section of a reference from a kernel file to a feature.
func itemFor(file, feature string) string {
	if serviceClientFiles[file] {
		return "5.16"
	}
	if strings.HasPrefix(file, "cmd/agentctl/") {
		switch feature {
		case "linear", "companions", "core-tools":
			return "5.14"
		}
		return "5.15"
	}
	side := 1
	if strings.HasSuffix(file, ".swift") {
		side = 0
	}
	return featureItems[feature][side]
}

// ref is one kernel file naming one feature symbol.
type ref struct {
	file, symbol, feature string
}

func (r ref) key() string { return r.file + "\x00" + r.symbol }

// --- owners ---

const (
	appOwnersFile     = "owners.app.txt"
	serviceOwnersFile = "owners.service.txt"
	appAllowFile      = "allowlist.app.txt"
	serviceAllowFile  = "allowlist.service.txt"
)

// ownerMap selects the lane before matching any pattern. Generated Swift
// belongs to the service lane even when a broad app rule would also match it.
func ownerMap(file string) string {
	if strings.HasSuffix(file, ".swift") && !strings.HasSuffix(file, ".generated.swift") {
		return appOwnersFile
	}
	return serviceOwnersFile
}

type ownerRule struct {
	pattern, owner string
	line           int
	used           bool
}

func readOwners(file string) ([]*ownerRule, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var rules []*ownerRule
	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		line := sc.Text()
		if i := strings.Index(line, "#"); i >= 0 {
			line = line[:i]
		}
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		if len(fields) != 2 {
			return nil, fmt.Errorf("%s:%d: want a pattern and an owner", file, n)
		}
		owner := fields[1]
		if owner != ownerKernel && owner != ownerRoot && owner != ownerExempt && !features[owner] {
			return nil, fmt.Errorf("%s:%d: unknown owner %q", file, n, owner)
		}
		if _, err := path.Match(fields[0], ""); err != nil {
			return nil, fmt.Errorf("%s:%d: %v", file, n, err)
		}
		rules = append(rules, &ownerRule{pattern: fields[0], owner: owner, line: n})
	}
	return rules, sc.Err()
}

func ownerOf(rules []*ownerRule, file string) string {
	for _, r := range rules {
		if ok, _ := path.Match(r.pattern, file); ok {
			r.used = true
			return r.owner
		}
	}
	return ""
}

// --- source files ---

func sourceFiles(root string) (goFiles, swiftFiles []string, err error) {
	walk := func(dirs []string, ext string, out *[]string) error {
		for _, d := range dirs {
			err := filepath.WalkDir(filepath.Join(root, d), func(p string, e os.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if e.IsDir() {
					if e.Name() == "testdata" || strings.HasPrefix(e.Name(), ".") {
						return filepath.SkipDir
					}
					return nil
				}
				if !strings.HasSuffix(p, ext) || strings.HasSuffix(p, "_test.go") {
					return nil
				}
				rel, err := filepath.Rel(root, p)
				if err != nil {
					return err
				}
				*out = append(*out, filepath.ToSlash(rel))
				return nil
			})
			if err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(goRoots, ".go", &goFiles); err != nil {
		return nil, nil, err
	}
	if err := walk(swiftRoots, ".swift", &swiftFiles); err != nil {
		return nil, nil, err
	}
	sort.Strings(goFiles)
	sort.Strings(swiftFiles)
	return goFiles, swiftFiles, nil
}

// --- Go ---

// goPackage is one parsed package: its import path, name and files by path.
type goPackage struct {
	importPath, name string
	files            []*ast.File
	paths            []string
}

// parseGo parses sources (path to text) into packages keyed by import path.
// Each folder is one package; a file whose build tags exclude it from the
// default build (//go:build ignore) is skipped.
func parseGo(fset *token.FileSet, sources map[string][]byte) (map[string]*goPackage, error) {
	pkgs := map[string]*goPackage{}
	paths := make([]string, 0, len(sources))
	for p := range sources {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		f, err := parser.ParseFile(fset, p, sources[p], parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		if ignoredBuild(f) {
			continue
		}
		ip := modulePath + "/" + path.Dir(p)
		pkg := pkgs[ip]
		if pkg == nil {
			pkg = &goPackage{importPath: ip, name: f.Name.Name}
			pkgs[ip] = pkg
		}
		pkg.files = append(pkg.files, f)
		pkg.paths = append(pkg.paths, p)
	}
	return pkgs, nil
}

func ignoredBuild(f *ast.File) bool {
	for _, g := range f.Comments {
		if g.Pos() >= f.Package {
			break
		}
		for _, c := range g.List {
			if strings.HasPrefix(c.Text, "//go:build") && strings.Contains(c.Text, "ignore") {
				return true
			}
		}
	}
	return false
}

// fakeImporter gives every import an empty, complete package. Only the
// checked package's own objects matter; selectors into module packages are
// matched by name against the parsed sources instead.
type fakeImporter struct{ names map[string]string }

func (im fakeImporter) Import(p string) (*types.Package, error) {
	name := im.names[p]
	if name == "" {
		name = path.Base(p)
		if strings.HasPrefix(name, "v") && len(name) > 1 && strings.Trim(name[1:], "0123456789") == "" {
			name = path.Base(path.Dir(p))
		}
		name = strings.NewReplacer("-", "", ".", "").Replace(name)
	}
	pkg := types.NewPackage(p, name)
	pkg.MarkComplete()
	return pkg, nil
}

// scanGo returns every reference a kernel file of sources makes to a feature.
func scanGo(sources map[string][]byte, owner func(string) string) ([]ref, error) {
	fset := token.NewFileSet()
	pkgs, err := parseGo(fset, sources)
	if err != nil {
		return nil, err
	}
	// Top-level names of each module package, to the file that declares them.
	declared := map[string]map[string]string{}
	names := map[string]string{}
	for ip, pkg := range pkgs {
		names[ip] = pkg.name
		m := map[string]string{}
		for i, f := range pkg.files {
			for _, d := range f.Decls {
				switch d := d.(type) {
				case *ast.FuncDecl:
					if d.Recv == nil {
						m[d.Name.Name] = pkg.paths[i]
					}
				case *ast.GenDecl:
					for _, s := range d.Specs {
						switch s := s.(type) {
						case *ast.TypeSpec:
							m[s.Name.Name] = pkg.paths[i]
						case *ast.ValueSpec:
							for _, n := range s.Names {
								m[n.Name] = pkg.paths[i]
							}
						}
					}
				}
			}
		}
		declared[ip] = m
	}
	featureOfPackage := func(ip string) string {
		pkg := pkgs[ip]
		if pkg == nil {
			return ""
		}
		for _, p := range pkg.paths {
			if o := owner(p); features[o] {
				return o
			}
		}
		return ""
	}

	var refs []ref
	seen := map[string]bool{}
	add := func(file, symbol, feature string) {
		r := ref{file, symbol, feature}
		if !seen[r.key()] {
			seen[r.key()] = true
			refs = append(refs, r)
		}
	}
	ips := make([]string, 0, len(pkgs))
	for ip := range pkgs {
		ips = append(ips, ip)
	}
	sort.Strings(ips)
	for _, ip := range ips {
		pkg := pkgs[ip]
		hasKernel := false
		for _, p := range pkg.paths {
			if owner(p) == ownerKernel {
				hasKernel = true
			}
		}
		if !hasKernel {
			continue
		}
		info := &types.Info{Uses: map[*ast.Ident]types.Object{}}
		conf := types.Config{Importer: fakeImporter{names}, Error: func(error) {}}
		tpkg, _ := conf.Check(ip, fset, pkg.files, info)
		for i, f := range pkg.files {
			file := pkg.paths[i]
			if owner(file) != ownerKernel {
				continue
			}
			for _, im := range f.Imports {
				p := strings.Trim(im.Path.Value, `"`)
				if im.Name != nil && im.Name.Name == "_" {
					if feat := featureOfPackage(p); feat != "" {
						add(file, `import _ "`+p+`"`, feat)
					}
				}
			}
			ast.Inspect(f, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.SelectorExpr:
					x, ok := n.X.(*ast.Ident)
					if !ok {
						return true
					}
					pn, ok := info.Uses[x].(*types.PkgName)
					if !ok {
						return true
					}
					p := pn.Imported().Path()
					if decl, ok := declared[p][n.Sel.Name]; ok {
						if feat := owner(decl); features[feat] {
							add(file, pkgs[p].name+"."+n.Sel.Name, feat)
						}
					}
					return false
				case *ast.Ident:
					obj := info.Uses[n]
					if obj == nil || obj.Pkg() != tpkg || !obj.Pos().IsValid() {
						return true
					}
					var symbol string
					switch {
					case obj.Parent() == tpkg.Scope():
						symbol = obj.Name()
					default:
						fn, ok := obj.(*types.Func)
						if !ok {
							return true
						}
						sig, _ := fn.Type().(*types.Signature)
						if sig == nil || sig.Recv() == nil {
							return true
						}
						symbol = receiverName(sig.Recv().Type()) + "." + fn.Name()
					}
					decl := fset.Position(obj.Pos()).Filename
					if feat := owner(decl); features[feat] {
						add(file, symbol, feat)
					}
				}
				return true
			})
		}
	}
	return refs, nil
}

func receiverName(t types.Type) string {
	if p, ok := t.(*types.Pointer); ok {
		t = p.Elem()
	}
	switch t := t.(type) {
	case *types.Named:
		return t.Obj().Name()
	case *types.Alias:
		return t.Obj().Name()
	}
	return types.TypeString(t, nil)
}

// --- Swift ---

// blankSwift replaces comments and string literals with spaces, keeping
// newlines, so declarations and words are read from code only.
func blankSwift(src []byte) []byte {
	out := append([]byte(nil), src...)
	blank := func(from, to int) {
		for i := from; i < to && i < len(out); i++ {
			if out[i] != '\n' {
				out[i] = ' '
			}
		}
	}
	n := len(src)
	for i := 0; i < n; {
		switch {
		case strings.HasPrefix(string(src[i:min(i+2, n)]), "//"):
			j := i
			for j < n && src[j] != '\n' {
				j++
			}
			blank(i, j)
			i = j
		case strings.HasPrefix(string(src[i:min(i+2, n)]), "/*"):
			depth, j := 0, i
			for j < n {
				if j+1 < n && src[j] == '/' && src[j+1] == '*' {
					depth++
					j += 2
					continue
				}
				if j+1 < n && src[j] == '*' && src[j+1] == '/' {
					depth--
					j += 2
					if depth == 0 {
						break
					}
					continue
				}
				j++
			}
			blank(i, j)
			i = j
		case src[i] == '#' || src[i] == '"':
			// Raw strings: #"…"#, ##"…"##, and their multi-line forms.
			hashes := 0
			j := i
			for j < n && src[j] == '#' {
				hashes++
				j++
			}
			if j >= n || src[j] != '"' {
				i = j
				if hashes == 0 {
					i++
				}
				continue
			}
			quotes := `"`
			if strings.HasPrefix(string(src[j:min(j+3, n)]), `"""`) {
				quotes = `"""`
			}
			closing := quotes + strings.Repeat("#", hashes)
			k := j + len(quotes)
			for k < n {
				if hashes == 0 && src[k] == '\\' {
					if k+1 < n && src[k+1] == '(' {
						k = skipInterpolation(src, k+2)
						continue
					}
					k += 2
					continue
				}
				if quotes == `"` && src[k] == '\n' {
					break
				}
				if strings.HasPrefix(string(src[k:min(k+len(closing), n)]), closing) {
					k += len(closing)
					break
				}
				k++
			}
			blank(i, k)
			i = k
		default:
			i++
		}
	}
	return out
}

// skipInterpolation returns the index after the `)` that closes an
// interpolation whose body starts at i, stepping over strings inside it.
func skipInterpolation(src []byte, i int) int {
	depth := 1
	for i < len(src) && depth > 0 {
		switch src[i] {
		case '(':
			depth++
		case ')':
			depth--
		case '\n':
			return i
		case '"':
			for i++; i < len(src) && src[i] != '"' && src[i] != '\n'; i++ {
				if src[i] == '\\' {
					i++
				}
			}
		}
		i++
	}
	return i
}

var (
	swiftTopType = regexp.MustCompile(`(?m)^((?:@\w+(?:\([^)\n]*\))?\s+)*)((?:(?:public|internal|open|final|indirect|nonisolated|private|fileprivate|package)\s+)*)(?:struct|class|enum|protocol|actor|typealias)\s+([A-Za-z_]\w*)`)
	swiftAnyType = regexp.MustCompile(`\b(?:struct|class|enum|protocol|actor|typealias|associatedtype)\s+([A-Za-z_]\w*)`)
	swiftWord    = regexp.MustCompile("`?[A-Za-z_][A-Za-z0-9_]*`?")
)

// scanSwift returns every reference a kernel file of sources makes to a feature.
func scanSwift(sources map[string][]byte, owner func(string) string) []ref {
	blanked := map[string][]byte{}
	symbols := map[string]string{} // feature symbol to its feature
	paths := make([]string, 0, len(sources))
	for p, src := range sources {
		paths = append(paths, p)
		blanked[p] = blankSwift(src)
	}
	sort.Strings(paths)
	for _, p := range paths {
		feat := owner(p)
		if !features[feat] {
			continue
		}
		for _, m := range swiftTopType.FindAllSubmatch(blanked[p], -1) {
			if mods := string(m[2]); strings.Contains(mods, "private") {
				continue
			}
			symbols[string(m[3])] = feat
		}
	}
	var refs []ref
	for _, p := range paths {
		if owner(p) != ownerKernel {
			continue
		}
		src := blanked[p]
		own := map[string]bool{}
		for _, m := range swiftAnyType.FindAllSubmatch(src, -1) {
			own[string(m[1])] = true
		}
		seen := map[string]bool{}
		for _, loc := range swiftWord.FindAllIndex(src, -1) {
			word := strings.Trim(string(src[loc[0]:loc[1]]), "`")
			feat, ok := symbols[word]
			if !ok || own[word] || seen[word] || afterDot(src, loc[0]) {
				continue
			}
			seen[word] = true
			refs = append(refs, ref{p, word, feat})
		}
	}
	return append(refs, scanSwiftExtensionMembers(paths, blanked, owner)...)
}

var (
	swiftExtension  = regexp.MustCompile(`(?m)^((?:@\w+(?:\([^)\n]*\))?\s+)*)((?:(?:public|internal|private|fileprivate|package|nonisolated)\s+)*)extension\s+([A-Za-z_][\w.]*)`)
	swiftMemberDecl = regexp.MustCompile(`\A[ \t]*((?:@\w+(?:\([^)\n]*\))?\s+)*)((?:(?:public|internal|open|final|private|fileprivate|package|nonisolated|static|class|override|mutating|nonmutating|lazy|dynamic|convenience|required|indirect)\s+)*)(func|var|let|struct|class|enum|protocol|actor|typealias)\s+([A-Za-z_]\w*)`)
	swiftDeclName   = regexp.MustCompile(`\b(func|var|let|case|struct|class|enum|protocol|actor|typealias|associatedtype)\s+([A-Za-z_]\w*)`)
)

// frameworkMembers are extension member names that a framework type also
// declares, so a kernel file's word may mean the framework's member:
// JSONEncoder and JSONSerialization's sortedKeys, and CGRect's isNull.
var frameworkMembers = map[string]bool{"sortedKeys": true, "isNull": true}

// extensionMember is a member a feature file adds with a top-level extension.
type extensionMember struct{ typ, feature, kind string }

// declKind sorts a declaration keyword into what a use can tell apart: a
// call can mean a function, a type's initializer or an enum case with a
// payload, but not a stored value.
func declKind(keyword string) string {
	switch keyword {
	case "func":
		return "func"
	case "var", "let":
		return "value"
	case "case":
		return "case"
	}
	return "type"
}

// swiftExtensionMembers lists the members a file's top-level, non-private
// extensions declare directly in their body: functions, properties and
// nested types, not initializers, subscripts or operators. The source must
// be blanked.
func swiftExtensionMembers(src []byte) map[string][][2]string {
	out := map[string][][2]string{} // member name to the extended type and kind
	for _, m := range swiftExtension.FindAllSubmatchIndex(src, -1) {
		if strings.Contains(string(src[m[4]:m[5]]), "private") {
			continue
		}
		typ := string(src[m[6]:m[7]])
		open := strings.IndexByte(string(src[m[1]:]), '{')
		if open < 0 {
			continue
		}
		depth := 0
		lineStart := true
		for i := m[1] + open; i < len(src); i++ {
			switch c := src[i]; c {
			case '{':
				depth++
				lineStart = depth == 1
				continue
			case '}':
				depth--
				if depth == 0 {
					i = len(src)
				}
				continue
			case '\n', ';':
				lineStart = depth == 1
				continue
			}
			if !lineStart {
				continue
			}
			// The first byte of a statement directly in the body.
			lineStart = false
			d := swiftMemberDecl.FindSubmatchIndex(src[i:])
			if d == nil || strings.Contains(string(src[i+d[4]:i+d[5]]), "private") {
				continue
			}
			name := string(src[i+d[8] : i+d[9]])
			out[name] = append(out[name], [2]string{typ, declKind(string(src[i+d[6] : i+d[7]]))})
		}
	}
	return out
}

// scanSwiftExtensionMembers finds kernel files that use a member a feature
// file adds to a type with extension, such as a service client route moved
// into extension ServiceClient in a plugin's file. A use counts only when
// every declaration its word can mean is a member that one type gains in one
// feature: a word followed by a call's ( can mean a function, a type or
// an enum case, and any other word can mean any declaration of that name.
// So overloads of one member count, and a function that shares its name with
// a property elsewhere counts where it is called. A kernel file counts a use
// after a dot (a call on a value, a static member or an implicit member
// expression), and also as a bare word, which an implicit self can reach,
// when the kernel file declares or extends the extended type; a bare word
// followed by a colon is an argument label and does not count. The symbol is
// Type.member.
func scanSwiftExtensionMembers(paths []string, blanked map[string][]byte, owner func(string) string) []ref {
	declared := map[string]map[string]int{} // name to kind to declarations
	members := map[string][]extensionMember{}
	for _, p := range paths {
		for _, m := range swiftDeclName.FindAllSubmatch(blanked[p], -1) {
			name := string(m[2])
			if declared[name] == nil {
				declared[name] = map[string]int{}
			}
			declared[name][declKind(string(m[1]))]++
		}
		feat := owner(p)
		if !features[feat] {
			continue
		}
		for name, found := range swiftExtensionMembers(blanked[p]) {
			for _, f := range found {
				members[name] = append(members[name], extensionMember{f[0], feat, f[1]})
			}
		}
	}
	// resolve returns the one member a use of name can mean, if there is one.
	resolve := func(name string, call bool) (extensionMember, bool) {
		if frameworkMembers[name] || len(members[name]) == 0 {
			return extensionMember{}, false
		}
		total := 0
		for kind, n := range declared[name] {
			if !call || kind != "value" {
				total += n
			}
		}
		var found []extensionMember
		for _, m := range members[name] {
			if !call || m.kind != "value" {
				found = append(found, m)
			}
		}
		if len(found) == 0 || len(found) != total {
			return extensionMember{}, false
		}
		for _, m := range found[1:] {
			if m.typ != found[0].typ || m.feature != found[0].feature {
				return extensionMember{}, false
			}
		}
		return found[0], true
	}
	var refs []ref
	for _, p := range paths {
		if owner(p) != ownerKernel {
			continue
		}
		src := blanked[p]
		hosts := map[string]bool{}
		for _, m := range swiftExtension.FindAllSubmatch(src, -1) {
			hosts[string(m[3])] = true
		}
		for _, m := range swiftAnyType.FindAllSubmatch(src, -1) {
			hosts[string(m[1])] = true
		}
		seen := map[string]bool{}
		for _, loc := range swiftWord.FindAllIndex(src, -1) {
			word := strings.Trim(string(src[loc[0]:loc[1]]), "`")
			if len(members[word]) == 0 {
				continue
			}
			member, ok := resolve(word, beforeCall(src, loc[1]))
			symbol := member.typ + "." + word
			if !ok || seen[symbol] {
				continue
			}
			if !afterDot(src, loc[0]) && (!hosts[member.typ] || beforeColon(src, loc[1])) {
				continue
			}
			seen[symbol] = true
			refs = append(refs, ref{p, symbol, member.feature})
		}
	}
	return refs
}

// beforeCall reports whether ( follows the word ending at i, ignoring
// spaces: a call or an initializer. A brace is not read as a trailing
// closure, since it also opens an if or guard body after a value.
func beforeCall(src []byte, i int) bool {
	for ; i < len(src) && (src[i] == ' ' || src[i] == '\t'); i++ {
	}
	return i < len(src) && src[i] == '('
}

// beforeColon reports whether a single colon follows the word ending at i,
// ignoring spaces: an argument label or a declaration's type.
func beforeColon(src []byte, i int) bool {
	for ; i < len(src) && (src[i] == ' ' || src[i] == '\t'); i++ {
	}
	return i < len(src) && src[i] == ':' && (i+1 >= len(src) || src[i+1] != ':')
}

// afterDot reports whether the word at i follows a dot, ignoring white space.
func afterDot(src []byte, i int) bool {
	for i--; i >= 0; i-- {
		switch src[i] {
		case ' ', '\t', '\n', '\r':
			continue
		case '.':
			return true
		}
		return false
	}
	return false
}

// --- allow-list ---

const allowHeader = `# Kernel check allow-list (plugin platform, item 5.17).
#
# Each entry is a reference from a kernel file to a feature symbol that phase 5
# still has to move. Entries are grouped by the plan item that removes them, then
# by kernel file. TestKernelNamesNoFeature fails on a reference this list does
# not hold, on an entry that no longer matches a reference, and on an entry under
# the wrong item. The list only shrinks, and is empty when phase 5 ends.
#
# The matching rule is in internal/kernelcheck/kernelcheck_test.go and the file
# owners are in internal/kernelcheck/owners.app.txt and owners.service.txt.
#
# After moving a feature out of the kernel, delete the entries the test reports
# as stale, or run:
#
#   KERNELCHECK_PRUNE=1 go test ./internal/kernelcheck
#
# which rewrites only an allow-list with stale entries and never adds one.
`

type allowEntry struct {
	ref
	section string
	line    int
}

type allowList struct {
	sections []string
	entries  map[string]allowEntry
}

func readAllow(file, extension string) (allowList, error) {
	b, err := os.ReadFile(file)
	if err != nil {
		return allowList{}, err
	}
	return parseAllow(file, extension, string(b))
}

var sectionLine = regexp.MustCompile(`^\[([^\]]+)\] .*: (\d+) entries in (\d+) files$`)

// parseAllow reads the allow-list. A section line states its entry and file
// counts, and they must be right, so the sizes a reader sees are true.
func parseAllow(file, extension, text string) (allowList, error) {
	keys := map[string]bool{}
	for _, s := range sections {
		keys[s.key] = true
	}
	type count struct {
		line, entries, files int
		seen                 map[string]bool
		got                  int
	}
	counts := map[string]*count{}
	var order []string
	entries := map[string]allowEntry{}
	section, kernelFile := "", ""
	for n, raw := range strings.Split(text, "\n") {
		n++
		line := strings.TrimSpace(raw)
		switch {
		case line == "" || strings.HasPrefix(line, "#"):
		case strings.HasPrefix(line, "["):
			m := sectionLine.FindStringSubmatch(line)
			if m == nil || !keys[m[1]] || counts[m[1]] != nil {
				return allowList{}, fmt.Errorf("%s:%d: want a known section once, as [item] title: N entries in M files", file, n)
			}
			c := &count{line: n, seen: map[string]bool{}}
			fmt.Sscan(m[2], &c.entries)
			fmt.Sscan(m[3], &c.files)
			counts[m[1]] = c
			order = append(order, m[1])
			section, kernelFile = m[1], ""
		case !strings.HasPrefix(raw, " "):
			if section == "" {
				return allowList{}, fmt.Errorf("%s:%d: file outside a section", file, n)
			}
			if !strings.HasSuffix(line, extension) {
				return allowList{}, fmt.Errorf("%s:%d: %s belongs in the other lane; this list holds %s sources", file, n, line, extension)
			}
			kernelFile = line
		default:
			if kernelFile == "" {
				return allowList{}, fmt.Errorf("%s:%d: symbol outside a file", file, n)
			}
			e := allowEntry{ref: ref{file: kernelFile, symbol: line}, section: section, line: n}
			if _, dup := entries[e.key()]; dup {
				return allowList{}, fmt.Errorf("%s:%d: duplicate entry %s %s", file, n, kernelFile, line)
			}
			entries[e.key()] = e
			c := counts[section]
			c.got++
			c.seen[kernelFile] = true
		}
	}
	for _, k := range order {
		c := counts[k]
		if c.got != c.entries || len(c.seen) != c.files {
			return allowList{}, fmt.Errorf("%s:%d: [%s] holds %d entries in %d files, not %d in %d; "+
				"correct the line or run KERNELCHECK_PRUNE=1 go test ./internal/kernelcheck", file, c.line, k, c.got, len(c.seen), c.entries, c.files)
		}
	}
	return allowList{sections: order, entries: entries}, nil
}

func formatAllow(list allowList) string {
	var b strings.Builder
	b.WriteString(allowHeader)
	bySection := map[string][]ref{}
	for _, section := range list.sections {
		bySection[section] = nil
	}
	for _, e := range list.entries {
		bySection[e.section] = append(bySection[e.section], e.ref)
	}
	for _, s := range sections {
		rs, present := bySection[s.key]
		if !present {
			continue
		}
		files := map[string]bool{}
		for _, r := range rs {
			files[r.file] = true
		}
		fmt.Fprintf(&b, "\n[%s] %s: %d entries in %d files\n", s.key, s.title, len(rs), len(files))
		sort.Slice(rs, func(i, j int) bool {
			if rs[i].file != rs[j].file {
				return rs[i].file < rs[j].file
			}
			return rs[i].symbol < rs[j].symbol
		})
		last := ""
		for _, r := range rs {
			if r.file != last {
				fmt.Fprintf(&b, "%s\n", r.file)
				last = r.file
			}
			fmt.Fprintf(&b, "    %s\n", r.symbol)
		}
	}
	return b.String()
}

// --- the check ---

func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func readAll(t *testing.T, root string, files []string) map[string][]byte {
	t.Helper()
	out := make(map[string][]byte, len(files))
	for _, f := range files {
		b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(f)))
		if err != nil {
			t.Fatal(err)
		}
		out[f] = b
	}
	return out
}

func TestKernelNamesNoFeature(t *testing.T) {
	root := repoRoot(t)
	rules := map[string][]*ownerRule{}
	for _, file := range []string{appOwnersFile, serviceOwnersFile} {
		var err error
		rules[file], err = readOwners(file)
		if err != nil {
			t.Fatal(err)
		}
	}
	goFiles, swiftFiles, err := sourceFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	owners := map[string]string{}
	for _, files := range [][]string{goFiles, swiftFiles} {
		for _, f := range files {
			file := ownerMap(f)
			owners[f] = ownerOf(rules[file], f)
			if owners[f] == "" {
				t.Errorf("%s: %s has no owner; add a kernel or feature owner rule", file, f)
			}
		}
	}
	for _, file := range []string{appOwnersFile, serviceOwnersFile} {
		for _, r := range rules[file] {
			if !r.used {
				t.Errorf("%s:%d: %s matches no file in this lane; remove the line", file, r.line, r.pattern)
			}
		}
	}
	owner := func(f string) string { return owners[f] }

	goRefs, err := scanGo(readAll(t, root, goFiles), owner)
	if err != nil {
		t.Fatal(err)
	}
	swiftRefs := scanSwift(readAll(t, root, swiftFiles), owner)
	prune := os.Getenv("KERNELCHECK_PRUNE") != ""
	checkAllow(t, appAllowFile, ".swift", appOwnersFile, swiftRefs, prune)
	checkAllow(t, serviceAllowFile, ".go", serviceOwnersFile, goRefs, prune)
}

// pruneAllow deletes only entries the scanner no longer sees. In particular,
// a misplaced entry keeps its section so the checker still reports it.
func pruneAllow(file string, refs []ref, list allowList) (bool, error) {
	live := map[string]bool{}
	for _, r := range refs {
		live[r.key()] = true
	}
	keep := allowList{sections: list.sections, entries: map[string]allowEntry{}}
	for k, e := range list.entries {
		if live[k] {
			keep.entries[k] = e
		}
	}
	if len(keep.entries) == len(list.entries) {
		return false, nil
	}
	return true, os.WriteFile(file, []byte(formatAllow(keep)), 0o644)
}

func checkAllow(t *testing.T, file, extension, ownerFile string, refs []ref, prune bool) {
	t.Helper()
	list, err := readAllow(file, extension)
	if err != nil {
		t.Error(err)
		return
	}
	if prune {
		changed, err := pruneAllow(file, refs, list)
		if err != nil {
			t.Error(err)
			return
		}
		if changed {
			list, err = readAllow(file, extension)
			if err != nil {
				t.Error(err)
				return
			}
			t.Logf("wrote %s with %d entries", file, len(list.entries))
		}
	}

	added, stale, misplaced := compareAllow(file, refs, list.entries)
	for _, m := range misplaced {
		t.Error(m)
	}
	if len(added) > 0 {
		t.Errorf("%s: a kernel file names a feature. Move the reference into the feature's system plugin, "+
			"or make the file a feature file in %s if it belongs to one. The allow-list only shrinks.\n  %s",
			file, ownerFile, strings.Join(added, "\n  "))
	}
	if len(stale) > 0 {
		t.Errorf("these allow-list entries no longer match a reference. Delete them, or run "+
			"KERNELCHECK_PRUNE=1 go test ./internal/kernelcheck:\n  %s", strings.Join(stale, "\n  "))
	}
}

// compareAllow returns the references the allow-list does not hold, the
// entries that match no reference, and the entries under the wrong item.
func compareAllow(file string, refs []ref, allow map[string]allowEntry) (added, stale, misplaced []string) {
	current := map[string]bool{}
	for _, r := range refs {
		current[r.key()] = true
		e, ok := allow[r.key()]
		if !ok {
			added = append(added, fmt.Sprintf("%s names %s (%s, item %s)", r.file, r.symbol, r.feature, itemFor(r.file, r.feature)))
			continue
		}
		if want := itemFor(r.file, r.feature); e.section != want {
			misplaced = append(misplaced, fmt.Sprintf("%s:%d: %s %s belongs under [%s], not [%s]", file, e.line, r.file, r.symbol, want, e.section))
		}
	}
	for k, e := range allow {
		if !current[k] {
			stale = append(stale, fmt.Sprintf("%s:%d: [%s] %s %s", file, e.line, e.section, e.file, e.symbol))
		}
	}
	sort.Strings(added)
	sort.Strings(stale)
	sort.Strings(misplaced)
	return added, stale, misplaced
}
