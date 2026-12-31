package integration_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/openbastion/openbastion/pkg/sftpstream"
	"github.com/pkg/sftp"
)

// portalFiles is the file explorer of the portal on one session: the same requests, through the Gateway.
type portalFiles struct {
	session string
	*sftp.Client
	ws   *websocket.Conn
	ends *endingPipe
}

// endingPipe remembers why the connection ended: the SFTP client only says that it did.
type endingPipe struct {
	browserSFTPWebSocketPipe
	why atomic.Value
}

func (p *endingPipe) Read(dst []byte) (int, error) {
	n, err := p.browserSFTPWebSocketPipe.Read(dst)
	if err != nil {
		p.why.Store(err.Error())
	}
	return n, err
}

func openPortalFiles(gateway, token, session string) (*portalFiles, error) {
	post := func(path, body, cookie string, into any) (*http.Response, error) {
		req, err := http.NewRequest(http.MethodPost, gateway+"/sessions/"+session+path, strings.NewReader(body))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Cookie", cookie)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("%s: %d %.120s", path, resp.StatusCode, raw)
		}
		return resp, json.Unmarshal(raw, into)
	}
	var attach struct{ Attach, AttachID, Ticket string }
	resp, err := post("/connect", `{"transport":"web_sftp"}`, "", &attach)
	if err != nil {
		return nil, err
	}
	var cookie string
	for _, c := range resp.Cookies() {
		cookie = c.Name + "=" + c.Value
	}
	if _, err := post("/sftp/attach-ticket", `{"attachId":"`+attach.AttachID+`"}`, cookie, &attach); err != nil {
		return nil, err
	}
	ctx := context.Background()
	ws, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(gateway, "http")+attach.Attach, &websocket.DialOptions{
		HTTPHeader: http.Header{"Cookie": {cookie}, "Origin": {gateway}}, Subprotocols: []string{sftpstream.BrowserSubprotocol}})
	if err != nil {
		return nil, err
	}
	first, _ := json.Marshal(map[string]string{"type": "attach", "ticket": attach.Ticket})
	err = ws.Write(ctx, websocket.MessageText, first)
	if err == nil {
		_, _, err = ws.Read(ctx)
	}
	if err != nil {
		return nil, errors.Join(err, ws.CloseNow())
	}
	pipe := &endingPipe{browserSFTPWebSocketPipe: browserSFTPWebSocketPipe{ctx: ctx, ws: ws}}
	client, err := sftp.NewClientPipe(pipe, pipe)
	if err != nil {
		return nil, errors.Join(err, ws.CloseNow())
	}
	return &portalFiles{session, client, ws, pipe}, nil
}

// put replaces a file, as the explorer does.
func (f *portalFiles) put(name, text string) error {
	file, err := f.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err != nil {
		return err
	}
	if _, err := io.WriteString(file, text); err != nil {
		return err
	}
	return file.Close()
}

func (f *portalFiles) get(name string) (string, error) {
	file, err := f.Open(name)
	if err != nil {
		return "", err
	}
	raw, err := io.ReadAll(file)
	return string(raw), errors.Join(err, file.Close())
}

