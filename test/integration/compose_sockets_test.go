package integration_test

// ADR-0235: on one host, the internal services of the Compose deployment listen on Unix sockets.
// Each has its directory of the volume "sockets"; the kernel lets a container reach only the
// services whose directory it mounts. This test holds those mounts to callers.go, both ways: a
// caller without its mount cannot work, a mount without a rule opens what the rules refuse. It needs
// no Docker: it reads the file.

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/openbastion/openbastion/pkg/mtls"
)

var (
	socketMount   = regexp.MustCompile(`^- \{type: volume, source: sockets, target: (\S+?)(, read_only: true)?, volume: \{subpath: (\S+?)\}\}$`)
	socketAddress = regexp.MustCompile(`unix://(/[^\s"]*)`)
	portSetting   = regexp.MustCompile(`^(PORT|GRPC_PORT|INTERNAL_LISTEN|GRPC_LISTEN|INTERNAL_SOCKET_DIR|RDP_VNC_PROXY_PUBLIC_ENDPOINT|DATABASE_PROXY_PUBLIC_ENDPOINT|KUBERNETES_PROXY_PUBLIC_ENDPOINT):`)
	hostAndPort   = regexp.MustCompile(`(?:tcp|https?)://([a-z0-9-]+):\d+`)
)

// callersOf reads a callers.go: every identity a rule admits, mtls.Any aside (it admits a probe, or
// whatever reads the metrics, not a dependency).
func callersOf(t *testing.T, path string, identities map[string]string) []string {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var callers []string
	ast.Inspect(file, func(n ast.Node) bool {
		field, ok := n.(*ast.KeyValueExpr)
		if !ok {
			return true
		}
		if key, ok := field.Key.(*ast.Ident); !ok || key.Name != "Callers" {
			return true
		}
		list, ok := field.Value.(*ast.CompositeLit)
		if !ok {
			t.Fatalf("%s: Callers is not a literal list: this test can no longer read it", path)
		}
		for _, item := range list.Elts {
			sel, ok := item.(*ast.SelectorExpr)
			if !ok {
				t.Fatalf("%s: a caller is not a constant of pkg/mtls: this test can no longer read it", path)
			}
			name, known := identities[sel.Sel.Name]
			switch {
			case !known:
				t.Fatalf("%s: mtls.%s is no identity", path, sel.Sel.Name)
			case name != mtls.Any && !slices.Contains(callers, name):
				callers = append(callers, name)
			}
		}
		return false
	})
	return callers
}

// mtlsConstants returns the string constants of pkg/mtls, by name.
func mtlsConstants(t *testing.T, root string) map[string]string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(root, "pkg/mtls/*.go"))
	if err != nil {
		t.Fatal(err)
	}
	constants := map[string]string{}
	for _, path := range files {
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range file.Decls {
			group, ok := decl.(*ast.GenDecl)
			if !ok || group.Tok != token.CONST {
				continue
			}
			for _, spec := range group.Specs {
				value := spec.(*ast.ValueSpec)
				for i, name := range value.Names {
					if i < len(value.Values) {
						if lit, ok := value.Values[i].(*ast.BasicLit); ok && lit.Kind == token.STRING {
							constants[name.Name], _ = strconv.Unquote(lit.Value)
						}
					}
				}
			}
		}
	}
	return constants
}

