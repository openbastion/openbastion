package sshcodec

// SFTP and SCP through the proxy (ADR-0038): every transfer recorded before it is relayed.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"
)

// journal is both sides of the relay: what was recorded and what was relayed, in order.
type journal struct {
	mu      sync.Mutex
	log     []string
	refuse  string // an event containing this is refused
	relayed bytes.Buffer
}

func (j *journal) RecordEvent(_ context.Context, e string) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.refuse != "" && strings.Contains(e, j.refuse) {
		return errors.New("recorder down")
	}
	j.log = append(j.log, "event: "+e)
	return nil
}

func (j *journal) Write(p []byte) (int, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.relayed.Write(p)
	if len(p) > 4 {
		j.log = append(j.log, "relay: type "+itoa(int(p[4])))
	}
	return len(p), nil
}

func itoa(n int) string {
	return strings.TrimSpace(strings.Repeat(" ", 0) + string(rune('0'+n/100)) + string(rune('0'+n/10%10)) + string(rune('0'+n%10)))
}

// pkt builds an SFTP packet: type, id (unless 0 for INIT/VERSION), then fields.
func pkt(typ byte, id uint32, fields ...any) []byte {
	var body bytes.Buffer
	body.WriteByte(typ)
	if typ != fxpInit && typ != fxpVersion {
		_ = binary.Write(&body, binary.BigEndian, id)
	}
	for _, f := range fields {
		switch v := f.(type) {
		case string:
			_ = binary.Write(&body, binary.BigEndian, uint32(len(v)))
			body.WriteString(v)
		case []byte:
			_ = binary.Write(&body, binary.BigEndian, uint32(len(v)))
			body.Write(v)
		case uint32:
			_ = binary.Write(&body, binary.BigEndian, v)
		case uint64:
			_ = binary.Write(&body, binary.BigEndian, v)
		}
	}
	out := binary.BigEndian.AppendUint32(nil, uint32(body.Len()))
	return append(out, body.Bytes()...)
}

func run(t *testing.T, w *sftpWatch, j *journal, toTarget [][]byte, toClient [][]byte) error {
	t.Helper()
	// The two directions interleave as on the wire: each answer after its request.
	var err error
	for i, p := range toTarget {
		if err = w.clientToTarget(context.Background(), bytes.NewReader(p), j); err != nil {
			return err
		}
		if i < len(toClient) && toClient[i] != nil {
			if err := w.targetToClient(context.Background(), bytes.NewReader(toClient[i]), &bytes.Buffer{}); err != nil {
				return err
			}
		}
	}
	return nil
}

func sha(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

func TestSFTP_AnUploadIsRecordedBeforeItsOpenAndItsCloseAreRelayed(t *testing.T) {
	j := &journal{}
	w := newSFTPWatch(j)
	err := run(t, w, j,
		[][]byte{pkt(fxpInit, 0, uint32(3)), pkt(fxpOpen, 1, "/srv/a.txt", uint32(fxfWrite|0x08), uint32(0)),
			pkt(fxpWrite, 2, "h1", uint64(0), []byte("hello ")), pkt(fxpWrite, 3, "h1", uint64(6), []byte("world")),
			pkt(fxpClose, 4, "h1")},
		[][]byte{nil, pkt(fxpHandle, 1, "h1"), nil, nil, nil})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"relay: type 001",
		`event: sftp open "/srv/a.txt" for writing`, "relay: type 003",
		"relay: type 006", "relay: type 006",
		`event: sftp upload "/srv/a.txt" (11 bytes, sha256 ` + sha([]byte("hello world")) + ")", "relay: type 004",
	}
	if strings.Join(j.log, "\n") != strings.Join(want, "\n") {
		t.Fatalf("journal:\n%s\nwant:\n%s", strings.Join(j.log, "\n"), strings.Join(want, "\n"))
	}
}

func TestSFTP_ADownloadHashesWhatTheTargetSent(t *testing.T) {
	j := &journal{}
	w := newSFTPWatch(j)
	err := run(t, w, j,
		[][]byte{pkt(fxpOpen, 1, "/etc/shadow", uint32(fxfRead), uint32(0)), pkt(fxpRead, 2, "h9", uint64(0), uint32(4)),
			pkt(fxpRead, 3, "h9", uint64(4), uint32(4)), pkt(fxpRead, 4, "h9", uint64(8), uint32(4)), pkt(fxpClose, 5, "h9")},
		[][]byte{pkt(fxpHandle, 1, "h9"), pkt(fxpData, 2, []byte("root")), pkt(fxpData, 3, []byte(":x:0")), pkt(fxpStatus, 4, uint32(1)), nil})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(j.log, "\n"), `event: sftp download "/etc/shadow" (8 bytes, sha256 `+sha([]byte("root:x:0"))+")") {
		t.Fatalf("journal %v", j.log)
	}
}

