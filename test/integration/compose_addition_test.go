package integration_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// composeStack is an installation from before a file that the README adds to it.
type composeStack struct {
	t                                    *testing.T
	deploy, project, envFile, file, name string
	added                                bool
}

// newComposeStack draws the secrets of an installation, without password: the one that init-<addition>.sh adds.
func newComposeStack(t *testing.T, project string, gatewayPort, sshPort int, addition, password string) *composeStack {
	t.Helper()
	s := &composeStack{t: t, project: project, deploy: filepath.Join(repoRoot(t), "deploy/docker-compose"), envFile: filepath.Join(t.TempDir(), ".env"), name: addition}
	s.file = filepath.Join(s.deploy, "docker-compose."+addition+".yml")
	s.script("init.sh", "--name", strings.TrimPrefix(project, "ob"), "--gateway-port", fmt.Sprint(gatewayPort), "--ssh-port", fmt.Sprint(sshPort), s.envFile)
	raw, err := os.ReadFile(s.envFile)
	if err != nil {
		t.Fatal(err)
	}
	var old []string
	for _, line := range strings.Split(string(raw), "\n") {
		if !strings.HasPrefix(line, password+"=") {
			old = append(old, line)
		}
	}
	if err := os.WriteFile(s.envFile, []byte(strings.Join(old, "\n")), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if t.Failed() {
			out, _ := s.compose("logs", "--no-color", "--tail", "30").CombinedOutput()
			t.Logf("stack logs:\n%s", out)
		}
		_, _ = s.compose("--profile", "cli", "down", "-v", "--remove-orphans").CombinedOutput()
	})
	return s
}

func (s *composeStack) script(name string, args ...string) {
	s.t.Helper()
	if out, err := exec.Command("sh", append([]string{filepath.Join(s.deploy, name)}, args...)...).CombinedOutput(); err != nil {
		s.t.Fatalf("%s: %v\n%s", name, err, out)
	}
}

func (s *composeStack) compose(args ...string) *exec.Cmd {
	files := []string{"compose", "--env-file", s.envFile, "-p", s.project, "-f", filepath.Join(s.deploy, "docker-compose.yml")}
	if s.added {
		files = append(files, "-f", s.file)
	}
	return exec.Command("docker", append(files, args...)...)
}

func (s *composeStack) run(stdin string, args ...string) string {
	s.t.Helper()
	cmd := s.compose(args...)
	cmd.Stdin = strings.NewReader(stdin)
	out, err := cmd.CombinedOutput()
	if err != nil {
		s.t.Fatalf("docker compose %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return string(out)
}

func (s *composeStack) up() {
	s.t.Helper()
	args := []string{"up", "-d", "--wait", "--wait-timeout", "180"}
	if os.Getenv("COMPOSE_NO_BUILD") == "" {
		args = append(args, "--build")
	}
	s.run("", args...)
}

// add does what the README says: the script, its settings in .env, the second file.
func (s *composeStack) add(settings string) {
	s.t.Helper()
	s.script("init-"+s.name+".sh", s.envFile)
	before, err := os.ReadFile(s.envFile)
	if err != nil {
		s.t.Fatal(err)
	}
	s.script("init-"+s.name+".sh", s.envFile)
	if after, _ := os.ReadFile(s.envFile); string(after) != string(before) {
		s.t.Errorf("init-%s.sh, run twice, changes the file twice", s.name)
	}
	s.addFile(settings)
}

// addFile is add, for a file that needs no script.
func (s *composeStack) addFile(settings string) {
	s.t.Helper()
	before, err := os.ReadFile(s.envFile)
	if err != nil {
		s.t.Fatal(err)
	}
	if err := os.WriteFile(s.envFile, append(before, "\n"+settings...), 0o600); err != nil {
		s.t.Fatal(err)
	}
	s.added = true
	s.up()
}