func TestCompose_AServiceReachesOnlyTheSocketsOfThoseThatAdmitIt(t *testing.T) {
	root := repoRoot(t)
	services := composeServiceLines(t, filepath.Join(root, "deploy/docker-compose/docker-compose.yml"))
	// Agent Control and the way to it are in a file of their own (ADR-0250): read as Compose merges them.
	for service, lines := range composeServiceLines(t, filepath.Join(root, "deploy/docker-compose/docker-compose.remote-sites.yml")) {
		services[service] = append(services[service], lines...)
	}
	services[mtls.AdminCLI] = services["cli"] // its name in the Compose file
	delete(services, "cli")

	files, err := filepath.Glob(filepath.Join(root, "services/*/*/internal/interfaces/callers.go"))
	if err != nil {
		t.Fatal(err)
	}
	identities := mtlsConstants(t, root)
	mounts := map[string]map[string]bool{} // caller → service it must reach
	internal := map[string]bool{}
	for _, path := range files {
		service := filepath.Base(filepath.Dir(filepath.Dir(filepath.Dir(path))))
		if service == notYetInstalled {
			if services[service] != nil {
				t.Errorf("the Compose file knows %s: compare it as the others", service)
			}
			continue
		}
		if services[service] == nil {
			t.Errorf("%s has callers and is not in the Compose file", service)
		}
		internal[service] = true
		for _, caller := range callersOf(t, path, identities) {
			if mounts[caller] == nil {
				mounts[caller] = map[string]bool{}
			}
			mounts[caller][service] = true
		}
	}
	if len(internal) != 13 || len(mounts) < 10 {
		t.Fatalf("%d internal services and %d callers read: a callers.go was lost, or one is new", len(internal), len(mounts))
	}

	for service, lines := range services {
		mounted := map[string]bool{} // directory → read-only
		for _, line := range lines {
			if !strings.Contains(line, "sockets") || strings.HasPrefix(line, "#") || service == "pki" {
				continue
			}
			m := socketMount.FindStringSubmatch(line)
			if m == nil {
				t.Errorf("%s: %q mounts the sockets otherwise than one service's directory", service, line)
				continue
			}
			if m[1] != "/run/openbastion/"+m[3] {
				t.Errorf("%s: the sockets of %s are mounted on %s", service, m[3], m[1])
			}
			readOnly := m[2] != ""
			if own := m[3] == service; own == readOnly {
				t.Errorf("%s mounts the sockets of %s with read_only=%v: a service writes in its own directory, and in no other", service, m[3], readOnly)
			}
			if m[3] != service && !mounts[service][m[3]] {
				t.Errorf("%s mounts the sockets of %s, which admits it on no route", service, m[3])
			}
			mounted[m[3]] = true
		}
		if internal[service] && !mounted[service] {
			t.Errorf("%s has no directory for its own socket", service)
		}
		for callee := range mounts[service] {
			if !mounted[callee] {
				t.Errorf("%s is a caller of %s and does not mount its sockets", service, callee)
			}
		}
		for _, line := range lines {
			line = strings.TrimSpace(strings.SplitN(line, " #", 2)[0])
			if internal[service] && portSetting.MatchString(line) {
				t.Errorf("%s: %q: an internal service listens on its sockets, by default", service, line)
			}
			for _, m := range hostAndPort.FindAllStringSubmatch(line, -1) {
				if internal[m[1]] {
					t.Errorf("%s: %q reaches %s by a port", service, line, m[1])
				}
			}
			for _, m := range socketAddress.FindAllStringSubmatch(line, -1) {
				if dir := filepath.Dir(m[1]); !mounted[filepath.Base(dir)] || filepath.Dir(dir) != "/run/openbastion" {
					t.Errorf("%s: %q is in no directory it mounts", service, line)
				}
			}
		}
	}

	// Nothing but the public API, SSH and the port of the agents is published, each from the one that serves it.
	for service, lines := range services {
		published := slices.Contains(lines, "ports:")
		if want := service == mtls.APIGateway || service == mtls.SSHProxy || service == mtls.AgentControl; published != want {
			t.Errorf("%s publishes a port: %v, want %v", service, published, want)
		}
	}

	// The directories exist before anyone starts: the pki job makes them.
	job, err := os.ReadFile(filepath.Join(root, "deploy/docker-compose/pki.sh"))
	if err != nil {
		t.Fatal(err)
	}
	_, made, found := strings.Cut(string(job), "if [ -d /sockets ]; then\n  for svc in ")
	made, _, _ = strings.Cut(made, "; do")
	if !found || !slices.Contains(services["pki"], "- sockets:/sockets") {
		t.Fatal("the pki job does not make the directories of the sockets")
	}
	directories := strings.Fields(made)
	for service := range internal {
		if !slices.Contains(directories, service) {
			t.Errorf("pki.sh makes no directory for the sockets of %s", service)
		}
	}
	if len(directories) != len(internal) {
		t.Errorf("pki.sh makes %d directories for %d services", len(directories), len(internal))
	}
}