func TestSFTP_NonSequentialWritesHaveASizeButNoHash(t *testing.T) {
	j := &journal{}
	w := newSFTPWatch(j)
	_ = run(t, w, j, [][]byte{pkt(fxpOpen, 1, "/x", uint32(fxfWrite), uint32(0)), pkt(fxpWrite, 2, "h", uint64(4), []byte("bbbb")),
		pkt(fxpWrite, 3, "h", uint64(0), []byte("aaaa")), pkt(fxpClose, 4, "h")}, [][]byte{pkt(fxpHandle, 1, "h")})
	if !strings.Contains(strings.Join(j.log, "\n"), `sftp upload "/x" (8 bytes, sha256 not computed: non-sequential)`) {
		t.Fatalf("journal %v", j.log)
	}
}

func TestSFTP_ChangesAreRecorded_MetadataReadsAreNot(t *testing.T) {
	j := &journal{}
	w := newSFTPWatch(j)
	_ = run(t, w, j, [][]byte{
		pkt(fxpRemove, 1, "/a"), pkt(fxpMkdir, 2, "/d", uint32(0)), pkt(fxpRmdir, 3, "/d"), pkt(fxpRename, 4, "/a", "/b"),
		pkt(fxpSetstat, 5, "/b", uint32(0)), pkt(fxpSymlink, 6, "/l", "/b"), pkt(fxpExtended, 7, "posix-rename@openssh.com", "/b", "/c"),
		pkt(fxpExtended, 8, "hardlink@openssh.com", "/c", "/h"), pkt(fxpExtended, 9, "copy-data", "x"),
		pkt(17, 10, "/c"), pkt(16, 11, "."), pkt(11, 12, "/"), pkt(fxpExtended, 13, "statvfs@openssh.com", "/"),
	}, nil)
	var events []string
	for _, l := range j.log {
		if strings.HasPrefix(l, "event: ") {
			events = append(events, strings.TrimPrefix(l, "event: "))
		}
	}
	want := []string{`sftp remove "/a"`, `sftp mkdir "/d"`, `sftp rmdir "/d"`, `sftp rename "/a" -> "/b"`, `sftp setstat "/b"`,
		`sftp symlink "/l" "/b"`, `sftp rename "/b" -> "/c"`, `sftp hardlink "/c" -> "/h"`, `sftp extended "copy-data"`}
	if strings.Join(events, "|") != strings.Join(want, "|") {
		t.Fatalf("events %q\nwant %q", events, want)
	}
}

func TestSFTP_ARefusedRecordStopsThePacket_AndTheSession(t *testing.T) {
	for _, refuse := range []string{"open", "upload", "remove"} {
		j := &journal{refuse: refuse}
		w := newSFTPWatch(j)
		packets := [][]byte{pkt(fxpOpen, 1, "/f", uint32(fxfWrite), uint32(0)), pkt(fxpClose, 2, "h")}
		answers := [][]byte{pkt(fxpHandle, 1, "h")}
		if refuse == "remove" {
			packets, answers = [][]byte{pkt(fxpRemove, 1, "/f")}, nil
		}
		err := run(t, w, j, packets, answers)
		if err == nil {
			t.Fatalf("%s refused: the session went on", refuse)
		}
		if refuse != "upload" && j.relayed.Len() != 0 {
			t.Fatalf("%s refused: %d bytes were relayed anyway", refuse, j.relayed.Len())
		}
		if refuse == "upload" && strings.Contains(strings.Join(j.log, "\n"), "relay: type 004") {
			t.Fatal("the close was relayed though its upload was not recorded")
		}
	}
}