// ADR-0247 on real processes over mutual TLS and PostgreSQL, through the Gateway: the transfers of the
// portal wait for the Audit Service, each with one start and one end in the audit; one that waits never
// reaches the target once the explorer is closed, the session is over, or 30 seconds went by.
func TestPostgresFlow_ThePortalsFilesWaitForTheAudit(t *testing.T) {
	const account = "acc_portal_files"
	remote := t.TempDir()
	rig := startWaitingRig(t, "portal_files", 21240, startBrowserSFTPTransferTarget(t, "root", waitingTargetSecret, remote), account)
	if code, _, raw := rawRequest(t, http.MethodPut, rig.gateway+"/vault/accounts/"+account+"/browser-sftp-policy", rig.adminToken,
		`{"browserSftpPolicy":{"uploadEnabled":true,"downloadEnabled":true}}`); code/100 != 2 {
		t.Fatalf("policy: %d %s", code, raw)
	}
	open := func() *portalFiles {
		t.Helper()
		session, status := gatewayCreateSession(t, rig.gateway, rig.token, "", nil, account)
		if status != http.StatusCreated {
			t.Fatalf("create: %d", status)
		}
		files, err := openPortalFiles(rig.gateway, rig.token, session.ID)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = files.ws.CloseNow() })
		return files
	}
	at := func(name string) string {
		raw, err := os.ReadFile(filepath.Join(remote, name))
		if err != nil {
			return "absent"
		}
		return string(raw)
	}
	keep := func(name string) string {
		t.Helper()
		if err := os.WriteFile(filepath.Join(remote, name), []byte("precious"), 0o600); err != nil {
			t.Fatal(err)
		}
		return name
	}
	// audited lists the events of the transfers of a session, in the order of the chain.
	audited := func(session string) (events []string) {
		t.Helper()
		rows, err := rig.db.Query(`SELECT replace(action, 'session.sftp_transfer_', '') || coalesce(':' || (details::jsonb ->> 'reason'), '')
			FROM audit_events WHERE resource_id = $1 AND action LIKE 'session.sftp%' ORDER BY seq`, session)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		for rows.Next() {
			var event string
			if err := rows.Scan(&event); err != nil {
				t.Fatal(err)
			}
			events = append(events, event)
		}
		return
	}
	says := func(what string, f *portalFiles, want ...string) {
		t.Helper()
		for deadline := time.Now().Add(15 * time.Second); !slices.Equal(audited(f.session), want); time.Sleep(100 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Errorf("%s: the audit says %v, want %v", what, audited(f.session), want)
				return
			}
		}
	}
	// recorded waits: the proxy writes an end to the audit first, then to the recording, which confirms it.
	// The limit of the throughput comes first in it (ADR-0172).
	recorded := func(what string, f *portalFiles, want int) {
		t.Helper()
		var n, unconfirmed int
		for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			if n, unconfirmed = rig.recorded(f.session); n == 1+want && unconfirmed == 0 {
				return
			}
		}
		t.Errorf("%s: %d entries, want %d, %d unconfirmed", what, n, 1+want, unconfirmed)
	}
	const never = "incomplete:not_transmitted"

	t.Run("the Audit Service restarts during transfers", func(t *testing.T) {
		const files = 40
		var running sync.WaitGroup
		transfers := map[string]func(f *portalFiles, i int) error{
			"up": func(f *portalFiles, i int) error {
				name := fmt.Sprintf("up-%d", i)
				err := f.put(name, name)
				if got := at(name); err == nil && got != name {
					err = fmt.Errorf("the target has %q", got)
				}
				return err
			},
			"down": func(f *portalFiles, i int) error {
				got, err := f.get(fmt.Sprintf("down-%d", i))
				if err == nil && got != "precious" {
					err = fmt.Errorf("read %q", got)
				}
				return err
			},
		}
		for i := range files {
			keep(fmt.Sprintf("down-%d", i))
		}
		for what, transfer := range transfers {
			f := open()
			running.Go(func() {
				for i := range files {
					if err := transfer(f, i); err != nil {
						t.Errorf("%s, file %d: %v", what, i, err)
						return
					}
					time.Sleep(25 * time.Millisecond)
				}
				says(what, f, slices.Repeat([]string{"started", "completed"}, files)...)
				recorded(what, f, 2*files)
			})
		}
		time.Sleep(500 * time.Millisecond)
		stopService(t, rig.audit.runningService)
		time.Sleep(4 * time.Second)
		rig.audit = rig.startAudit()
		running.Wait()
	})

	t.Run("the answer is lost after the event was written", func(t *testing.T) {
		f := open()
		rig.proxyAudit.loseNextAnswer()
		if err := f.put("lost", "x"); err != nil || rig.proxyAudit.answersLost() != 1 {
			t.Errorf("%v, %d answers lost", err, rig.proxyAudit.answersLost())
		}
		says("a lost answer", f, "started", "completed")
	})

	t.Run("an explorer that is closed, and a session that is over, while the audit is away", func(t *testing.T) {
		leaves, revoked, ends, endsAlone, cut := open(), open(), open(), open(), open()
		for _, name := range []string{"left", "revoked", "left-read"} {
			keep(name)
		}
		half := func(f *portalFiles, name string) *sftp.File {
			file, err := f.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
			if err == nil {
				_, err = io.WriteString(file, name)
			}
			if err != nil {
				t.Fatal(err)
			}
			return file
		}
		ending, endingAlone := half(ends, "ends"), half(endsAlone, "ends-alone")
		half(cut, "cut")
		rig.proxyAudit.set(true)
		go func() { _ = leaves.put("left", "") }()
		go func() { _ = revoked.put("revoked", "") }()
		closed := make(chan error, 1)
		go func() { closed <- ending.Close() }()
		go func() { _ = endingAlone.Close() }()
		time.Sleep(time.Second)
		_ = leaves.ws.CloseNow()
		_ = endsAlone.ws.CloseNow()
		begun := time.Now()
		rig.end(revoked.session)
		rig.end(cut.session)
		if took := time.Since(begun); took > 4*time.Second {
			t.Errorf("two sessions were ended in %v: the end of a transfer held them", took)
		}
		time.Sleep(3 * time.Second)
		rig.proxyAudit.set(false)
		if err := <-closed; err != nil {
			t.Errorf("the end of a transfer whose content went through: %v", err)
		}
		says("left", leaves, "started", never)
		says("revoked", revoked, "started", never)
		says("ends", ends, "started", "completed")
		says("ends alone", endsAlone, "started", "completed")
		says("cut in the middle", cut, "started", "incomplete")
		for _, name := range []string{"left", "revoked"} {
			if got := at(name); got != "precious" {
				t.Errorf("%s: it reached the target, which has %q", name, got)
			}
		}
		recorded("ends alone", endsAlone, 2)
	})

	t.Run("the recorder is away once the start is audited", func(t *testing.T) {
		f := open()
		keep("unrecorded")
		rig.toRecorder.set(true)
		defer rig.toRecorder.set(false)
		go func() { _ = f.put("unrecorded", "") }()
		waitUntil(t, 5*time.Second, "the start in the audit", func() bool { return len(audited(f.session)) == 1 })
		time.Sleep(time.Second)
		_ = f.ws.CloseNow()
		says("unrecorded", f, "started", never)
		if got := at("unrecorded"); got != "precious" {
			t.Errorf("it reached the target, which has %q", got)
		}
	})

	t.Run("an absence that lasts", func(t *testing.T) {
		f := open()
		keep("late")
		rig.proxyAudit.set(true)
		defer rig.proxyAudit.set(false)
		begun := time.Now()
		if err := f.put("late", ""); err == nil {
			t.Error("the transfer went on without the audit")
		}
		if took := time.Since(begun); took < 25*time.Second || took > 34*time.Second {
			t.Errorf("ended after %v", took)
		}
		rig.proxyAudit.set(false)
		time.Sleep(time.Second)
		if got := at("late"); got != "precious" {
			t.Errorf("it reached the target, which has %q", got)
		}
	})
}

