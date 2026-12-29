package routes

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func architectureGuardRepoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	require.True(t, ok, "unable to resolve current test path")
	// backend/internal/server/routes/architecture_guard_test.go -> repo root
	root := filepath.Clean(filepath.Join(filepath.Dir(file), "..", "..", "..", ".."))
	_, err := os.Stat(filepath.Join(root, "AGENTS.md"))
	require.NoError(t, err, "resolved repo root %s is missing AGENTS.md", root)
	return root
}

func normalizeGuardRoutePath(p string) string {
	p = strings.TrimSpace(p)
	if idx := strings.IndexByte(p, '?'); idx >= 0 {
		p = p[:idx]
	}
	if p != "/" {
		p = strings.TrimSuffix(p, "/")
	}
	parts := strings.Split(p, "/")
	for i, seg := range parts {
		if strings.HasPrefix(seg, ":") || strings.HasPrefix(seg, "*") {
			parts[i] = ":param"
		}
	}
	return strings.Join(parts, "/")
}

func resolveCLIStringExprs(expr ast.Expr, consts map[string]string, locals map[string][]string) ([]string, bool) {
	switch e := expr.(type) {
	case *ast.BasicLit:
		if e.Kind != token.STRING {
			return nil, false
		}
		v, err := strconv.Unquote(e.Value)
		if err != nil {
			return nil, false
		}
		return []string{v}, true
	case *ast.Ident:
		if vals, ok := locals[e.Name]; ok && len(vals) > 0 {
			return vals, true
		}
		if v, ok := consts[e.Name]; ok {
			return []string{v}, true
		}
		return []string{":param"}, true
	case *ast.BinaryExpr:
		if e.Op != token.ADD {
			return nil, false
		}
		lefts, lok := resolveCLIStringExprs(e.X, consts, locals)
		rights, rok := resolveCLIStringExprs(e.Y, consts, locals)
		if !lok || !rok {
			return nil, false
		}
		var out []string
		for _, l := range lefts {
			for _, r := range rights {
				if l == ":param" && r == ":param" {
					continue
				}
				out = append(out, l+r)
			}
		}
		return out, len(out) > 0
	case *ast.CallExpr:
		// Dynamic path segments such as url.PathEscape(id) normalize to :param.
		return []string{":param"}, true
	case *ast.SelectorExpr:
		return []string{":param"}, true
	case *ast.IndexExpr:
		return []string{":param"}, true
	default:
		return nil, false
	}
}

func collectLocalPathVars(body *ast.BlockStmt, consts map[string]string) map[string][]string {
	locals := make(map[string][]string)
	if body == nil {
		return locals
	}
	// Two passes resolve simple chained local variables such as canvasPath -> path.
	for pass := 0; pass < 2; pass++ {
		ast.Inspect(body, func(n ast.Node) bool {
			assign, ok := n.(*ast.AssignStmt)
			if !ok || (assign.Tok != token.DEFINE && assign.Tok != token.ASSIGN) {
				return true
			}
			for i, lhs := range assign.Lhs {
				if i >= len(assign.Rhs) {
					continue
				}
				id, ok := lhs.(*ast.Ident)
				if !ok {
					continue
				}
				vals, ok := resolveCLIStringExprs(assign.Rhs[i], consts, locals)
				if !ok {
					continue
				}
				for _, v := range vals {
					if !strings.HasPrefix(v, "/") {
						continue
					}
					seen := false
					for _, existing := range locals[id.Name] {
						if existing == v {
							seen = true
							break
						}
					}
					if !seen {
						locals[id.Name] = append(locals[id.Name], v)
					}
				}
			}
			return true
		})
	}
	return locals
}

