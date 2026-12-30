package integration_test

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// With -volume.max=0, SeaweedFS counts its volumes by 30 GB of free space. Under some 90 GB its own
// journal takes them all about a minute after the start, then no recording can be written, and no screen
// session opens. The object store of both Compose files is therefore started on 5 GB, with the settings
// they give it, and written to once that journal has its volumes.
func TestCompose_RecordingsAreStoredOnASmallDisk(t *testing.T) {
	if os.Getenv("COMPOSE_TEST") == "" {
		t.Skip("COMPOSE_TEST not set — this test starts SeaweedFS in Docker")
	}
	root := repoRoot(t)
	for _, stack := range []string{"docker-compose", "base44"} {
		t.Run(stack, func(t *testing.T) {
			t.Parallel()
			image, command := "", []string{}
			inCommand := false
			for _, line := range composeServiceLines(t, filepath.Join(root, "deploy", stack, "docker-compose.yml"))["seaweedfs"] {
				if v, ok := strings.CutPrefix(line, "image: "); ok {
					image = v
				}
				if v, ok := strings.CutPrefix(line, "- "); ok && inCommand {
					// The settings of the S3 listener want the internal authority, and change nothing to the volumes.
					if !strings.HasPrefix(v, "-s3.") {
						command = append(command, v)
					}
					continue
				}
				if !strings.HasPrefix(line, "#") {
					inCommand = line == "command:"
				}
			}
			if image == "" || len(command) == 0 || command[0] != "server" || !strings.Contains(strings.Join(command, " "), " -volume.max=") {
				t.Fatalf("no SeaweedFS server read from the Compose file: image %q, command %q", image, command)
			}

			segment := make([]byte, 100_000)
			if _, err := rand.Read(segment); err != nil {
				t.Fatal(err)
			}
			name := "obcompose-small-disk-" + stack + "-" + hex.EncodeToString(segment[:4])
			t.Cleanup(func() { _, _ = dockerRun("rm", "-f", "-v", name) })
			args := append([]string{"run", "-d", "--name", name, "--network", "none", "--user", "1000:1000",
				"--tmpfs", "/data:size=5g,uid=1000,gid=1000", "-e", "SEAWEEDFS_BUCKET=openbastion-recordings",
				"-v", filepath.Join(root, "deploy/docker-compose/seaweedfs-start.sh") + ":/deploy/seaweedfs-start.sh:ro",
				"--entrypoint", "/bin/sh", image, "/deploy/seaweedfs-start.sh"}, command...)
			if out, err := dockerRun(args...); err != nil {
				t.Fatalf("starting SeaweedFS: %v\n%s", err, out)
			}
			waitUntil(t, 2*time.Minute, "the recordings bucket", func() bool {
				out, _ := dockerRun("logs", name)
				return strings.Contains(out, "bucket openbastion-recordings ready")
			})
			waitUntil(t, 3*time.Minute, "the volumes of SeaweedFS's own journal", func() bool {
				_, err := dockerRun("exec", name, "sh", "-c", "ls /data/_meta_*.dat")
				return err == nil
			})

			const url = "http://127.0.0.1:8888/buckets/openbastion-recordings/segment"
			write := exec.Command("docker", "exec", "-i", name, "curl", "-sS", "--max-time", "30", "-w", "\n%{http_code}", "-F", "file=@-", url)
			write.Stdin = bytes.NewReader(segment)
			if out, err := write.CombinedOutput(); err != nil || !strings.HasSuffix(string(out), "\n201") {
				t.Fatalf("a recording is refused on 5 GB: %v\n%s", err, out)
			}
			read, err := exec.Command("docker", "exec", name, "curl", "-sS", "--fail", "--max-time", "30", url).Output()
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(read, segment) {
				t.Fatalf("%d bytes read back are not the %d written", len(read), len(segment))
			}
		})
	}
}
