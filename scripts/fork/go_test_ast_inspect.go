// Command go_test_ast_inspect analyzes Go test and helper files using the
// standard library go/parser and go/ast packages so CI test selection never
// relies on fragile regexes over Go source text.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"go/ast"
	"go/doc"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

type inspectRequest struct {
	PkgDir               string   `json:"pkg_dir"`
	AllUnitTestFiles     []string `json:"all_unit_test_files,omitempty"`
	AllIntegTestFiles    []string `json:"all_integ_test_files"`
	ExtraTestFiles       []string `json:"extra_test_files"`
	UnitOnlyNonTestFiles []string `json:"unit_only_non_test_files,omitempty"`
	UnitOnlyTestFiles    []string `json:"unit_only_test_files,omitempty"`
	ApprovedStubFiles    []string `json:"approved_stub_files"`
}

type inspectResult struct {
	SafeToFilter               bool     `json:"safe_to_filter"`
	FallbackReason             string   `json:"fallback_reason,omitempty"`
	ASTDiscoveryExact          bool     `json:"ast_discovery_exact"`
	ASTDiscoveryFallbackReason string   `json:"ast_discovery_fallback_reason,omitempty"`
	UnitRunnableTests          []string `json:"unit_runnable_tests,omitempty"`
	IntegRunnableTests         []string `json:"integ_runnable_tests,omitempty"`
	DeltaDeclaredTests         []string `json:"delta_declared_tests"`
	ConsumerTests              []string `json:"consumer_tests"`
	ConsumerFiles              []string `json:"consumer_files"`
	InitSideEffects            []string `json:"init_side_effects,omitempty"`
	TestMainHarnesses          []string `json:"test_main_harnesses,omitempty"`
	UnapprovedStubs            []string `json:"unapproved_stubs,omitempty"`
	NonGoFiles                 []string `json:"non_go_files,omitempty"`
	ReferencedSymbol           []string `json:"referenced_symbols,omitempty"`
}

type fileAnalysis struct {
	name                string
	pkgName             string
	hasInitSideEffect   bool
	hasTestMainHarness  bool
	astDiscoveryExact   bool
	astDiscoveryReason  string
	candidateTests      []string
	runnableTests       []string
	definedIdents       map[string]struct{}
	methodReceiverTypes map[string]struct{}
	usedIdents          map[string]struct{}
}

// isTestName mirrors Go's cmd/go/internal/load.isTest rule:
// name must start with prefix, and if longer, the next rune must not be lowercase.
func isTestName(name, prefix string) bool {
	if !strings.HasPrefix(name, prefix) {
		return false
	}
	if len(name) == len(prefix) {
		return true
	}
	r, _ := utf8.DecodeRuneInString(name[len(prefix):])
	return !unicode.IsLower(r)
}

func countFieldParams(fl *ast.FieldList) int {
	if fl == nil {
		return 0
	}
	n := 0
	for _, f := range fl.List {
		if len(f.Names) == 0 {
			n++
		} else {
			n += len(f.Names)
		}
	}
	return n
}

// singleStarSelectorType returns (pkgIdent, typeName, true) if expr is `*pkg.Type`.
func singleStarSelectorType(expr ast.Expr) (string, string, bool) {
	star, ok := expr.(*ast.StarExpr)
	if !ok {
		return "", "", false
	}
	sel, ok := star.X.(*ast.SelectorExpr)
	if !ok {
		return "", "", false
	}
	pkg, ok := sel.X.(*ast.Ident)
	if !ok {
		return "", "", false
	}
	return pkg.Name, sel.Sel.Name, true
}

// isCandidateTestFunc returns true for any non-receiver function whose name
// starts with Test, Fuzz, or Example.
func isCandidateTestFunc(fn *ast.FuncDecl) bool {
	if fn.Recv != nil || fn.Name == nil {
		return false
	}
	name := fn.Name.Name
	return strings.HasPrefix(name, "Test") ||
		strings.HasPrefix(name, "Fuzz") ||
		strings.HasPrefix(name, "Example")
}