func TestSFTP_ANameCannotForgeALine_AndAnOversizedPacketEndsTheSession(t *testing.T) {
	j := &journal{}
	w := newSFTPWatch(j)
	_ = run(t, w, j, [][]byte{pkt(fxpRemove, 1, "/x\nsftp upload \"/etc/passwd\" (0 bytes)")}, nil)
	if len(j.log) == 0 || strings.Contains(j.log[0], "\n") {
		t.Fatalf("a name broke the line: %q", j.log)
	}
	// A whole, well-formed packet one byte over the limit: refused for its size, not its form.
	huge := pkt(fxpWrite, 1, "h", uint64(0), make([]byte, MaxSFTPPacket-21))
	if n := binary.BigEndian.Uint32(huge); n != MaxSFTPPacket+1 {
		t.Fatalf("the test packet is %d bytes, want %d", n, MaxSFTPPacket+1)
	}
	if err := w.clientToTarget(context.Background(), bytes.NewReader(huge), j); err == nil {
		t.Fatal("a packet over the limit was taken")
	}
	if err := w.clientToTarget(context.Background(), bytes.NewReader(pkt(fxpOpen, 1)), j); err == nil {
		t.Fatal("an open that does not read was taken")
	}
}

func TestParseSCPCommand_OnlyTheLegacySinkOrSource_NothingAShellCouldReadOtherwise(t *testing.T) {
	for _, ok := range []string{"scp -t /tmp/x", "scp -f /etc/hosts", "scp -r -t /srv/dir", "scp -v -p -d -t ~/in", "scp -q -f a,b.tar.gz"} {
		if _, accepted := ParseSCPCommand(ok); !accepted {
			t.Fatalf("%q refused", ok)
		}
	}
	for _, bad := range []string{"scp -t /tmp;rm -rf /", "scp -t /tmp/$(id)", "scp -t /a /b", "scp -t -f /x", "scp /x", "ls -la",
		"scp -t `id`", "scp -t /a|b", "scp -t ../etc", "scp -o ProxyCommand=x -t /a", "rsync --server .", "scp -t /x&&id", "scp -t"} {
		if _, accepted := ParseSCPCommand(bad); accepted {
			t.Fatalf("%q accepted", bad)
		}
	}
}

func TestSCP_EachFileIsRecordedBeforeItsHeaderAndBeforeItsEnd(t *testing.T) {
	j := &journal{}
	cmd, _ := ParseSCPCommand("scp -r -t /srv")
	stream := "D0755 0 conf\nC0644 5 a.txt\nhello\x00E\nC0600 3 b\nabc\x00"
	var out bytes.Buffer
	order := &orderWriter{j: j, w: &out}
	if err := scpStream(context.Background(), j, cmd, strings.NewReader(stream), order); err != nil {
		t.Fatal(err)
	}
	if out.String() != stream {
		t.Fatalf("relayed %q, want the stream unchanged", out.String())
	}
	got := strings.Join(j.log, "\n")
	want := strings.Join([]string{
		`event: scp upload directory "conf" into "/srv"`, "relay: D0755 0 conf\n",
		`event: scp upload "conf/a.txt" into "/srv" (5 bytes)`, "relay: C0644 5 a.txt\n", "relay: hello",
		`event: scp upload "conf/a.txt" into "/srv" (5 bytes, sha256 ` + sha([]byte("hello")) + ")", "relay: \x00", "relay: E\n",
		`event: scp upload "b" into "/srv" (3 bytes)`, "relay: C0600 3 b\n", "relay: abc",
		`event: scp upload "b" into "/srv" (3 bytes, sha256 ` + sha([]byte("abc")) + ")", "relay: \x00",
	}, "\n")
	if got != want {
		t.Fatalf("journal:\n%q\nwant:\n%q", got, want)
	}
}

func TestSCP_ARefusedRecordStopsTheFile(t *testing.T) {
	j := &journal{refuse: "(5 bytes)"}
	cmd, _ := ParseSCPCommand("scp -t /srv")
	var out bytes.Buffer
	if err := scpStream(context.Background(), j, cmd, strings.NewReader("C0644 5 a\nhello\x00"), &out); err == nil {
		t.Fatal("the file went on")
	}
	if out.Len() != 0 {
		t.Fatalf("relayed %q though the header was not recorded", out.String())
	}
}

// orderWriter records each relayed chunk in the journal, to check the order of events and data.
type orderWriter struct {
	j *journal
	w *bytes.Buffer
}

func (o *orderWriter) Write(p []byte) (int, error) {
	o.j.mu.Lock()
	o.j.log = append(o.j.log, "relay: "+string(p))
	o.j.mu.Unlock()
	return o.w.Write(p)
}