func resolveCLIHTTPMethod(expr ast.Expr) string {
	if expr == nil {
		return http.MethodGet
	}
	switch e := expr.(type) {
	case *ast.BasicLit:
		if e.Kind == token.STRING {
			if v, err := strconv.Unquote(e.Value); err == nil && strings.TrimSpace(v) != "" {
				return strings.ToUpper(strings.TrimSpace(v))
			}
		}
	case *ast.SelectorExpr:
		switch e.Sel.Name {
		case "MethodGet":
			return http.MethodGet
		case "MethodPost":
			return http.MethodPost
		case "MethodPut":
			return http.MethodPut
		case "MethodPatch":
			return http.MethodPatch
		case "MethodDelete":
			return http.MethodDelete
		}
	}
	return ""
}

// TestArchitectureGuardCLIRoutesRegistered prevents H-01 regressions where the
// CLI invokes a /api/v1/cli/v1/* path that is missing from backend routes/cli.go.
func TestArchitectureGuardCLIRoutesRegistered(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	cfg := &config.Config{}
	h := mcpRouteHandlers()
	h.CLIOAuth = handler.NewCLIOAuthHandler(service.NewCLIOAuthService(nil, nil), nil, nil, cfg)
	h.CanvasExport = &handler.CanvasExportHandler{}
	h.AudioStudio = &handler.AudioStudioHandler{}
	h.MediaTools = &handler.MediaToolsHandler{}
	h.VideoBreakdown = &handler.VideoBreakdownHandler{}
	h.Gallery = &handler.GalleryHandler{}
	h.Library = &handler.LibraryHandler{}
	h.TeamWorkspace = &handler.TeamWorkspaceHandler{}
	RegisterCLIRoutes(r, r.Group("/api/v1"), h, mcpRouteNext, nil, nil, nil, nil, cfg, nil)

	const cliPrefix = "/api/v1/cli/v1"
	registered := make(map[string]bool)
	for _, route := range r.Routes() {
		if !strings.HasPrefix(route.Path, cliPrefix) {
			continue
		}
		rel := strings.TrimPrefix(route.Path, cliPrefix)
		if rel == "" {
			rel = "/"
		}
		registered[route.Method+" "+normalizeGuardRoutePath(rel)] = true
	}
	require.True(t, registered["GET /video/models"], "expected GET /video/models to be registered in routes/cli.go")
	for _, route := range []string{"GET /media-tools/quota", "POST /media-tools/remove-bg", "POST /media-tools/inpaint", "POST /media-tools/face-restore", "POST /media-tools/transcribe"} {
		require.True(t, registered[route], "expected %s in routes/cli.go", route)
	}

	root := architectureGuardRepoRoot(t)
	cmdDir := filepath.Join(root, "cli", "internal", "commands")
	entries, err := os.ReadDir(cmdDir)
	require.NoError(t, err)

	fset := token.NewFileSet()
	files := make([]*ast.File, 0, len(entries))
	pkgConsts := make(map[string]string)

	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") || strings.HasSuffix(entry.Name(), "_test.go") {
			continue
		}
		fullPath := filepath.Join(cmdDir, entry.Name())
		f, parseErr := parser.ParseFile(fset, fullPath, nil, 0)
		require.NoError(t, parseErr)
		files = append(files, f)
		for _, decl := range f.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || gen.Tok != token.CONST {
				continue
			}
			for _, spec := range gen.Specs {
				vs, ok := spec.(*ast.ValueSpec)
				if !ok {
					continue
				}
				for i, name := range vs.Names {
					if i >= len(vs.Values) {
						continue
					}
					if lit, ok := vs.Values[i].(*ast.BasicLit); ok && lit.Kind == token.STRING {
						if v, err := strconv.Unquote(lit.Value); err == nil {
							pkgConsts[name.Name] = v
						}
					}
				}
			}
		}
	}

	type cliCall struct {
		method string
		path   string
		pos    string
	}
	var calls []cliCall
	addCall := func(method string, pathExpr ast.Expr, locals map[string][]string, pos token.Pos) {
		if method == "" || pathExpr == nil {
			return
		}
		raws, ok := resolveCLIStringExprs(pathExpr, pkgConsts, locals)
		if !ok {
			return
		}
		for _, raw := range raws {
			if !strings.HasPrefix(raw, "/") || raw == "/" {
				continue
			}
			// Skip public OAuth / download endpoints handled outside /api/v1/cli/v1.
			if strings.HasPrefix(raw, "/cli/") || strings.HasPrefix(raw, "/api/") {
				continue
			}
			calls = append(calls, cliCall{
				method: method,
				path:   normalizeGuardRoutePath(raw),
				pos:    fset.Position(pos).String(),
			})
		}
	}

	inspectScope := func(node ast.Node, locals map[string][]string) {
		ast.Inspect(node, func(n ast.Node) bool {
			switch cur := n.(type) {
			case *ast.CallExpr:
				sel, ok := cur.Fun.(*ast.SelectorExpr)
				if ok && sel.Sel.Name == "doJSONGet" && len(cur.Args) >= 2 {
					addCall(http.MethodGet, cur.Args[1], locals, cur.Pos())
				}
			case *ast.CompositeLit:
				sel, ok := cur.Type.(*ast.SelectorExpr)
				if ok && sel.Sel.Name == "RequestOptions" {
					var methodExpr, pathExpr ast.Expr
					for _, elt := range cur.Elts {
						kv, ok := elt.(*ast.KeyValueExpr)
						if !ok {
							continue
						}
						key, ok := kv.Key.(*ast.Ident)
						if !ok {
							continue
						}
						switch key.Name {
						case "Method":
							methodExpr = kv.Value
						case "Path":
							pathExpr = kv.Value
						}
					}
					addCall(resolveCLIHTTPMethod(methodExpr), pathExpr, locals, cur.Pos())
				}
			case *ast.KeyValueExpr:
				key, ok := cur.Key.(*ast.Ident)
				if ok && key.Name == "FetchPath" {
					addCall(http.MethodGet, cur.Value, locals, cur.Pos())
				}
			}
			return true
		})
	}

	for _, f := range files {
		for _, decl := range f.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Body != nil {
				locals := collectLocalPathVars(fn.Body, pkgConsts)
				inspectScope(fn.Body, locals)
			}
		}
	}

	require.GreaterOrEqual(t, len(calls), 45, "CLI route scanner found too few endpoints; check AST extraction logic")
	var missing []string
	for _, c := range calls {
		key := c.method + " " + c.path
		if !registered[key] {
			missing = append(missing, key+" ("+c.pos+")")
		}
	}
	require.Empty(t, missing, "CLI invokes unregistered /api/v1/cli/v1 routes:\n%s", strings.Join(missing, "\n"))

	// Negative self-check: prove an unregistered path would be caught immediately.
	require.False(t, registered["GET /video/unregistered-guard-probe"], "negative self-check route must not exist")
	t.Logf("verified %d CLI route call sites against %d registered /api/v1/cli/v1 routes", len(calls), len(registered))
}