func receiverBaseTypeName(expr ast.Expr) string {
	switch t := expr.(type) {
	case *ast.StarExpr:
		return receiverBaseTypeName(t.X)
	case *ast.IndexExpr:
		return receiverBaseTypeName(t.X)
	case *ast.IndexListExpr:
		return receiverBaseTypeName(t.X)
	case *ast.Ident:
		return t.Name
	default:
		return ""
	}
}

// isNilInterfaceCheck reports whether call is the compile-time idiom `(*T)(nil)`.
func isNilInterfaceCheck(call *ast.CallExpr) bool {
	if len(call.Args) != 1 {
		return false
	}
	argIdent, ok := call.Args[0].(*ast.Ident)
	if !ok || argIdent.Name != "nil" {
		return false
	}
	paren, ok := call.Fun.(*ast.ParenExpr)
	if !ok {
		return false
	}
	_, isStar := paren.X.(*ast.StarExpr)
	return isStar
}

func isPureAppend(call *ast.CallExpr) bool {
	if len(call.Args) == 0 {
		return false
	}
	switch first := call.Args[0].(type) {
	case *ast.CompositeLit:
		return true
	case *ast.Ident:
		return first.Name == "nil"
	case *ast.CallExpr:
		if id, ok := first.Fun.(*ast.Ident); ok && (id.Name == "append" || id.Name == "make") {
			if id.Name == "make" {
				return true
			}
			return isPureAppend(first)
		}
	}
	return false
}

// isPureInitializerCall recognizes standard pure constructors/conversions used
// in Go test package-level vars (e.g., errors.New, regexp.MustCompile, []byte(...)).
// Any blank-identifier assignment `var _ = f()` is handled separately and never
// allowed through this allowlist unless it is `(*T)(nil)`.
func isPureInitializerCall(call *ast.CallExpr) bool {
	if isNilInterfaceCheck(call) {
		return true
	}
	switch fn := call.Fun.(type) {
	case *ast.ArrayType, *ast.MapType, *ast.ChanType, *ast.FuncType, *ast.StructType, *ast.InterfaceType:
		return true
	case *ast.ParenExpr:
		// Type conversion like (*T)(x) or ([]byte)(x)
		return true
	case *ast.Ident:
		switch fn.Name {
		case "make", "new", "len", "cap", "complex", "real", "imag", "min", "max",
			"bool", "byte", "rune", "string", "error", "any",
			"int", "int8", "int16", "int32", "int64",
			"uint", "uint8", "uint16", "uint32", "uint64", "uintptr",
			"float32", "float64", "complex64", "complex128":
			return true
		case "append":
			return isPureAppend(call)
		}
	case *ast.SelectorExpr:
		pkg, ok := fn.X.(*ast.Ident)
		if !ok {
			return false
		}
		key := pkg.Name + "." + fn.Sel.Name
		switch key {
		case "errors.New", "fmt.Errorf", "regexp.MustCompile", "regexp.MustCompilePOSIX",
			"time.Date", "time.FixedZone", "time.Unix", "time.Duration",
			"strings.NewReplacer", "bytes.NewBufferString", "math.Inf", "math.NaN",
			"http.HandlerFunc", "json.RawMessage":
			return true
		}
	}
	return false
}

