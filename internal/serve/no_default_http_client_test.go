package serve_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// sharedHTTPClientUses are the net/http package-level names that send a
// request through the process-wide default Transport: the default client
// and transport themselves, and the convenience functions built on them.
var sharedHTTPClientUses = map[string]bool{
	"DefaultClient":    true,
	"DefaultTransport": true,
	"Get":              true,
	"Head":             true,
	"Post":             true,
	"PostForm":         true,
}

// TestServeTestsUseAPrivateHTTPClient is the #681 ratchet. Nothing in
// internal/serve, tests included, may talk to a server through net/http's
// shared default Transport. That Transport outlives every test, and a test
// cannot close its idle connections without disturbing every other test's.
// That matters because of how a graceful Shutdown treats a connection that
// never carried a request.
//
// When a request asks for a connection while the previous response's
// connection is still on its way back to the idle pool, the Transport dials
// a second one. The pooled connection usually wins, and the freshly dialed
// one is parked in the pool without ever sending a request. On the server
// that connection is StateNew, and http.Server.Shutdown does not treat a
// StateNew connection as idle until it is five seconds old (go issue
// 22682). The E2E fixtures' ShutdownGrace is five seconds, so Shutdown ran
// out its whole grace and Serve returned "shutting down: context deadline
// exceeded". TestAPIHealth_RefreshAsksEveryModsSourceAgain failed that way
// about 1 run in 25 under -race, from a goroutine dump that showed nothing
// of lmm's still running: one pooled client connection and one server
// connection waiting for its first request.
//
// A test sends through e2eClient (or e2eTransport) instead, and in package
// serve through privateHTTPClient. Each closes its own idle connections at
// cleanup, before the server is shut down.
func TestServeTestsUseAPrivateHTTPClient(t *testing.T) {
	var offenders []string
	err := filepath.WalkDir(".", func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != "." {
				return filepath.SkipDir // spa/, vendor/, testdata/: no Go
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		httpName := ""
		for _, imp := range file.Imports {
			if p, _ := strconv.Unquote(imp.Path.Value); p == "net/http" {
				httpName = "http"
				if imp.Name != nil {
					httpName = imp.Name.Name
				}
			}
		}
		if httpName == "" {
			return nil
		}
		ast.Inspect(file, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == httpName && sharedHTTPClientUses[sel.Sel.Name] {
				offenders = append(offenders, fset.Position(sel.Pos()).String()+": http."+sel.Sel.Name)
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatalf("walking internal/serve: %v", err)
	}
	if len(offenders) > 0 {
		t.Fatalf("internal/serve must not send requests through net/http's shared default Transport; use e2eClient/e2eTransport (package serve_test) or privateHTTPClient (package serve):\n%s", strings.Join(offenders, "\n"))
	}
}