func scanStaticShanghaiAllowlistFile(fset *token.FileSet, f *ast.File) []string {
	forbidden := map[string]bool{
		"allowedObjectSubprefixes": true,
		"allowedObjectMIME":        true,
		"allowedObjectContentType": true,
	}
	var hits []string
	ast.Inspect(f, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok && forbidden[id.Name] {
			hits = append(hits, id.Name+"@"+fset.Position(id.Pos()).String())
		}
		return true
	})
	return hits
}

func scanHardcodedProdStorageHostsFile(fset *token.FileSet, f *ast.File) []string {
	forbiddenSubstrings := []string{
		"image-1309919944",
		"img.totools.cn",
	}
	var hits []string
	ast.Inspect(f, func(n ast.Node) bool {
		lit, ok := n.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		val, err := strconv.Unquote(lit.Value)
		if err != nil {
			return true
		}
		lower := strings.ToLower(val)
		for _, bad := range forbiddenSubstrings {
			if strings.Contains(lower, bad) {
				hits = append(hits, bad+"@"+fset.Position(lit.Pos()).String())
			}
		}
		return true
	})
	return hits
}

// TestArchitectureGuardNoStaticShanghaiRelayAllowlist prevents reintroducing
// static subprefix or narrow MIME allowlists in backend/internal/pkg/shanghaidelivery.
func TestArchitectureGuardNoStaticShanghaiRelayAllowlist(t *testing.T) {
	root := architectureGuardRepoRoot(t)
	dir := filepath.Join(root, "backend", "internal", "pkg", "shanghaidelivery")
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)

	fset := token.NewFileSet()
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") || strings.HasSuffix(entry.Name(), "_test.go") {
			continue
		}
		f, parseErr := parser.ParseFile(fset, filepath.Join(dir, entry.Name()), nil, 0)
		require.NoError(t, parseErr)
		for _, hit := range scanStaticShanghaiAllowlistFile(fset, f) {
			t.Errorf("forbidden static Shanghai relay allowlist identifier found: %s", hit)
		}
	}
}