func isPureLocalFunc(fn *ast.FuncDecl) bool {
	if fn == nil || fn.Recv != nil || fn.Body == nil {
		return false
	}
	// Collect local variable / parameter / range variable names declared inside fn.
	locals := make(map[string]struct{})
	if fn.Type != nil && fn.Type.Params != nil {
		for _, field := range fn.Type.Params.List {
			for _, id := range field.Names {
				locals[id.Name] = struct{}{}
			}
		}
	}
	if fn.Type != nil && fn.Type.Results != nil {
		for _, field := range fn.Type.Results.List {
			for _, id := range field.Names {
				locals[id.Name] = struct{}{}
			}
		}
	}
	pure := true
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		if !pure || n == nil {
			return false
		}
		switch s := n.(type) {
		case *ast.GoStmt, *ast.SendStmt, *ast.DeferStmt:
			pure = false
			return false
		case *ast.ValueSpec:
			for _, id := range s.Names {
				locals[id.Name] = struct{}{}
			}
		case *ast.RangeStmt:
			if id, ok := s.Key.(*ast.Ident); ok {
				locals[id.Name] = struct{}{}
			}
			if id, ok := s.Value.(*ast.Ident); ok {
				locals[id.Name] = struct{}{}
			}
		case *ast.AssignStmt:
			if s.Tok == token.DEFINE {
				for _, lhs := range s.Lhs {
					if id, ok := lhs.(*ast.Ident); ok {
						locals[id.Name] = struct{}{}
					}
				}
			} else {
				// Any assignment to non-local identifier could mutate package state.
				for _, lhs := range s.Lhs {
					id, ok := lhs.(*ast.Ident)
					if !ok {
						pure = false
						return false
					}
					if id.Name != "_" {
						if _, isLocal := locals[id.Name]; !isLocal {
							pure = false
							return false
						}
					}
				}
			}
		case *ast.IncDecStmt:
			id, ok := s.X.(*ast.Ident)
			if !ok {
				pure = false
				return false
			}
			if _, isLocal := locals[id.Name]; !isLocal {
				pure = false
				return false
			}
		case *ast.CallExpr:
			if isPureInitializerCall(s) {
				return true
			}
			// Allow method calls strictly on local variables (e.g., b.WriteString, b.String).
			if sel, ok := s.Fun.(*ast.SelectorExpr); ok {
				if recv, ok := sel.X.(*ast.Ident); ok {
					if _, isLocal := locals[recv.Name]; isLocal {
						return true
					}
				}
			}
			pure = false
			return false
		}
		return true
	})
	return pure
}

func varDeclHasSideEffect(decl *ast.GenDecl, sameFileFuncs map[string]*ast.FuncDecl) bool {
	if decl.Tok != token.VAR {
		return false
	}
	for _, spec := range decl.Specs {
		vs, ok := spec.(*ast.ValueSpec)
		if !ok || len(vs.Values) == 0 {
			continue
		}
		hasBlankLHS := false
		for _, id := range vs.Names {
			if id != nil && id.Name == "_" {
				hasBlankLHS = true
				break
			}
		}
		for _, val := range vs.Values {
			sideEffect := false
			ast.Inspect(val, func(n ast.Node) bool {
				if sideEffect || n == nil {
					return false
				}
				// Uninvoked function literals do not execute during package init;
				// immediately invoked ones (func(){...}()) are caught by CallExpr first.
				if _, isFuncLit := n.(*ast.FuncLit); isFuncLit {
					return false
				}
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				if hasBlankLHS {
					// `var _ = someCall()` exists solely for init side effects;
					// only allow the compile-time interface check `var _ I = (*T)(nil)`.
					if !isNilInterfaceCheck(call) {
						sideEffect = true
						return false
					}
					return true
				}
				if isPureInitializerCall(call) {
					return true
				}
				if id, ok := call.Fun.(*ast.Ident); ok {
					if target, exists := sameFileFuncs[id.Name]; exists && isPureLocalFunc(target) {
						return true
					}
				}
				sideEffect = true
				return false
			})
			if sideEffect {
				return true
			}
		}
	}
	return false
}