func TestBrowserSFTPRecordsCorrelatedIntentAndCompletedTransfer(t *testing.T) {
	j := &journal{}
	w := newBrowserSFTPWatch(j, true, true)
	open := pkt(fxpOpen, 11, "reports/daily.txt", uint32(fxfWrite|fxfCreate|fxfTruncate), uint32(0))
	if err := w.request(context.Background(), open); err != nil {
		t.Fatal(err)
	}
	if len(j.log) != 1 || !strings.Contains(j.log[0], "sftp browser transfer intent") {
		t.Fatalf("intent was not acknowledged before open: %v", j.log)
	}
	if err := w.answer(pkt(fxpHandle, 11, "browser-handle")); err != nil {
		t.Fatal(err)
	}
	data := []byte("browser upload bytes")
	if err := w.request(context.Background(), pkt(fxpWrite, 12, "browser-handle", uint64(0), data)); err != nil {
		t.Fatal(err)
	}
	if err := w.targetToClient(context.Background(), bytes.NewReader(pkt(fxpStatus, 12, uint32(0), "", "")), &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if err := w.request(context.Background(), pkt(fxpClose, 13, "browser-handle")); err != nil {
		t.Fatal(err)
	}
	if len(j.log) != 1 {
		t.Fatalf("result was recorded before target CLOSE acknowledgement: %v", j.log)
	}
	if err := w.targetToClient(context.Background(), bytes.NewReader(pkt(fxpStatus, 13, uint32(0), "", "")), &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if len(j.log) != 2 || !strings.Contains(j.log[1], "status=complete") || !strings.Contains(j.log[1], sha(data)) {
		t.Fatalf("completed transfer result=%v", j.log)
	}
	intentID := strings.Split(strings.Split(j.log[0], "id=")[1], " ")[0]
	resultID := strings.Split(strings.Split(j.log[1], "id=")[1], " ")[0]
	if intentID == "" || intentID != resultID {
		t.Fatalf("transfer correlation mismatch: intent=%q result=%q", intentID, resultID)
	}
}

func TestBrowserSFTPRejectsMutationsAndUnsafePaths(t *testing.T) {
	for _, tc := range []struct {
		name string
		pkt  []byte
	}{
		{"absolute", pkt(fxpOpen, 1, "/etc/passwd", uint32(fxfRead), uint32(0))},
		{"open attributes", pkt(fxpOpen, 1, "file.txt", uint32(fxfRead), uint32(1))},
		{"parent traversal", pkt(fxpOpen, 1, "../etc/passwd", uint32(fxfRead), uint32(0))},
		{"nested traversal", pkt(fxpOpen, 1, "a/../../etc/passwd", uint32(fxfRead), uint32(0))},
		{"non canonical", pkt(fxpOpen, 1, "a//b", uint32(fxfRead), uint32(0))},
		{"backslash", pkt(fxpOpen, 1, `a\\b`, uint32(fxfRead), uint32(0))},
		{"remove", pkt(fxpRemove, 2, "file.txt")},
		{"rename", pkt(fxpRename, 3, "a", "b")},
		{"mkdir", pkt(fxpMkdir, 4, "dir", uint32(0))},
		{"setstat", pkt(fxpSetstat, 5, "file", uint32(0))},
		{"symlink", pkt(fxpSymlink, 6, "link", "target")},
		{"extended", pkt(fxpExtended, 7, "posix-rename@openssh.com", "a", "b")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newBrowserSFTPWatch(&journal{}, true, true)
			if err := w.request(context.Background(), tc.pkt); err == nil {
				t.Fatal("browser SFTP accepted a forbidden operation or path")
			}
		})
	}
}

func TestBrowserSFTPEnforcesAccountDirectionPolicy(t *testing.T) {
	for _, tc := range []struct {
		name             string
		upload, download bool
		request          []byte
		wantAllowed      bool
	}{
		{name: "upload denied", upload: false, download: true, request: pkt(fxpOpen, 1, "upload.txt", uint32(fxfWrite|fxfCreate|fxfTruncate), uint32(0))},
		{name: "download denied", upload: true, download: false, request: pkt(fxpOpen, 2, "download.txt", uint32(fxfRead), uint32(0))},
		{name: "upload allowed", upload: true, download: false, request: pkt(fxpOpen, 3, "upload.txt", uint32(fxfWrite|fxfCreate|fxfTruncate), uint32(0)), wantAllowed: true},
		{name: "download allowed", upload: false, download: true, request: pkt(fxpOpen, 4, "download.txt", uint32(fxfRead), uint32(0)), wantAllowed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newBrowserSFTPWatch(&journal{}, tc.upload, tc.download)
			err := w.request(context.Background(), tc.request)
			if (err == nil) != tc.wantAllowed {
				t.Fatalf("request allowed=%v, err=%v; want allowed=%v", err == nil, err, tc.wantAllowed)
			}
		})
	}
}