// TestArchitectureGuardNoHardcodedProdStorageHosts prevents H-04 regressions by
// forbidding production COS bucket/CDN hosts as string literals in non-test Go code.
func TestArchitectureGuardNoHardcodedProdStorageHosts(t *testing.T) {
	root := architectureGuardRepoRoot(t)
	backendDir := filepath.Join(root, "backend")

	fset := token.NewFileSet()
	err := filepath.WalkDir(backendDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			switch d.Name() {
			case "bin", "data", "vendor", ".git":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".go") || strings.HasSuffix(d.Name(), "_test.go") {
			return nil
		}
		f, parseErr := parser.ParseFile(fset, path, nil, 0)
		if parseErr != nil {
			return parseErr
		}
		for _, hit := range scanHardcodedProdStorageHostsFile(fset, f) {
			t.Errorf("hardcoded production storage host/bucket found (%s); derive from runtime config instead", hit)
		}
		return nil
	})
	require.NoError(t, err)
}

// TestArchitectureGuardNegativeSelfCheck proves the AST scanners catch real
// regressions rather than silently passing.
func TestArchitectureGuardNegativeSelfCheck(t *testing.T) {
	fset := token.NewFileSet()

	badRelaySrc := `package shanghaidelivery
var allowedObjectSubprefixes = []string{"batch-image/"}
`
	f1, err := parser.ParseFile(fset, "relay_bad.go", badRelaySrc, 0)
	require.NoError(t, err)
	require.NotEmpty(t, scanStaticShanghaiAllowlistFile(fset, f1), "scanner must catch allowedObjectSubprefixes")

	badHostSrc := `package service
const leakedHost = "https://image-1309919944.cos.ap-shanghai.myqcloud.com"
const leakedCDN = "https://img.totools.cn/a.png"
`
	f2, err := parser.ParseFile(fset, "host_bad.go", badHostSrc, 0)
	require.NoError(t, err)
	require.Len(t, scanHardcodedProdStorageHostsFile(fset, f2), 2, "scanner must catch hardcoded COS bucket and CDN host")
}

// TestArchitectureGuardSub2ExtBoundary guarantees services/sub2-ext never
// imports Core backend packages across the standalone microservice boundary.
func TestArchitectureGuardSub2ExtBoundary(t *testing.T) {
	root := architectureGuardRepoRoot(t)
	extDir := filepath.Join(root, "services", "sub2-ext")
	fset := token.NewFileSet()
	checked := 0
	err := filepath.WalkDir(extDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if d.Name() == ".git" || d.Name() == "vendor" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".go") {
			return nil
		}
		f, parseErr := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if parseErr != nil {
			return parseErr
		}
		checked++
		for _, imp := range f.Imports {
			p, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				continue
			}
			if strings.HasPrefix(p, "github.com/Wei-Shaw/sub2api/") {
				t.Errorf("sub2-ext must not import Core package %q at %s", p, fset.Position(imp.Pos()))
			}
		}
		return nil
	})
	require.NoError(t, err)
	require.Greater(t, checked, 0, "expected Go files under services/sub2-ext")
}

