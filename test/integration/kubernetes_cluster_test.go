package integration_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Images scripts/ci/fetch-kubernetes-test-images.sh fetches.
const (
	k3sImage   = "rancher/k3s:v1.34.13-k3s1"
	pauseImage = "rancher/mirrored-pause:3.6"
	podImage   = "busybox:1.36"
)

// kubernetesCluster is a real cluster of one node, in a container of its own.
type kubernetesCluster struct {
	container string
	addr      string // of its API
	authority string // of its API's certificate, in PEM; the certificate names it "kubernetes"
}

func dockerRun(args ...string) (string, error) {
	out, err := exec.Command("docker", args...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// startKubernetes starts the cluster with the pods of testdata/kubernetes/shop.yaml. Without its images the
// test is skipped, unless OPENBASTION_KUBERNETES_REQUIRED is set: the CI job that owns these tests sets it.
func startKubernetes(t *testing.T) *kubernetesCluster {
	t.Helper()
	if out, err := dockerRun("image", "inspect", "-f", "{{.Id}}", k3sImage, pauseImage, podImage); err != nil {
		if os.Getenv("OPENBASTION_KUBERNETES_REQUIRED") != "" {
			t.Fatalf("no Kubernetes to test against: %s", out)
		}
		t.Skip("the images of scripts/ci/fetch-kubernetes-test-images.sh are missing: ", out)
	}
	must := func(args ...string) string {
		t.Helper()
		out, err := dockerRun(args...)
		if err != nil {
			t.Fatalf("docker %s: %v\n%s", args[0], err, out)
		}
		return out
	}
	lab := t.TempDir()
	must("save", "-o", filepath.Join(lab, "images.tar"), podImage, pauseImage)
	k := &kubernetesCluster{container: must("create", "--privileged", "--tmpfs", "/run", "--tmpfs", "/var/run", "-p", "127.0.0.1:0:6443",
		"--entrypoint", "sh", k3sImage, "/lab/start.sh")}
	t.Cleanup(func() { _, _ = dockerRun("rm", "-f", "-v", k.container) })
	// Copied, not mounted: the engine may run elsewhere than the test's directory.
	source := filepath.Join(repoRoot(t), "test", "integration", "testdata", "kubernetes")
	must("cp", source, k.container+":/lab")
	must("cp", filepath.Join(lab, "images.tar"), k.container+":/lab/images.tar")
	must("start", k.container)
	ready := func() bool {
		// Nothing is run in the container before its API server: k3s first empties its own cgroup to give its
		// pods theirs, and a command that joins it then leaves the kubelet without the controllers it needs.
		if log, _ := dockerRun("logs", k.container); !strings.Contains(log, "Running kube-apiserver") {
			return false
		}
		if _, err := dockerRun("exec", k.container, "kubectl", "apply", "-f", "/lab/shop.yaml"); err != nil {
			return false
		}
		_, err := dockerRun("exec", k.container, "kubectl", "-n", "shop", "wait", "--for=condition=Ready", "pod/web-0", "pod/node-0", "pod/web-1", "pod/db-0", "--timeout=1s")
		return err == nil
	}
	for deadline := time.Now().Add(3 * time.Minute); !ready(); time.Sleep(500 * time.Millisecond) {
		if running, _ := dockerRun("inspect", "-f", "{{.State.Running}}", k.container); running != "true" || time.Now().After(deadline) {
			pods, _ := dockerRun("exec", k.container, "kubectl", "-n", "shop", "describe", "pods")
			log, _ := dockerRun("logs", "--tail", "40", k.container)
			t.Fatalf("the cluster did not start:\n%s\n%s", pods, log)
		}
	}
	k.addr = strings.SplitN(must("port", k.container, "6443/tcp"), "\n", 2)[0]
	k.authority = k.run(t, "cat", "/var/lib/rancher/k3s/server/tls/server-ca.crt") + "\n"
	return k
}

func (k *kubernetesCluster) run(t *testing.T, command ...string) string {
	t.Helper()
	out, err := exec.Command("docker", append([]string{"exec", k.container}, command...)...).Output()
	if err != nil {
		t.Fatalf("%v in the cluster: %v", command, err)
	}
	return strings.TrimSpace(string(out))
}

// token is one of a service account of the namespace.
func (k *kubernetesCluster) token(t *testing.T, account string) string {
	return k.run(t, "kubectl", "-n", "shop", "create", "token", account)
}

// inPod runs a command in a pod, beside OpenBastion: what a test says of the pod is read there.
func (k *kubernetesCluster) inPod(t *testing.T, pod, command string) string {
	t.Helper()
	return k.run(t, "kubectl", "-n", "shop", "exec", pod, "--", "sh", "-c", command)
}

// programs counts the processes of web-0 whose command line holds text.
func (k *kubernetesCluster) programs(t *testing.T, text string) string {
	// The bracket keeps grep, and the shell that runs it, from counting themselves.
	return k.inPod(t, "web-0", "ps -o args | grep -c '["+text[:1]+"]"+text[1:]+"' || true")
}