func TestBrowserSFTPBoundsFileBytesAndOpenHandles(t *testing.T) {
	w := newBrowserSFTPWatch(&journal{}, true, true)
	ctx := context.Background()
	if err := w.request(ctx, pkt(fxpOpen, 1, "upload.bin", uint32(fxfWrite|fxfCreate|fxfTruncate), uint32(0))); err != nil {
		t.Fatal(err)
	}
	if err := w.answer(pkt(fxpHandle, 1, "h1")); err != nil {
		t.Fatal(err)
	}
	if err := w.request(ctx, pkt(fxpWrite, 2, "h1", uint64(100<<20), []byte("x"))); err == nil {
		t.Fatal("browser upload beyond the file limit was accepted")
	}
	for i := 0; i < 3; i++ {
		id := uint32(10 + i)
		if err := w.request(ctx, pkt(fxpOpendir, id, ".")); err != nil {
			t.Fatal(err)
		}
		if err := w.answer(pkt(fxpHandle, id, "dir"+string(rune('a'+i)))); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.request(ctx, pkt(fxpOpendir, 20, ".")); err == nil {
		t.Fatal("browser SFTP exceeded the open-handle limit")
	}
}

func TestBrowserSFTPBoundsDirectoryEntriesAndAuditsInterruptedTransfer(t *testing.T) {
	j := &journal{}
	w := newBrowserSFTPWatch(j, true, true)
	ctx := context.Background()
	if err := w.request(ctx, pkt(fxpOpendir, 1, ".")); err != nil {
		t.Fatal(err)
	}
	if err := w.answer(pkt(fxpHandle, 1, "dir")); err != nil {
		t.Fatal(err)
	}
	if err := w.request(ctx, pkt(fxpReaddir, 2, "dir")); err != nil {
		t.Fatal(err)
	}
	if err := w.answer(pkt(fxpName, 2, uint32(1001))); err == nil {
		t.Fatal("browser directory listing exceeded the entry limit")
	}
	if err := w.request(ctx, pkt(fxpOpen, 3, "partial.bin", uint32(fxfWrite|fxfCreate|fxfTruncate), uint32(0))); err != nil {
		t.Fatal(err)
	}
	if err := w.answer(pkt(fxpHandle, 3, "partial")); err != nil {
		t.Fatal(err)
	}
	if err := w.request(ctx, pkt(fxpWrite, 4, "partial", uint64(0), []byte("partial"))); err != nil {
		t.Fatal(err)
	}
	if err := w.finishIncomplete(ctx); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(j.log, "\n"), "status=incomplete") || !strings.Contains(j.log[len(j.log)-1], "0 bytes, sha256 not computed") {
		t.Fatalf("interrupted transfer was not recorded without a full-file digest: %v", j.log)
	}
}

func browserPathResolutionTest(t *testing.T, value string, creating bool) error {
	t.Helper()
	w := newBrowserSFTPWatch(&journal{}, true, true)
	targetReader, toTarget := io.Pipe()
	responseReader, toClient := io.Pipe()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	go func() { _ = w.targetToClient(ctx, responseReader, io.Discard) }()
	targetDone := make(chan struct{})
	go func() {
		defer close(targetDone)
		defer toClient.Close()
		for {
			request, err := readPacket(targetReader)
			if err != nil {
				return
			}
			r := &reader{b: request[5:]}
			id, pathValue := r.uint32(), r.string()
			var response []byte
			if request[4] == fxpRealpath {
				switch pathValue {
				case ".":
					response = pkt(fxpName, id, uint32(1), "/home/operator", "/home/operator", uint32(0))
				case "folder":
					response = pkt(fxpName, id, uint32(1), "/home/operator/folder", "/home/operator/folder", uint32(0))
				case "folder/file.txt":
					response = pkt(fxpName, id, uint32(1), "/home/operator/folder/file.txt", "/home/operator/folder/file.txt", uint32(0))
				case "escape":
					response = pkt(fxpName, id, uint32(1), "/etc", "/etc", uint32(0))
				case "outside-link":
					response = pkt(fxpName, id, uint32(1), "/etc/passwd", "/etc/passwd", uint32(0))
				default:
					response = pkt(fxpStatus, id, uint32(2), "no such file", "en")
				}
			} else if request[4] == fxpLstat && pathValue == "dangling" {
				response = pkt(fxpAttrs, id, uint32(0))
			} else {
				response = pkt(fxpStatus, id, uint32(2), "no such file", "en")
			}
			if _, err := toClient.Write(response); err != nil {
				return
			}
		}
	}()
	err := w.validateBrowserPathOnTarget(ctx, toTarget, value, creating)
	_ = toTarget.Close()
	_ = targetReader.Close()
	<-targetDone
	return err
}