func analyzeFile(path, relName string) (*fileAnalysis, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, nil, parser.ParseComments)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", relName, err)
	}

	fa := &fileAnalysis{
		name:                relName,
		pkgName:             file.Name.Name,
		astDiscoveryExact:   true,
		definedIdents:       make(map[string]struct{}),
		methodReceiverTypes: make(map[string]struct{}),
		usedIdents:          make(map[string]struct{}),
	}

	// Collect all local identifiers bound to the stdlib "testing" package.
	testingAliases := make(map[string]struct{})
	for _, imp := range file.Imports {
		if imp.Path == nil {
			continue
		}
		importPath, err := strconv.Unquote(imp.Path.Value)
		if err != nil || importPath != "testing" {
			continue
		}
		if imp.Name == nil {
			testingAliases["testing"] = struct{}{}
		} else if imp.Name.Name == "." {
			fa.astDiscoveryExact = false
			fa.astDiscoveryReason = fmt.Sprintf("dot-import of testing in %s", relName)
		} else if imp.Name.Name != "_" {
			testingAliases[imp.Name.Name] = struct{}{}
		}
	}

	// Collect runnable Example* functions using Go's own go/doc.Examples logic.
	runnableSet := make(map[string]struct{})
	for _, ex := range doc.Examples(file) {
		if ex.Output != "" || ex.EmptyOutput {
			runnableSet["Example"+ex.Name] = struct{}{}
		}
	}

	sameFileFuncs := make(map[string]*ast.FuncDecl)
	for _, decl := range file.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Name != nil {
			sameFileFuncs[fn.Name.Name] = fn
		}
	}

	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			if d.Name == nil {
				continue
			}
			if d.Recv != nil {
				// Track receiver base type so method-only stub files and helper
				// methods cannot bypass shared-symbol checks or break closure,
				// without polluting global symbol matching with generic method names.
				if len(d.Recv.List) > 0 {
					if base := receiverBaseTypeName(d.Recv.List[0].Type); base != "" && base != "_" {
						fa.methodReceiverTypes[base] = struct{}{}
					}
				}
				continue
			}
			if d.Name.Name == "init" {
				fa.hasInitSideEffect = true
			} else if isCandidateTestFunc(d) {
				fa.candidateTests = append(fa.candidateTests, d.Name.Name)
				name := d.Name.Name
				hasTypeParams := d.Type != nil && d.Type.TypeParams != nil && len(d.Type.TypeParams.List) > 0
				hasResults := d.Type != nil && d.Type.Results != nil && len(d.Type.Results.List) > 0
				paramCount := 0
				if d.Type != nil {
					paramCount = countFieldParams(d.Type.Params)
				}
				switch {
				case isTestName(name, "Test"):
					if hasTypeParams || hasResults || paramCount != 1 {
						fa.astDiscoveryExact = false
						fa.astDiscoveryReason = fmt.Sprintf("non-standard Test signature %s in %s", name, relName)
						if name == "TestMain" {
							fa.hasTestMainHarness = true
						}
					} else {
						pkgIdent, typeName, ok := singleStarSelectorType(d.Type.Params.List[0].Type)
						_, isTesting := testingAliases[pkgIdent]
						if ok && isTesting && typeName == "T" {
							runnableSet[name] = struct{}{}
						} else if ok && isTesting && typeName == "M" && name == "TestMain" {
							// Standard TestMain(m *testing.M) harness entry point: not listed by -test.list,
							// and can alter setup/teardown for every test in the package.
							fa.hasTestMainHarness = true
						} else {
							fa.astDiscoveryExact = false
							fa.astDiscoveryReason = fmt.Sprintf("unrecognized Test parameter type for %s in %s", name, relName)
							if name == "TestMain" {
								fa.hasTestMainHarness = true
							}
						}
					}
				case isTestName(name, "Fuzz"):
					if hasTypeParams || hasResults || paramCount != 1 {
						fa.astDiscoveryExact = false
						fa.astDiscoveryReason = fmt.Sprintf("non-standard Fuzz signature %s in %s", name, relName)
					} else {
						pkgIdent, typeName, ok := singleStarSelectorType(d.Type.Params.List[0].Type)
						_, isTesting := testingAliases[pkgIdent]
						if ok && isTesting && typeName == "F" {
							runnableSet[name] = struct{}{}
						} else {
							fa.astDiscoveryExact = false
							fa.astDiscoveryReason = fmt.Sprintf("unrecognized Fuzz parameter type for %s in %s", name, relName)
						}
					}
				case isTestName(name, "Example"):
					// Handled via go/doc.Examples above; flag unusual signatures fail-closed.
					if hasTypeParams || hasResults || paramCount != 0 {
						fa.astDiscoveryExact = false
						fa.astDiscoveryReason = fmt.Sprintf("non-standard Example signature %s in %s", name, relName)
					}
				}
			} else if d.Name.Name != "_" {
				fa.definedIdents[d.Name.Name] = struct{}{}
			}
		case *ast.GenDecl:
			if varDeclHasSideEffect(d, sameFileFuncs) {
				fa.hasInitSideEffect = true
			}
			for _, spec := range d.Specs {
				switch s := spec.(type) {
				case *ast.TypeSpec:
					if s.Name != nil && s.Name.Name != "_" {
						fa.definedIdents[s.Name.Name] = struct{}{}
					}
				case *ast.ValueSpec:
					for _, id := range s.Names {
						if id != nil && id.Name != "_" {
							fa.definedIdents[id.Name] = struct{}{}
						}
					}
				}
			}
		}
	}

	ast.Inspect(file, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok && id.Name != "_" {
			fa.usedIdents[id.Name] = struct{}{}
		}
		return true
	})

	for name := range runnableSet {
		fa.runnableTests = append(fa.runnableTests, name)
	}
	sort.Strings(fa.runnableTests)
	sort.Strings(fa.candidateTests)
	return fa, nil
}

