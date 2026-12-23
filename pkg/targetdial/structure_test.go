package targetdial

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// guarded are the trees that connect to targets (ADR-0222 §12).
var guarded = []string{"services/proxy", "services/vault/password-vault", "pkg/rdp", "pkg/vnc", "pkg/proxycore"}

// ownDial are the ways to connect that ignore the policy.
var ownDial = map[string]map[string]bool{
	"net":                     {"Dial": true, "DialTimeout": true, "DialTCP": true, "DialUDP": true, "DialIP": true, "DialUnix": true, "Dialer": true},
	"crypto/tls":              {"Dial": true, "DialWithDialer": true, "Dialer": true},
	"golang.org/x/crypto/ssh": {"Dial": true},
}

func unguardedDials(file *ast.File) (found []string) {
	names := map[string]string{} // local name -> import path
	for _, spec := range file.Imports {
		path, _ := strconv.Unquote(spec.Path.Value)
		if ownDial[path] == nil {
			continue
		}
		name := path[strings.LastIndex(path, "/")+1:]
		if spec.Name != nil {
			name = spec.Name.Name
		}
		if name == "." {
			found = append(found, "dot import of "+path)
		}
		names[name] = path
	}
	ast.Inspect(file, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok {
			if pkg, ok := sel.X.(*ast.Ident); ok && ownDial[names[pkg.Name]][sel.Sel.Name] {
				found = append(found, names[pkg.Name]+"."+sel.Sel.Name)
			}
		}
		return true
	})
	return found
}

func TestNothingThatReachesTargetsDialsByItself(t *testing.T) {
	files := 0
	for _, tree := range guarded {
		err := filepath.WalkDir(filepath.Join("..", "..", filepath.FromSlash(tree)), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			set := token.NewFileSet()
			file, err := parser.ParseFile(set, path, nil, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			files++
			for _, use := range unguardedDials(file) {
				t.Errorf("%s uses %s: a target is connected to through pkg/targetdial only (ADR-0222)", path, use)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if files < 50 {
		t.Fatalf("only %d files read: the trees have moved", files)
	}
}

func TestUnguardedDialsAreSeen(t *testing.T) {
	for src, want := range map[string]int{
		`import "net"; var _, _ = net.Dial("tcp", "x")`:                                           1,
		`import n "net"; var _ = n.Dialer{}`:                                                      1,
		`import . "net"`:                                                                          1,
		`import "crypto/tls"; var _ = tls.DialWithDialer`:                                         1,
		`import "golang.org/x/crypto/ssh"; var _ = ssh.Dial`:                                      1,
		`import "net"; var _ = net.Listen`:                                                        0,
		`import "github.com/coder/websocket"; var _ = websocket.Dial`:                             0,
		`import "github.com/openbastion/openbastion/pkg/targetdial"; var _ = targetdial.Dialer{}`: 0,
	} {
		file, err := parser.ParseFile(token.NewFileSet(), "x.go", "package x\n"+src, 0)
		if err != nil {
			t.Fatal(err)
		}
		if got := len(unguardedDials(file)); got != want {
			t.Errorf("%s: %d found, want %d", src, got, want)
		}
	}
}