// TestArchitectureGuardCLIVersionTripleSync enforces 3-way version sync across
// cli/VERSION, cli/internal/commands/root.go, and backend/internal/handler/cli_release.go.
func TestArchitectureGuardCLIVersionTripleSync(t *testing.T) {
	root := architectureGuardRepoRoot(t)

	versionBytes, err := os.ReadFile(filepath.Join(root, "cli", "VERSION"))
	require.NoError(t, err)
	cliVersion := strings.TrimSpace(string(versionBytes))
	require.NotEmpty(t, cliVersion)

	rootGo, err := os.ReadFile(filepath.Join(root, "cli", "internal", "commands", "root.go"))
	require.NoError(t, err)
	rootMatch := regexp.MustCompile(`(?m)^\s*var\s+Version\s*=\s*"([^"]+)"`).FindSubmatch(rootGo)
	require.Len(t, rootMatch, 2, "failed to parse cli/internal/commands/root.go Version")
	require.Equal(t, cliVersion, string(rootMatch[1]), "cli/VERSION and cli/internal/commands/root.go Version diverged")

	releaseGo, err := os.ReadFile(filepath.Join(root, "backend", "internal", "handler", "cli_release.go"))
	require.NoError(t, err)
	releaseMatch := regexp.MustCompile(`(?m)^\s*CLILatestVersionFallback\s*=\s*"([^"]+)"`).FindSubmatch(releaseGo)
	require.Len(t, releaseMatch, 2, "failed to parse backend/internal/handler/cli_release.go CLILatestVersionFallback")
	require.Equal(t, cliVersion, string(releaseMatch[1]), "cli/VERSION and backend/internal/handler/cli_release.go CLILatestVersionFallback diverged")
}

// TestArchitectureGuardDeployMountContractAndWorkerBoundary ensures H-02/H-03
// deployment contracts stay wired across blue-green, runtime-guard, installer, and worker.
func TestArchitectureGuardDeployMountContractAndWorkerBoundary(t *testing.T) {
	root := architectureGuardRepoRoot(t)
	read := func(rel string) string {
		b, err := os.ReadFile(filepath.Join(root, rel))
		require.NoError(t, err, "missing %s", rel)
		return string(b)
	}

	contract := read("deploy/sub2api-runtime-mount-contract.sh")
	require.Contains(t, contract, "runtime_mounts_match")

	blueGreen := read("deploy/sub2api-blue-green-release.sh")
	require.Contains(t, blueGreen, "sub2api-runtime-mount-contract.sh")
	require.Contains(t, blueGreen, "SUB2API_RELEASE_PASSTHROUGH_ENV_KEYS")
	require.Contains(t, blueGreen, "DIGITAL_HUMAN_*")

	guard := read("deploy/sub2api-runtime-guard.sh")
	require.Contains(t, guard, "sub2api-runtime-mount-contract.sh")

	installer := read("deploy/install-autodeploy.sh")
	require.Contains(t, installer, "sub2api-runtime-mount-contract.sh")

	worker := read("deploy/sub2api-worker-release.sh")
	require.Contains(t, worker, "*_VAULT_*|*_AGENT_SOCKET")
}

// TestArchitectureGuardCriticalAgentsDocsExist keeps root, master ledger, and
// scoped high-risk AGENTS.md guardrails intact.
func TestArchitectureGuardCriticalAgentsDocsExist(t *testing.T) {
	root := architectureGuardRepoRoot(t)
	required := []string{
		"AGENTS.md",
		"docs/operations/PROJECT_FEATURE_TREE_AND_GUARDRAILS.md",
		"docs/operations/PROJECT_ARCHITECTURE_AND_BRANCHES.md",
		"backend/internal/pkg/shanghaidelivery/AGENTS.md",
		"backend/internal/handler/AGENTS.md",
		"deploy/AGENTS.md",
		"services/sub2-ext/AGENTS.md",
		"cli/AGENTS.md",
	}
	for _, rel := range required {
		info, err := os.Stat(filepath.Join(root, rel))
		require.NoError(t, err, "required architecture guardrail doc missing: %s", rel)
		require.Greater(t, info.Size(), int64(100), "guardrail doc appears empty: %s", rel)
	}
}