func TestBrowserSFTPResolvesPathsWithinTargetHome(t *testing.T) {
	if err := browserPathResolutionTest(t, "folder/file.txt", false); err != nil {
		t.Fatalf("existing file inside SFTP root refused: %v", err)
	}
	if err := browserPathResolutionTest(t, "folder/new.txt", true); err != nil {
		t.Fatalf("new file with parent inside SFTP root refused: %v", err)
	}
	for _, value := range []string{"outside-link", "escape/new.txt", "dangling"} {
		if err := browserPathResolutionTest(t, value, value != "outside-link" && value != "dangling"); err == nil {
			t.Errorf("path %q escaped or ambiguously resolved outside SFTP root", value)
		}
	}
}

func TestBrowserSFTPDownloadDigestFollowsBytesDeliveredToBrowser(t *testing.T) {
	j := &journal{}
	w := newBrowserSFTPWatch(j, true, true)
	ctx := context.Background()
	if err := w.request(ctx, pkt(fxpOpen, 21, "report.txt", uint32(fxfRead), uint32(0))); err != nil {
		t.Fatal(err)
	}
	if err := w.answer(pkt(fxpHandle, 21, "download-handle")); err != nil {
		t.Fatal(err)
	}
	data := []byte("download bytes")
	if err := w.request(ctx, pkt(fxpRead, 22, "download-handle", uint64(0), uint32(len(data)))); err != nil {
		t.Fatal(err)
	}
	var delivered bytes.Buffer
	if err := w.targetToClient(ctx, bytes.NewReader(pkt(fxpData, 22, data)), &delivered); err != nil {
		t.Fatal(err)
	}
	if delivered.Len() == 0 {
		t.Fatal("download bytes were not relayed")
	}
	if err := w.request(ctx, pkt(fxpRead, 23, "download-handle", uint64(len(data)), uint32(16))); err != nil {
		t.Fatal(err)
	}
	if err := w.targetToClient(ctx, bytes.NewReader(pkt(fxpStatus, 23, uint32(1), "EOF", "en")), &delivered); err != nil {
		t.Fatal(err)
	}
	if err := w.request(ctx, pkt(fxpClose, 24, "download-handle")); err != nil {
		t.Fatal(err)
	}
	if err := w.targetToClient(ctx, bytes.NewReader(pkt(fxpStatus, 24, uint32(0), "", "")), &delivered); err != nil {
		t.Fatal(err)
	}
	if len(j.log) != 2 || !strings.Contains(j.log[1], "direction=download status=complete") || !strings.Contains(j.log[1], sha(data)) {
		t.Fatalf("download audit result=%v", j.log)
	}
}

type browserSFTPRequestWriter chan []byte

func (w browserSFTPRequestWriter) Write(p []byte) (int, error) {
	w <- append([]byte(nil), p...)
	return len(p), nil
}

func TestBrowserSFTPInternalRequestIDsAvoidClientRequests(t *testing.T) {
	w := newBrowserSFTPWatch(&journal{}, true, true)
	w.reads[0x80000000] = pendingRead{handle: "active", offset: 0}
	packets := make(browserSFTPRequestWriter, 1)
	result := make(chan error, 1)
	go func() {
		_, err := w.requestInternal(context.Background(), packets, fxpRealpath, ".")
		result <- err
	}()
	request := <-packets
	internalID := binary.BigEndian.Uint32(request[5:9])
	if internalID == 0x80000000 {
		t.Fatal("internal SFTP request reused an in-flight browser request identifier")
	}
	if !w.routeInternal(pkt(fxpName, internalID, uint32(1), "/home/operator", "/home/operator", uint32(0))) {
		t.Fatal("internal response was not routed to its waiter")
	}
	if err := <-result; err != nil {
		t.Fatalf("internal request failed: %v", err)
	}
}

func TestBrowserSFTPRejectsClientRequestIDUsedByInternalRequest(t *testing.T) {
	w := newBrowserSFTPWatch(&journal{}, true, true)
	w.internal[0x80000000] = make(chan []byte, 1)
	if err := w.request(context.Background(), pkt(fxpOpen, 0x80000000, "report.txt", uint32(fxfRead), uint32(0))); err == nil {
		t.Fatal("browser request collided with an internal SFTP request")
	}
}