func runInspect(req inspectRequest) (inspectResult, error) {
	approvedSet := make(map[string]struct{}, len(req.ApprovedStubFiles))
	for _, f := range req.ApprovedStubFiles {
		approvedSet[f] = struct{}{}
	}
	extraSet := make(map[string]struct{}, len(req.ExtraTestFiles))
	for _, f := range req.ExtraTestFiles {
		extraSet[f] = struct{}{}
	}

	res := inspectResult{
		SafeToFilter:       true,
		ASTDiscoveryExact:  len(req.AllUnitTestFiles) > 0 && len(req.AllIntegTestFiles) > 0,
		DeltaDeclaredTests: []string{},
		ConsumerTests:      []string{},
		ConsumerFiles:      []string{},
	}

	// Never feed non-.go files (e.g., .s, embedded assets, .syso) to go/parser.
	checkGoFiles := func(files []string) {
		for _, rel := range files {
			if !strings.HasSuffix(rel, ".go") {
				res.NonGoFiles = append(res.NonGoFiles, rel)
				res.SafeToFilter = false
			}
		}
	}
	checkGoFiles(req.UnitOnlyNonTestFiles)
	checkGoFiles(req.UnitOnlyTestFiles)
	checkGoFiles(req.AllUnitTestFiles)
	checkGoFiles(req.AllIntegTestFiles)
	checkGoFiles(req.ExtraTestFiles)
	if !res.SafeToFilter {
		sort.Strings(res.NonGoFiles)
		res.FallbackReason = fmt.Sprintf("non-Go build file(s) require whole-package execution: %v", res.NonGoFiles)
		return res, nil
	}

	// Cache file analyses so files present in both unit and integration sets are parsed once.
	fileCache := make(map[string]*fileAnalysis, len(req.AllIntegTestFiles)+len(req.AllUnitTestFiles))
	getAnalysis := func(rel string) (*fileAnalysis, error) {
		if fa, ok := fileCache[rel]; ok {
			return fa, nil
		}
		fa, err := analyzeFile(filepath.Join(req.PkgDir, rel), rel)
		if err != nil {
			return nil, err
		}
		fileCache[rel] = fa
		return fa, nil
	}

	// 0. Check unit-only non-test and unit-only test files for init(), package-level
	// var side effects, or a unit-only TestMain(*testing.M) harness whose absence in
	// integration could change package-wide test behavior.
	initSideEffectSet := make(map[string]struct{})
	testMainHarnessSet := make(map[string]struct{})
	for _, rel := range req.UnitOnlyNonTestFiles {
		fa, err := getAnalysis(rel)
		if err != nil {
			return inspectResult{}, err
		}
		if fa.hasInitSideEffect {
			initSideEffectSet[rel] = struct{}{}
			res.SafeToFilter = false
		}
	}
	for _, rel := range req.UnitOnlyTestFiles {
		fa, err := getAnalysis(rel)
		if err != nil {
			return inspectResult{}, err
		}
		if fa.hasInitSideEffect {
			initSideEffectSet[rel] = struct{}{}
			res.SafeToFilter = false
		}
		if fa.hasTestMainHarness {
			testMainHarnessSet[rel] = struct{}{}
			res.SafeToFilter = false
		}
	}

	analyses := make(map[string]*fileAnalysis, len(req.AllIntegTestFiles))
	integRunnableSet := make(map[string]struct{})
	for _, rel := range req.AllIntegTestFiles {
		fa, err := getAnalysis(rel)
		if err != nil {
			return inspectResult{}, err
		}
		analyses[rel] = fa
		if !fa.astDiscoveryExact && res.ASTDiscoveryExact {
			res.ASTDiscoveryExact = false
			res.ASTDiscoveryFallbackReason = fa.astDiscoveryReason
		}
		for _, name := range fa.runnableTests {
			integRunnableSet[name] = struct{}{}
		}
	}

	unitRunnableSet := make(map[string]struct{})
	for _, rel := range req.AllUnitTestFiles {
		fa, err := getAnalysis(rel)
		if err != nil {
			return inspectResult{}, err
		}
		if !fa.astDiscoveryExact && res.ASTDiscoveryExact {
			res.ASTDiscoveryExact = false
			res.ASTDiscoveryFallbackReason = fa.astDiscoveryReason
		}
		for _, name := range fa.runnableTests {
			unitRunnableSet[name] = struct{}{}
		}
	}

	if res.ASTDiscoveryExact {
		for name := range unitRunnableSet {
			res.UnitRunnableTests = append(res.UnitRunnableTests, name)
		}
		for name := range integRunnableSet {
			res.IntegRunnableTests = append(res.IntegRunnableTests, name)
		}
		sort.Strings(res.UnitRunnableTests)
		sort.Strings(res.IntegRunnableTests)
	}

	// 1. Inspect all integration-delta test files for init/var side effects,
	// declared test names (including same-name different-implementation tests),
	// and shared type/func/var/const/method stub definitions.
	deltaDeclaredSet := make(map[string]struct{})
	seedSymbolsByPkg := make(map[string]map[string]struct{})

	for _, rel := range req.ExtraTestFiles {
		fa, ok := analyses[rel]
		if !ok {
			res.SafeToFilter = false
			res.FallbackReason = fmt.Sprintf("extra file %q missing from integration file set", rel)
			return res, nil
		}
		for _, fn := range fa.candidateTests {
			deltaDeclaredSet[fn] = struct{}{}
		}
		if fa.hasInitSideEffect {
			initSideEffectSet[rel] = struct{}{}
			res.SafeToFilter = false
		}
		if fa.hasTestMainHarness {
			testMainHarnessSet[rel] = struct{}{}
			res.SafeToFilter = false
		}

		// Collect symbols defined or extended via receiver methods by this delta file.
		deltaSymbols := make(map[string]struct{}, len(fa.definedIdents)+len(fa.methodReceiverTypes))
		for sym := range fa.definedIdents {
			deltaSymbols[sym] = struct{}{}
		}
		for recv := range fa.methodReceiverTypes {
			deltaSymbols[recv] = struct{}{}
		}
		if len(deltaSymbols) == 0 {
			continue
		}

		// Determine if any shared (non-extra) file in the same Go package references
		// any defined symbol or receiver type extended by this delta file.
		sharedTouches := false
		for otherRel, other := range analyses {
			if _, isExtra := extraSet[otherRel]; isExtra {
				continue
			}
			if other.pkgName != fa.pkgName {
				continue
			}
			for sym := range deltaSymbols {
				if _, used := other.usedIdents[sym]; used {
					sharedTouches = true
					break
				}
			}
			if sharedTouches {
				break
			}
		}

		if !sharedTouches {
			continue
		}

		if _, approved := approvedSet[rel]; !approved {
			res.UnapprovedStubs = append(res.UnapprovedStubs, rel)
			res.SafeToFilter = false
			continue
		}

		if seedSymbolsByPkg[fa.pkgName] == nil {
			seedSymbolsByPkg[fa.pkgName] = make(map[string]struct{})
		}
		for sym := range deltaSymbols {
			seedSymbolsByPkg[fa.pkgName][sym] = struct{}{}
		}
	}

	for f := range initSideEffectSet {
		res.InitSideEffects = append(res.InitSideEffects, f)
	}
	for f := range testMainHarnessSet {
		res.TestMainHarnesses = append(res.TestMainHarnesses, f)
	}
	sort.Strings(res.InitSideEffects)
	sort.Strings(res.TestMainHarnesses)
	sort.Strings(res.UnapprovedStubs)
	for t := range deltaDeclaredSet {
		res.DeltaDeclaredTests = append(res.DeltaDeclaredTests, t)
	}
	sort.Strings(res.DeltaDeclaredTests)

	if !res.SafeToFilter {
		reasons := []string{}
		if len(res.InitSideEffects) > 0 {
			reasons = append(reasons, fmt.Sprintf("init/var side effect in file(s): %v", res.InitSideEffects))
		}
		if len(res.TestMainHarnesses) > 0 {
			reasons = append(reasons, fmt.Sprintf("TestMain(*testing.M) harness differs between unit and integration in file(s): %v", res.TestMainHarnesses))
		}
		if len(res.UnapprovedStubs) > 0 {
			reasons = append(reasons, fmt.Sprintf("unapproved shared stub/method delta file(s): %v", res.UnapprovedStubs))
		}
		res.FallbackReason = strings.Join(reasons, "; ")
		return res, nil
	}

	// 2. Compute transitive closure over shared files in the same Go package for
	// approved !unit stub files (including helper functions, vars, types, and methods).
	consumerFileSet := make(map[string]struct{})
	consumerTestSet := make(map[string]struct{})
	trackedSymbols := make(map[string]struct{})

	for pkgName, activeSyms := range seedSymbolsByPkg {
		for sym := range activeSyms {
			trackedSymbols[sym] = struct{}{}
		}
		changed := true
		for changed {
			changed = false
			for rel, fa := range analyses {
				if _, isExtra := extraSet[rel]; isExtra {
					continue
				}
				if fa.pkgName != pkgName {
					continue
				}
				if _, already := consumerFileSet[rel]; already {
					continue
				}
				touches := false
				for sym := range activeSyms {
					if _, used := fa.usedIdents[sym]; used {
						touches = true
						break
					}
				}
				if !touches {
					continue
				}
				consumerFileSet[rel] = struct{}{}
				for _, fn := range fa.candidateTests {
					consumerTestSet[fn] = struct{}{}
				}
				for defSym := range fa.definedIdents {
					if _, exists := activeSyms[defSym]; !exists {
						activeSyms[defSym] = struct{}{}
						trackedSymbols[defSym] = struct{}{}
						changed = true
					}
				}
				for recv := range fa.methodReceiverTypes {
					if _, exists := activeSyms[recv]; !exists {
						activeSyms[recv] = struct{}{}
						trackedSymbols[recv] = struct{}{}
						changed = true
					}
				}
			}
		}
	}

	for f := range consumerFileSet {
		res.ConsumerFiles = append(res.ConsumerFiles, f)
	}
	for t := range consumerTestSet {
		res.ConsumerTests = append(res.ConsumerTests, t)
	}
	for s := range trackedSymbols {
		res.ReferencedSymbol = append(res.ReferencedSymbol, s)
	}
	sort.Strings(res.ConsumerFiles)
	sort.Strings(res.ConsumerTests)
	sort.Strings(res.ReferencedSymbol)
	return res, nil
}

func main() {
	reqPath := flag.String("request", "", "Path to JSON request file (or - for stdin)")
	flag.Parse()

	var raw []byte
	var err error
	if *reqPath == "" || *reqPath == "-" {
		raw, err = os.ReadFile("/dev/stdin")
	} else {
		raw, err = os.ReadFile(*reqPath)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "read request: %v\n", err)
		os.Exit(2)
	}

	var req inspectRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		fmt.Fprintf(os.Stderr, "unmarshal request: %v\n", err)
		os.Exit(2)
	}

	res, err := runInspect(req)
	if err != nil {
		fmt.Fprintf(os.Stderr, "inspect error: %v\n", err)
		os.Exit(1)
	}

	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(res); err != nil {
		fmt.Fprintf(os.Stderr, "encode result: %v\n", err)
		os.Exit(1)
	}
}
