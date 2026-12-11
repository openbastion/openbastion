package integration_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// A headless Chrome, driven by the Chrome DevTools Protocol over its WebSocket (ADR-0095,
// increment 5): what a real browser does with the Admin UI, with no dependency but the WebSocket
// client the module already has. The browser is the one the CI runner has (CHROME, or the first of
// google-chrome, chromium, chromium-browser on PATH).

// findChrome is the browser to run, or "" when there is none.
func findChrome() string {
	if path := os.Getenv("CHROME"); path != "" {
		return path
	}
	for _, name := range []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser"} {
		if path, err := exec.LookPath(name); err == nil {
			return path
		}
	}
	return ""
}

type cdpPage struct {
	t    *testing.T
	conn *websocket.Conn
	next int
	// dump is where a failed wait leaves its screenshot, when set.
	dump string
}

// startHeadlessChrome starts chrome with nothing of the user's, and returns its first page.
func startHeadlessChrome(t *testing.T, chrome string) *cdpPage {
	t.Helper()
	proc, port, err := launchChrome(chrome, 30*time.Second)
	launched := err == nil
	if proc != nil {
		t.Cleanup(func() {
			// What Chrome wrote, when the test failed after it started: a crash in the middle of a
			// test says why there (a failed start already says it in its own message).
			if launched && t.Failed() {
				t.Logf("Chrome wrote, at the end of the test:\n%s", proc.output.text())
			}
			if !proc.stop() {
				t.Logf("Chrome's profile %s left behind", proc.profile)
			}
		})
	}
	if err != nil {
		t.Fatal(err)
	}
	var targets []struct{ Type, WebSocketDebuggerURL string }
	for deadline := time.Now().Add(15 * time.Second); ; {
		resp, err := http.Get("http://127.0.0.1:" + port + "/json/list")
		if err == nil {
			err = json.NewDecoder(resp.Body).Decode(&targets)
			_ = resp.Body.Close()
		}
		for _, target := range targets {
			if target.Type == "page" {
				conn, _, err := websocket.Dial(context.Background(), target.WebSocketDebuggerURL, nil)
				if err != nil {
					t.Fatalf("DevTools: %v", err)
				}
				conn.SetReadLimit(64 << 20) // screenshots
				t.Cleanup(func() { _ = conn.Close(websocket.StatusNormalClosure, "") })
				return &cdpPage{t: t, conn: conn}
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("no page in Chrome: %v", err)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// chromeProcess is a Chrome started by launchChrome: its process group, its profile, and the tail of
// what it wrote on its standard output and error.
type chromeProcess struct {
	cmd     *exec.Cmd
	profile string
	output  *outputTail
	// exited is closed once Chrome itself has exited; waitErr is then how.
	exited  chan struct{}
	waitErr error
	// drained is closed once nothing holds Chrome's output pipe open any more.
	drained chan struct{}
}

// launchChrome starts chrome headless with a profile of its own, and waits at most portWithin for
// the port of its DevTools. When Chrome exits first, it says so at once, with its exit status and
// what it wrote, instead of waiting out the delay: "Chrome did not open its DevTools port" alone
// left the cause unknown (CI of PR #471, fr-FR, and of 20 November, 2022 32 bpp). The returned
// process, when not nil, is the caller's to stop, error or not.
func launchChrome(chrome string, portWithin time.Duration) (*chromeProcess, string, error) {
	// Not t.TempDir: Chrome's children keep writing to the profile for a moment after it dies, and
	// t.TempDir's own removal then fails the test (CI of PR #157, fr-FR: "directory not empty").
	profile, err := os.MkdirTemp("", "ob-chrome-")
	if err != nil {
		return nil, "", err
	}
	cmd := exec.Command(chrome, "--headless=new", "--no-first-run", "--no-default-browser-check", "--disable-gpu",
		"--disable-extensions", "--no-proxy-server", "--remote-debugging-port=0", "--user-data-dir="+profile, "--window-size=1400,1000", "about:blank")
	if os.Getuid() == 0 {
		cmd.Args = append(cmd.Args, "--no-sandbox")
	}
	// Its own process group, so that its children die with it.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	// A pipe of our own rather than an io.Writer: with a Writer, cmd.Wait would also wait for every
	// child that inherited the pipe, and a Chrome that died would not be seen to die.
	reader, writer, err := os.Pipe()
	if err != nil {
		_ = os.RemoveAll(profile)
		return nil, "", err
	}
	cmd.Stdout, cmd.Stderr = writer, writer
	if err := cmd.Start(); err != nil {
		_ = reader.Close()
		_ = writer.Close()
		_ = os.RemoveAll(profile)
		return nil, "", fmt.Errorf("starting %s: %w", chrome, err)
	}
	_ = writer.Close()
	proc := &chromeProcess{cmd: cmd, profile: profile, output: &outputTail{limit: 16 << 10},
		exited: make(chan struct{}), drained: make(chan struct{})}
	go func() {
		_, _ = io.Copy(proc.output, reader)
		_ = reader.Close()
		close(proc.drained)
	}()
	go func() {
		proc.waitErr = cmd.Wait()
		close(proc.exited)
	}()

	// Chrome writes the port it took, then the browser's path, in its profile.
	deadline := time.NewTimer(portWithin)
	defer deadline.Stop()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		if raw, err := os.ReadFile(filepath.Join(profile, "DevToolsActivePort")); err == nil {
			if port := strings.TrimSpace(strings.Split(string(raw), "\n")[0]); port != "" {
				return proc, port, nil
			}
		}
		select {
		case <-proc.exited:
			// What it wrote before dying, once read: its children may hold the pipe a little longer.
			select {
			case <-proc.drained:
			case <-time.After(2 * time.Second):
			}
			return proc, "", fmt.Errorf("Chrome exited before opening its DevTools port (%v); it wrote:\n%s",
				proc.waitErr, proc.output.text())
		case <-deadline.C:
			return proc, "", fmt.Errorf("Chrome did not open its DevTools port within %s, and is still running (pid %d); it wrote:\n%s",
				portWithin, cmd.Process.Pid, proc.output.text())
		case <-tick.C:
		}
	}
}

// stop kills Chrome's process group and removes its profile; false when the profile stayed.
func (p *chromeProcess) stop() bool {
	_ = syscall.Kill(-p.cmd.Process.Pid, syscall.SIGKILL)
	<-p.exited
	for attempt := 0; attempt < 20; attempt++ {
		if os.RemoveAll(p.profile) == nil {
			return true
		}
		time.Sleep(250 * time.Millisecond)
	}
	return false
}

// outputTail keeps the last limit bytes written to it, for a message: Chrome can write a lot.
type outputTail struct {
	mu      sync.Mutex
	limit   int
	buf     []byte
	dropped int
}

func (o *outputTail) Write(b []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.buf = append(o.buf, b...)
	if extra := len(o.buf) - o.limit; extra > 0 {
		o.dropped += extra
		o.buf = append(o.buf[:0], o.buf[extra:]...)
	}
	return len(b), nil
}

func (o *outputTail) text() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	if len(o.buf) == 0 {
		return "(nothing)"
	}
	if o.dropped > 0 {
		return fmt.Sprintf("(%d bytes before)\n%s", o.dropped, o.buf)
	}
	return string(o.buf)
}

// call sends one command and returns its result; the events in between are not read for.
func (p *cdpPage) call(method string, params any) json.RawMessage {
	p.t.Helper()
	p.next++
	id := p.next
	raw, err := json.Marshal(map[string]any{"id": id, "method": method, "params": params})
	if err != nil {
		p.t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := p.conn.Write(ctx, websocket.MessageText, raw); err != nil {
		p.t.Fatalf("%s: %v", method, err)
	}
	for {
		_, data, err := p.conn.Read(ctx)
		if err != nil {
			p.t.Fatalf("%s: %v", method, err)
		}
		var answer struct {
			ID     int             `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(data, &answer) != nil || answer.ID != id {
			continue
		}
		if answer.Error != nil {
			p.t.Fatalf("%s: %s", method, answer.Error.Message)
		}
		return answer.Result
	}
}

// eval runs expression in the page, awaits it if it is a promise, and returns its value as JSON.
func (p *cdpPage) eval(expression string) json.RawMessage {
	p.t.Helper()
	var result struct {
		Result struct {
			Value json.RawMessage `json:"value"`
		} `json:"result"`
		ExceptionDetails *struct {
			Text      string `json:"text"`
			Exception struct {
				Description string `json:"description"`
			} `json:"exception"`
		} `json:"exceptionDetails"`
	}
	raw := p.call("Runtime.evaluate", map[string]any{"expression": expression, "awaitPromise": true, "returnByValue": true})
	if err := json.Unmarshal(raw, &result); err != nil {
		p.t.Fatal(err)
	}
	if result.ExceptionDetails != nil {
		p.t.Fatalf("in the page: %s %s", result.ExceptionDetails.Text, result.ExceptionDetails.Exception.Description)
	}
	return result.Result.Value
}

// waitTrue waits for expression to be true in the page.
func (p *cdpPage) waitTrue(what, expression string, limit time.Duration) {
	p.t.Helper()
	for deadline := time.Now().Add(limit); ; {
		if string(p.eval(expression)) == "true" {
			return
		}
		if time.Now().After(deadline) {
			// What the page shows, to say why: its text, and a screenshot in the dump.
			text := p.eval(`document.body ? document.body.innerText.slice(0, 1500) : "(no body)"`)
			p.screenshot(p.dump, "browser-wait-failed.png")
			p.t.Fatalf("waited %s for %s; the page says: %s", limit, what, text)
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// fill sets a React-controlled input or textarea as a person typing does: through the native setter
// of its own kind, then an input event, which React listens to.
func (p *cdpPage) fill(selector, value string) {
	p.t.Helper()
	sel, _ := json.Marshal(selector)
	val, _ := json.Marshal(value)
	p.eval(fmt.Sprintf(`(() => { const el = document.querySelector(%s); if (!el) throw new Error("no " + %s);
		Object.getOwnPropertyDescriptor(Object.getPrototypeOf(el), "value").set.call(el, %s);
		el.dispatchEvent(new Event("input", { bubbles: true })); return true; })()`, sel, sel, val))
}

// choose sets a React-controlled select as a person picking an option does: the native setter, then
// a change event, which React listens to for a select.
func (p *cdpPage) choose(selector, value string) {
	p.t.Helper()
	sel, _ := json.Marshal(selector)
	val, _ := json.Marshal(value)
	p.eval(fmt.Sprintf(`(() => { const el = document.querySelector(%s); if (!el) throw new Error("no " + %s);
		Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, "value").set.call(el, %s);
		el.dispatchEvent(new Event("change", { bubbles: true })); return el.value; })()`, sel, sel, val))
}

// clickButton clicks the button whose shown text is text: innerText, what a person reads, not
// textContent, which holds an icon's text too (run 43317319173: the section buttons).
func (p *cdpPage) clickButton(text string) {
	p.t.Helper()
	label, _ := json.Marshal(text)
	p.eval(fmt.Sprintf(`(() => { const b = [...document.querySelectorAll("button")].find((b) => b.innerText.trim() === %s);
		if (!b) throw new Error("no button " + %s); b.click(); return true; })()`, label, label))
}

// viewport sets the page's size, as a window resized to it.
func (p *cdpPage) viewport(width, height int) {
	p.t.Helper()
	p.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": width, "height": height, "deviceScaleFactor": 1, "mobile": false})
}

// screenshot writes the page as a PNG in dir, when dir is set.
func (p *cdpPage) screenshot(dir, name string) {
	p.t.Helper()
	if dir == "" {
		return
	}
	var shot struct {
		Data string `json:"data"`
	}
	if err := json.Unmarshal(p.call("Page.captureScreenshot", map[string]any{"format": "png"}), &shot); err != nil {
		p.t.Fatal(err)
	}
	png, err := base64.StdEncoding.DecodeString(shot.Data)
	if err != nil {
		p.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), png, 0o644); err != nil {
		p.t.Fatal(err)
	}
}

// clickAt presses and releases the left button at (x, y) of the page, as a person's mouse does:
// the page sees pointer events, not a scripted click.
func (p *cdpPage) clickAt(x, y float64) {
	p.t.Helper()
	p.call("Input.dispatchMouseEvent", map[string]any{"type": "mouseMoved", "x": x, "y": y})
	p.call("Input.dispatchMouseEvent", map[string]any{"type": "mousePressed", "x": x, "y": y, "button": "left", "buttons": 1, "clickCount": 1})
	p.call("Input.dispatchMouseEvent", map[string]any{"type": "mouseReleased", "x": x, "y": y, "button": "left", "buttons": 0, "clickCount": 1})
}

// cdpKey is a physical key: its code (what the page's RDP mapping reads), its key and its Windows
// virtual key code.
type cdpKey struct {
	code, key string
	vk        int
}

var (
	cdpControl = cdpKey{"ControlLeft", "Control", 17}
	cdpKeyA    = cdpKey{"KeyA", "a", 65}
	cdpKeyQ    = cdpKey{"KeyQ", "q", 81}
	cdpKeyC    = cdpKey{"KeyC", "c", 67}
	cdpKeyV    = cdpKey{"KeyV", "v", 86}
)

// press presses the keys of chord in order, then releases them in the reverse order, Control
// held as a modifier while it is down.
func (p *cdpPage) press(chord ...cdpKey) {
	p.t.Helper()
	modifiers := 0
	send := func(kind string, k cdpKey) {
		p.call("Input.dispatchKeyEvent", map[string]any{"type": kind, "code": k.code, "key": k.key,
			"windowsVirtualKeyCode": k.vk, "nativeVirtualKeyCode": k.vk, "modifiers": modifiers})
	}
	for _, k := range chord {
		if k == cdpControl {
			modifiers |= 2
		}
		send("rawKeyDown", k)
	}
	for i := len(chord) - 1; i >= 0; i-- {
		send("keyUp", chord[i])
		if chord[i] == cdpControl {
			modifiers &^= 2
		}
	}
	time.Sleep(300 * time.Millisecond)
}

// screenEndedNotice is true when the screen viewer shows its own end of session: the danger notice
// that is a direct child of the viewer (ScreenViewer, phase "ended"), found by its role, not by a
// class of the design system. The clipboard's notices sit in their own panel, and the page's notices
// outside the viewer: neither counts. A class selector here went dead when the notices moved to
// @openbastion/ui (".notice.error" matched nothing, and the check could never fail).
const screenEndedNotice = `!!document.querySelector('.screen > [role="alert"]')`

// enterCredentials signs in through the shared sign-in page (ADR-0168), as a person does: the
// identifier, "Continuer", then the password. It waits for nothing after the submit.
func (p *cdpPage) enterCredentials(username, password string) {
	p.t.Helper()
	p.fill(`input[name="username"]`, username)
	p.clickButton("Continuer")
	p.waitTrue("the password step", `!!document.querySelector('input[name="password"]')`, 10*time.Second)
	p.fill(`input[name="password"]`, password)
	p.clickButton("Se connecter")
}

// signIn logs in through the local form and waits for the authenticated navigation.
func (p *cdpPage) signIn(username, password string) {
	p.t.Helper()
	p.waitTrue("the login form", `!!document.querySelector('input[name="username"]')`, 30*time.Second)
	p.enterCredentials(username, password)
	p.waitTrue("the sections", `[...document.querySelectorAll("nav button")].some((b) => b.innerText.trim() === "Sessions")`, 30*time.Second)
}

// showSession opens the Sessions page and looks one session up by its identifier, as an operator
// does: the "Chercher une session" form of the live view, then "Afficher".
func (p *cdpPage) showSession(id string) {
	p.t.Helper()
	p.clickButton("Sessions")
	p.waitTrue("the session lookup", `!!document.querySelector('form[aria-label="Chercher une session"] input')`, 15*time.Second)
	p.fill(`form[aria-label="Chercher une session"] input`, id)
	p.clickButton("Afficher")
}

// openScreen opens the screen of the session shown, through its "Ouvrir l'écran" button.
func (p *cdpPage) openScreen() {
	p.t.Helper()
	p.waitTrue("the screen button", `[...document.querySelectorAll("button")].some((b) => b.innerText.trim() === "Ouvrir l'écran")`, 15*time.Second)
	p.clickButton("Ouvrir l'écran")
}