func TestBrowserSFTPIntentAuditFailurePreventsOpeningFile(t *testing.T) {
	j := &journal{refuse: "transfer intent"}
	w := newBrowserSFTPWatch(j, true, true)
	if err := w.request(context.Background(), pkt(fxpOpen, 41, "report.txt", uint32(fxfRead), uint32(0))); err == nil {
		t.Fatal("file open continued while the intent audit was unavailable")
	}
	if len(w.opening) != 0 || len(j.relayed.Bytes()) != 0 {
		t.Fatal("file was opened or relayed without an acknowledged intent event")
	}
}

func TestBrowserSFTPResultAuditFailureBlocksCloseAcknowledgement(t *testing.T) {
	j := &journal{}
	w := newBrowserSFTPWatch(j, true, true)
	ctx := context.Background()
	if err := w.request(ctx, pkt(fxpOpen, 51, "upload.txt", uint32(fxfWrite|fxfCreate|fxfTruncate), uint32(0))); err != nil {
		t.Fatal(err)
	}
	if err := w.answer(pkt(fxpHandle, 51, "upload-handle")); err != nil {
		t.Fatal(err)
	}
	data := []byte("acknowledged bytes")
	if err := w.request(ctx, pkt(fxpWrite, 52, "upload-handle", uint64(0), data)); err != nil {
		t.Fatal(err)
	}
	if err := w.targetToClient(ctx, bytes.NewReader(pkt(fxpStatus, 52, uint32(0), "", "")), &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if err := w.request(ctx, pkt(fxpClose, 53, "upload-handle")); err != nil {
		t.Fatal(err)
	}
	j.refuse = "transfer result"
	var client bytes.Buffer
	if err := w.targetToClient(ctx, bytes.NewReader(pkt(fxpStatus, 53, uint32(0), "", "")), &client); err == nil {
		t.Fatal("target CLOSE acknowledgement was delivered without an acknowledged result audit")
	}
	if client.Len() != 0 {
		t.Fatalf("relayed %d response bytes while result audit was unavailable", client.Len())
	}
}

func TestBrowserSFTPPathMustFitAuditDetailBound(t *testing.T) {
	path := strings.Repeat("x", MaxBrowserSFTPPathBytes+1)
	if err := validateBrowserSFTPPath(path); err == nil {
		t.Fatal("path exceeding audit detail limit must be refused")
	}
}

type failingSFTPEventRecorder struct{ events []string }

func (r *failingSFTPEventRecorder) RecordEvent(_ context.Context, event string) error {
	r.events = append(r.events, event)
	return errors.New("audit unavailable")
}

func TestBrowserSFTPAuditFailureStopsBeforeTargetOpen(t *testing.T) {
	recorder := &failingSFTPEventRecorder{}
	w := newBrowserSFTPWatch(recorder, true, true)
	err := w.request(context.Background(), pkt(fxpOpen, 90, "upload.txt", uint32(fxfWrite|fxfCreate|fxfTruncate), uint32(0)))
	if err == nil || !strings.Contains(err.Error(), "audit unavailable") {
		t.Fatalf("expected fail-closed audit error, got %v", err)
	}
	if len(recorder.events) != 1 || !strings.Contains(recorder.events[0], "transfer intent") {
		t.Fatalf("intent was not the only recorded event: %v", recorder.events)
	}
	if len(w.opening) != 0 || len(w.files) != 0 {
		t.Fatalf("target OPEN remained pending after audit failure: opening=%d files=%d", len(w.opening), len(w.files))
	}
}

func TestBrowserSFTPDeniedDirectionIsAuditedBeforeRejectingOpen(t *testing.T) {
	j := &journal{}
	w := newBrowserSFTPWatch(j, true, false)
	err := w.request(context.Background(), pkt(fxpOpen, 91, "private.txt", uint32(fxfRead), uint32(0)))
	if err == nil || !strings.Contains(err.Error(), "disabled by account policy") {
		t.Fatalf("download should be denied by account policy: %v", err)
	}
	if len(j.log) != 2 || !strings.Contains(j.log[0], "transfer intent") || !strings.Contains(j.log[1], "status=failed") || !strings.Contains(j.log[1], "reason=\"account_policy_denied\"") {
		t.Fatalf("denied direction was not fully audited: %v", j.log)
	}
	if _, ok := w.opening[91]; ok {
		t.Fatal("denied open was left pending for forwarding")
	}
}

func TestBrowserSFTPFailedWriteAcknowledgementProducesFailedResult(t *testing.T) {
	j := &journal{}
	w := newBrowserSFTPWatch(j, true, true)
	ctx := context.Background()
	if err := w.request(ctx, pkt(fxpOpen, 31, "failed.bin", uint32(fxfWrite|fxfCreate|fxfTruncate), uint32(0))); err != nil {
		t.Fatal(err)
	}
	if err := w.answer(pkt(fxpHandle, 31, "failed-handle")); err != nil {
		t.Fatal(err)
	}
	if err := w.request(ctx, pkt(fxpWrite, 32, "failed-handle", uint64(0), []byte("not committed"))); err != nil {
		t.Fatal(err)
	}
	if err := w.targetToClient(ctx, bytes.NewReader(pkt(fxpStatus, 32, uint32(4), "failure", "en")), &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if err := w.request(ctx, pkt(fxpClose, 33, "failed-handle")); err != nil {
		t.Fatal(err)
	}
	if err := w.targetToClient(ctx, bytes.NewReader(pkt(fxpStatus, 33, uint32(0), "", "")), &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if len(j.log) != 2 || !strings.Contains(j.log[1], "status=failed") || !strings.Contains(j.log[1], "0 bytes, sha256 not computed") {
		t.Fatalf("failed upload was not recorded without a full-file digest: %v", j.log)
	}
}

// owingJournal keeps the end of an interrupted transfer for later (ADR-0247).
type owingJournal struct {
	journal
	owed []BrowserSFTPTransferEvent
}

func (j *owingJournal) OweBrowserSFTPTransfer(event BrowserSFTPTransferEvent) {
	j.owed = append(j.owed, event)
}

func TestBrowserSFTPInterruptedTransferIsHandedOverAndACompleteOneIsNot(t *testing.T) {
	j := &owingJournal{}
	w := newBrowserSFTPWatch(&j.journal, true, true)
	w.events = j
	ctx := context.Background()
	for i, name := range []string{"whole.txt", "cut.txt"} {
		if err := w.request(ctx, pkt(fxpOpen, uint32(10+i), name, uint32(fxfWrite|fxfCreate|fxfTruncate), uint32(0))); err != nil {
			t.Fatal(err)
		}
		if err := w.answer(pkt(fxpHandle, uint32(10+i), name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.request(ctx, pkt(fxpClose, 20, "whole.txt")); err != nil {
		t.Fatal(err)
	}
	j.refuse = "transfer result" // its end is waited for, and the wait is cut
	if err := w.targetToClient(ctx, bytes.NewReader(pkt(fxpStatus, 20, uint32(0), "", "")), io.Discard); err == nil {
		t.Fatal("the end was not acknowledged")
	}
	if err := w.finishIncomplete(ctx); err != nil {
		t.Fatalf("the end was written at once: %v", err)
	}
	if len(j.owed) != 1 || j.owed[0].Path != "cut.txt" || j.owed[0].Status != "incomplete" {
		t.Fatalf("owed %+v", j.owed)
	}
}

// hastyExplorer asks for the next block as soon as it has one, before the write to it returns.
type hastyExplorer struct {
	bytes.Buffer
	ask func() error
}

func (h *hastyExplorer) Write(p []byte) (int, error) {
	n, _ := h.Buffer.Write(p)
	return n, h.ask()
}

func TestBrowserSFTPAnExplorerMayAskForTheNextBlockAtOnce(t *testing.T) {
	ctx := context.Background()
	w := newBrowserSFTPWatch(&journal{}, true, true)
	if err := w.request(ctx, pkt(fxpOpen, 1, "report.txt", uint32(fxfRead), uint32(0))); err != nil {
		t.Fatal(err)
	}
	if err := w.answer(pkt(fxpHandle, 1, "h")); err != nil {
		t.Fatal(err)
	}
	if err := w.request(ctx, pkt(fxpRead, 2, "h", uint64(0), uint32(16))); err != nil {
		t.Fatal(err)
	}
	explorer := &hastyExplorer{ask: func() error { return w.request(ctx, pkt(fxpRead, 3, "h", uint64(5), uint32(16))) }}
	if err := w.targetToClient(ctx, bytes.NewReader(pkt(fxpData, 2, []byte("block"))), explorer); err != nil {
		t.Fatalf("the next block, asked at once: %v", err)
	}
}