// The same wait as a person sees it: the notice after two seconds, gone with the answer, and the file sent.
func TestPostgresFlow_ThePortalSaysThatAFileWaits_InAHeadlessBrowser(t *testing.T) {
	portal, chrome := os.Getenv("OPENBASTION_TERMINAL_UI_DIR"), findChrome()
	if portal == "" || chrome == "" {
		if os.Getenv("OPENBASTION_TERMINAL_BROWSER_REQUIRED") == "1" {
			t.Fatalf("this test needs OPENBASTION_TERMINAL_UI_DIR (%q) and Chrome (%q)", portal, chrome)
		}
		t.Skip("OPENBASTION_TERMINAL_UI_DIR (make ui-build-terminal) or Chrome is missing")
	}
	const account = "acc_portal_files_page"
	remote := t.TempDir()
	rig := startWaitingRig(t, "portal_files_page", 21252, startBrowserSFTPTransferTarget(t, "root", waitingTargetSecret, remote), account)
	if code, _, raw := rawRequest(t, http.MethodPut, rig.gateway+"/vault/accounts/"+account+"/browser-sftp-policy", rig.adminToken,
		`{"browserSftpPolicy":{"uploadEnabled":true,"downloadEnabled":true}}`); code/100 != 2 {
		t.Fatalf("policy: %d %s", code, raw)
	}
	if _, status := gatewayCreateSession(t, rig.gateway, rig.token, "", nil, account); status != http.StatusCreated {
		t.Fatalf("create: %d", status)
	}

	page := startHeadlessChrome(t, chrome)
	page.dump = t.TempDir()
	page.viewport(1400, 1000)
	page.call("Page.navigate", map[string]any{"url": rig.gateway + "/portal/"})
	page.waitTrue("the portal's login form", `!!document.querySelector('input[autocomplete="username"]')`, 30*time.Second)
	page.fill(`input[autocomplete="username"]`, "waiting-holder")
	page.clickButton("Continuer")
	page.waitTrue("the password step", `!!document.querySelector('input[autocomplete="current-password"]')`, 10*time.Second)
	page.fill(`input[autocomplete="current-password"]`, "waiting-holder-long-password")
	page.clickButton("Se connecter")
	button := func(text string) string {
		return `[...document.querySelectorAll("button, nav a")].find((b) => b.innerText.trim().split("\n")[0] === "` + text + `")`
	}
	page.waitTrue("the portal's sections", "!!"+button("Sessions"), 30*time.Second)
	page.eval(button("Sessions") + ".click(), true")
	page.waitTrue("the session's files", "!!"+button("Parcourir les fichiers"), 30*time.Second)
	page.eval(button("Parcourir les fichiers") + ".click(), true")
	page.waitTrue("the explorer", "!!"+button("Envoyer un fichier"), 30*time.Second)

	upload := func(name string) {
		page.eval(`(() => { const files = new DataTransfer(); files.items.add(new File(["content of ` + name + `"], "` + name + `"));
			const input = document.querySelector('input[type="file"]'); input.files = files.files;
			input.dispatchEvent(new Event("change", { bubbles: true })); return true; })()`)
	}
	notice := `document.body.innerText.includes("En attente de réponse")`
	rig.proxyAudit.set(true)
	upload("waits.txt")
	begun := time.Now()
	page.waitTrue("the notice", notice, 10*time.Second)
	if took := time.Since(begun); took < 1500*time.Millisecond || took > 5*time.Second {
		t.Errorf("the notice came after %v", took)
	}
	if _, err := os.Stat(filepath.Join(remote, "waits.txt")); err == nil {
		t.Error("the target has a file whose start is not in the audit")
	}
	rig.proxyAudit.set(false)
	page.waitTrue("the end of the transfer, without the notice", `document.body.innerText.includes("Envoi terminé.") && !`+notice, 15*time.Second)
	if raw, err := os.ReadFile(filepath.Join(remote, "waits.txt")); err != nil || string(raw) != "content of waits.txt" {
		t.Errorf("the target has %q (%v)", raw, err)
	}
	page.clickButton("Télécharger")
	page.waitTrue("the download", `document.body.innerText.includes("Téléchargement préparé.")`, 15*time.Second)

	rig.proxyAudit.set(true)
	upload("left.txt")
	page.waitTrue("the notice again", notice, 10*time.Second)
	page.clickButton("Fermer l’explorateur")
	time.Sleep(time.Second)
	rig.proxyAudit.set(false)
	time.Sleep(3 * time.Second)
	if _, err := os.Stat(filepath.Join(remote, "left.txt")); err == nil {
		t.Error("a file whose explorer was closed reached the target")
	}
}
