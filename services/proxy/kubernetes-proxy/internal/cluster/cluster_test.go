package cluster_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/openbastion/openbastion/pkg/kubetarget"
	"github.com/openbastion/openbastion/pkg/kubetarget/kubetest"
	"github.com/openbastion/openbastion/pkg/targetdial"
	"github.com/openbastion/openbastion/pkg/terminalstream"
	. "github.com/openbastion/openbastion/services/proxy/kubernetes-proxy/internal/cluster"
	"github.com/openbastion/openbastion/services/proxy/kubernetes-proxy/internal/cluster/clustertest"
)

var dial DialFunc = (&net.Dialer{}).DialContext

func client(t *testing.T, s *clustertest.Server) *Client {
	t.Helper()
	c, err := New(dial, s.Address(), s.Target, []byte(clustertest.Token), "sess_1")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c
}

func code(err error) string {
	var r *Refusal
	if !errors.As(err, &r) {
		return ""
	}
	return r.Code
}

func TestClient_AsksThreeThings_InTheNameOfTheSession(t *testing.T) {
	s := clustertest.New(t)
	c, ctx := client(t, s), context.Background()
	if incomplete, err := c.CheckRights(ctx); err != nil || incomplete {
		t.Fatal(incomplete, err)
	}
	pod, err := c.ReadPod(ctx)
	if err != nil || pod != (Pod{UID: "uid-1", ServiceAccount: "web"}) {
		t.Fatalf("%+v %v", pod, err)
	}
	shell, err := c.OpenShell(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := shell.Write([]byte("exit\r")); err != nil {
		t.Fatal(err)
	}
	if out, err := io.ReadAll(shell); err != nil || string(out) != "/ # " {
		t.Fatalf("%q %v", out, err)
	}
	if !shell.Stop(time.Second) {
		t.Error("the cluster said how the shell ended, and it is not known")
	}
	const path = "/api/v1/namespaces/shop/pods/web-0"
	if got := strings.Join(s.Requests(), ","); got != "POST /apis/authorization.k8s.io/v1/selfsubjectrulesreviews,GET "+path+",GET "+path+"/exec" {
		t.Fatalf("asked %s", got)
	}
	for i, h := range s.Headers() {
		if h.Get("Audit-ID") != "sess_1" || h.Get("User-Agent") != "openbastion-kubernetes-proxy/sess_1" {
			t.Errorf("request %d: %q %q", i, h.Get("Audit-ID"), h.Get("User-Agent"))
		}
	}
	if got := s.Queries()[2].Encode(); got != "command=%2Fbin%2Fsh&command=-i&container=app&stdin=true&stdout=true&tty=true" {
		t.Errorf("exec asked %s", got)
	}
}

// ADR-0238 §6: the token leaves for the pinned authority and name alone, and never follows a redirect.
func TestClient_TheTokenGoesToThePinnedClusterOnly(t *testing.T) {
	for name, change := range map[string]func(*kubetarget.Target){
		"another authority": func(target *kubetarget.Target) { target.Authority = kubetest.New(t, true).PEM },
		"another name":      func(target *kubetarget.Target) { target.ServerName = "other.internal" },
	} {
		s := clustertest.New(t)
		change(&s.Target)
		c := client(t, s)
		if _, err := c.CheckRights(context.Background()); code(err) != CodeUnverified {
			t.Errorf("%s: rights: %v", name, err)
		}
		if _, err := c.OpenShell(context.Background()); code(err) != CodeUnverified {
			t.Errorf("%s: shell: %v", name, err)
		}
		if got := s.Requests(); len(got) != 0 {
			t.Errorf("%s: the server was asked %v", name, got)
		}
	}
	elsewhere := clustertest.New(t)
	s := clustertest.New(t)
	s.Before = func(w http.ResponseWriter, r *http.Request) bool {
		http.Redirect(w, r, elsewhere.URL+r.URL.Path, http.StatusTemporaryRedirect)
		return true
	}
	c := client(t, s)
	if _, err := c.ReadPod(context.Background()); code(err) != CodeAnswer {
		t.Errorf("a redirect: %v", err)
	}
	if _, err := c.OpenShell(context.Background()); code(err) != CodeAnswer {
		t.Errorf("a redirect of the shell: %v", err)
	}
	if got := elsewhere.Requests(); len(got) != 0 {
		t.Errorf("a redirect was followed: %v", got)
	}
	refused, err := New((&targetdial.Dialer{Policy: targetdial.Policy{}}).DialContext, s.Address(), s.Target, []byte(clustertest.Token), "s")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := refused.CheckRights(context.Background()); code(err) != CodeAddress || !errors.Is(err, targetdial.ErrRefused) {
		t.Errorf("an address the policy refuses: %v", err)
	}
	for name, make := range map[string]func() (*Client, error){
		"no token": func() (*Client, error) { return New(dial, s.Address(), s.Target, nil, "s") },
		"a URL": func() (*Client, error) {
			return New(dial, "https://"+s.Address(), s.Target, []byte(clustertest.Token), "s")
		},
		"no port": func() (*Client, error) { return New(dial, "k8s", s.Target, []byte(clustertest.Token), "s") },
		"no target": func() (*Client, error) {
			return New(dial, s.Address(), kubetarget.Target{}, []byte(clustertest.Token), "s")
		},
	} {
		if _, err := make(); code(err) != CodeConfiguration {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestClient_WhatTheClusterAnswersIsHostile(t *testing.T) {
	for name, tc := range map[string]struct {
		answer func(http.ResponseWriter)
		want   string
	}{
		"401":            {func(w http.ResponseWriter) { w.WriteHeader(401) }, CodeRefusedToken},
		"403":            {func(w http.ResponseWriter) { w.WriteHeader(403) }, CodeForbidden},
		"404":            {func(w http.ResponseWriter) { w.WriteHeader(404) }, CodePod},
		"500":            {func(w http.ResponseWriter) { w.WriteHeader(500) }, CodeAnswer},
		"HTML":           {func(w http.ResponseWriter) { _, _ = io.WriteString(w, "<html>") }, CodeAnswer},
		"another object": {func(w http.ResponseWriter) { _, _ = io.WriteString(w, `{"kind":"Status"}`) }, CodeAnswer},
		"another pod": {func(w http.ResponseWriter) {
			_, _ = io.WriteString(w, strings.Replace(clustertest.Pod("u", "", ""), "web-0", "web-1", 1))
		}, CodeAnswer},
		"another namespace": {func(w http.ResponseWriter) {
			_, _ = io.WriteString(w, strings.Replace(clustertest.Pod("u", "", ""), `"namespace":"shop"`, `"namespace":"bank"`, 1))
		}, CodeAnswer},
		"no uid": {func(w http.ResponseWriter) { _, _ = io.WriteString(w, clustertest.Pod("", "", "")) }, CodeAnswer},
		"too long": {func(w http.ResponseWriter) {
			_, _ = w.Write(append([]byte(clustertest.Pod("u", "", "")), bytes.Repeat([]byte(" "), 4<<20)...))
		}, CodeAnswer},
		"nothing": {func(http.ResponseWriter) { panic(http.ErrAbortHandler) }, CodeUnreachable},
	} {
		s := clustertest.New(t)
		s.Before = func(w http.ResponseWriter, _ *http.Request) bool { tc.answer(w); return true }
		_, err := client(t, s).ReadPod(context.Background())
		if code(err) != tc.want {
			t.Errorf("%s: %v, want %s", name, err, tc.want)
		}
		if strings.Contains(err.Error(), clustertest.Token) {
			t.Errorf("%s: the error holds the token", name)
		}
	}
}

func TestCheckRights_RefusesWhateverIsMoreThanAShell(t *testing.T) {
	resource := func(verb, group, resource string) string {
		return `{"status":{"resourceRules":[{"verbs":["get","` + verb + `"],"apiGroups":["","` + group + `"],"resources":["pods","` + resource + `"]}]}}`
	}
	url := func(verb, path string) string {
		return `{"status":{"nonResourceRules":[{"verbs":["` + verb + `"],"nonResourceURLs":["/version","` + path + `"]}]}}`
	}
	for rights, detail := range map[string]string{
		resource("get", "", "secrets"):                  "get secrets",
		resource("*", "", "pods"):                       "* pods",
		resource("get", "", "*"):                        "get *",
		resource("get", "*", "pods"):                    "get */pods",
		resource("create", "", "pods"):                  "create pods",
		resource("delete", "", "pods"):                  "delete pods",
		resource("get", "", "pods/log"):                 "get pods/log",
		resource("get", "", "pods/ephemeralcontainers"): "get pods/ephemeralcontainers",
		resource("delete", "", "pods/exec"):             "get pods/exec|delete",
		resource("get", "metrics.k8s.io", "pods"):       "get metrics.k8s.io/pods",
		url("post", "/api"):                             "post /version",
		url("get", "/*"):                                "get /*",
		url("get", "*"):                                 "get *",
		url("get", "/metrics"):                          "get /metrics",
		url("get", "/apis/apps/v1"):                     "get /apis/apps/v1",
		url("get", "/debug\u00e9\\n"):                   "get /debug??",
	} {
		s := clustertest.New(t)
		s.Rights = rights
		_, err := client(t, s).CheckRights(context.Background())
		var refusal *Refusal
		if !errors.As(err, &refusal) || refusal.Code != CodeTokenTooBroad || !strings.Contains(refusal.Detail, strings.TrimPrefix(detail[strings.Index(detail, "|")+1:], "|")) {
			t.Errorf("%s: %v, want %q", rights, err, detail)
		}
	}
	s := clustertest.New(t)
	s.Rights = resource("get", "", strings.Repeat("a", 5000))
	var refusal *Refusal
	if _, err := client(t, s).CheckRights(context.Background()); !errors.As(err, &refusal) || len(refusal.Detail) != 200 {
		t.Errorf("a long name reaches the audit whole: %v", err)
	}
	s.Rights = `{"status":{"incomplete":true}}`
	if incomplete, err := client(t, s).CheckRights(context.Background()); err != nil || !incomplete {
		t.Errorf("an incomplete answer: %t %v", incomplete, err)
	}
}

// ADR-0238 §10: every way into the node that a pod declares closes it, unless the account permits it.
func TestReadPod_RefusesAccessToTheNode(t *testing.T) {
	const shared = `,"shareProcessNamespace":true,"initContainers":[{"name":"i","securityContext":{"privileged":true}}]`
	const volume = `,"volumes":[{"name":"root","hostPath":{"path":"/"}},{"name":"tmp","emptyDir":{}}]`
	for name, tc := range map[string]struct{ extra, more, want string }{
		"host processes":              {`,"hostPID":true`, "", "hostPID"},
		"host IPC":                    {`,"hostIPC":true`, "", "hostIPC"},
		"host network":                {`,"hostNetwork":true`, "", "hostNetwork"},
		"privileged":                  {"", `,"securityContext":{"privileged":true}`, "privileged"},
		"a capability":                {"", `,"securityContext":{"capabilities":{"add":["NET_BIND_SERVICE","CAP_SYS_ADMIN"]}}`, "capability SYS_ADMIN"},
		"every capability":            {"", `,"securityContext":{"capabilities":{"add":["all"]}}`, "capability ALL"},
		"an unmasked proc":            {"", `,"securityContext":{"procMount":"Unmasked"}`, "procMount"},
		"a Windows host process":      {"", `,"securityContext":{"windowsOptions":{"hostProcess":true}}`, "hostProcess"},
		"a Windows host process pod":  {`,"securityContext":{"windowsOptions":{"hostProcess":true}}`, "", "hostProcess"},
		"files of the node":           {volume, `,"volumeMounts":[{"name":"root","mountPath":"/host"}]`, "hostPath"},
		"a neighbour, same processes": {shared, "", "privileged"},
	} {
		s := clustertest.New(t)
		s.Pods = []string{clustertest.Pod("u", tc.extra, tc.more)}
		_, err := client(t, s).ReadPod(context.Background())
		var refusal *Refusal
		if !errors.As(err, &refusal) || refusal.Code != CodeNodeAccess || refusal.Detail != tc.want {
			t.Errorf("%s: %v", name, err)
		}
		s.Target.NodeAccess = true
		if pod, err := client(t, s).ReadPod(context.Background()); err != nil || pod.NodeAccess != tc.want {
			t.Errorf("%s, permitted: %+v %v", name, pod, err)
		}
	}
	for name, tc := range map[string]struct{ extra, more string }{
		"a volume of the node it does not mount": {volume, `,"volumeMounts":[{"name":"tmp","mountPath":"/tmp"}]`},
		"a privileged neighbour":                 {strings.Replace(shared, `"shareProcessNamespace":true,`, "", 1), ""},
		"everything said false":                  {`,"hostPID":false,"hostNetwork":false`, `,"securityContext":{"privileged":false,"procMount":"Default","capabilities":{"drop":["ALL"]}}`},
	} {
		s := clustertest.New(t)
		s.Pods = []string{clustertest.Pod("u", tc.extra, tc.more)}
		if pod, err := client(t, s).ReadPod(context.Background()); err != nil || pod.NodeAccess != "" {
			t.Errorf("%s: %+v %v", name, pod, err)
		}
	}
}

func TestReadPod_RefusesAPodThatRunsNothing(t *testing.T) {
	good := clustertest.Pod("u", "", "")
	for name, pod := range map[string]string{
		"pending":               strings.Replace(good, `"phase":"Running"`, `"phase":"Pending"`, 1),
		"being deleted":         strings.Replace(good, `"uid":"u"`, `"uid":"u","deletionTimestamp":"2026-12-27T10:00:00Z"`, 1),
		"no such container":     strings.Replace(good, `{"name":"app"}`, `{"name":"other"}`, 1),
		"the container stopped": strings.Replace(good, `"running":`, `"terminated":`, 1),
	} {
		if pod == good {
			t.Fatalf("%s changes nothing", name)
		}
		s := clustertest.New(t)
		s.Pods = []string{pod}
		if _, err := client(t, s).ReadPod(context.Background()); code(err) != CodePod {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func openShell(t *testing.T, s *clustertest.Server) *Shell {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	shell, err := client(t, s).OpenShell(ctx)
	cancel() // the shell outlives the context it was opened with
	if err != nil {
		t.Fatal(err)
	}
	return shell
}

func TestShell_TellsTheProgramToEnd_AndSaysWhetherItDid(t *testing.T) {
	s := clustertest.New(t)
	shell := openShell(t, s)
	if err := shell.Resize(terminalstream.Resize{Cols: 133, Rows: 44}); err != nil {
		t.Fatal(err)
	}
	seen := make([]byte, 64)
	for got := ""; !strings.Contains(got, `<{"Width":133,"Height":44}>`); {
		n, err := shell.Read(seen)
		if err != nil {
			t.Fatalf("after %q: %v", got, err)
		}
		got += string(seen[:n])
	}
	go func() { _, _ = io.Copy(io.Discard, shell) }()
	if !shell.Stop(2 * time.Second) {
		t.Error("the shell ended, and it is said that it may not have")
	}
	if !strings.HasPrefix(s.Typed(), "\x03\x04") {
		t.Errorf("typed %q", s.Typed())
	}

	deaf := clustertest.New(t)
	deaf.Exec = func(ctx context.Context, conn *websocket.Conn) { deaf.Echo(ctx, conn, false) }
	shell = openShell(t, deaf)
	go func() { _, _ = io.Copy(io.Discard, shell) }()
	start := time.Now()
	if shell.Stop(500 * time.Millisecond) {
		t.Error("a program that ignores the signals is said to have ended")
	}
	if took := time.Since(start); took < 450*time.Millisecond || took > time.Second {
		t.Errorf("waited %s", took)
	}
	if n := strings.Count(deaf.Typed(), "\x03\x04"); n < 2 {
		t.Errorf("told %d times", n)
	}

	lost := clustertest.New(t)
	lost.Exec = func(_ context.Context, conn *websocket.Conn) { _ = conn.CloseNow() }
	shell = openShell(t, lost)
	if _, err := io.ReadAll(shell); err == nil {
		t.Error("a lost connection reads as an end")
	}
	if start := time.Now(); shell.Stop(5*time.Second) || time.Since(start) > time.Second {
		t.Errorf("a lost connection: ended, or waited for %s", time.Since(start))
	}
}

func TestShell_RefusesWhatIsNotOne(t *testing.T) {
	for name, message := range map[string]struct {
		kind websocket.MessageType
		data string
	}{
		"text":               {websocket.MessageText, "\x01hello"},
		"empty":              {websocket.MessageBinary, ""},
		"an unknown channel": {websocket.MessageBinary, "\x09hello"},
		"input":              {websocket.MessageBinary, "\x00ls"},
		"a status unread":    {websocket.MessageBinary, "\x03hello"},
		"a status without":   {websocket.MessageBinary, "\x03{}"},
		"too long":           {websocket.MessageBinary, "\x01" + strings.Repeat("a", 1<<20)},
	} {
		s := clustertest.New(t)
		s.Exec = func(ctx context.Context, conn *websocket.Conn) {
			_ = conn.Write(ctx, message.kind, []byte(message.data))
			_, _, _ = conn.Read(ctx)
		}
		shell := openShell(t, s)
		if out, err := io.ReadAll(shell); err == nil || len(out) > 0 {
			t.Errorf("%s: %d bytes, %v", name, len(out), err)
		}
		if shell.Stop(time.Second) {
			t.Errorf("%s: said to have ended", name)
		}
	}
}

func TestOpenShell_NeedsTheProtocolOfExec(t *testing.T) {
	s := clustertest.New(t)
	s.Before = func(w http.ResponseWriter, r *http.Request) bool {
		if conn, err := websocket.Accept(w, r, nil); err == nil {
			_ = conn.CloseNow()
		}
		return true
	}
	var refusal *Refusal
	if _, err := client(t, s).OpenShell(context.Background()); !errors.As(err, &refusal) || refusal.Detail != "no protocol of exec" {
		t.Errorf("a server that chose no protocol: %v", err)
	}
}

func TestShell_TypesLongInputInOrder(t *testing.T) {
	s := clustertest.New(t)
	shell := openShell(t, s)
	go func() { _, _ = io.Copy(io.Discard, shell) }()
	long := strings.Repeat("0123456789abcdef", 6000)
	if n, err := shell.Write([]byte(long + "exit\r")); err != nil || n != len(long)+5 {
		t.Fatal(n, err)
	}
	for deadline := time.Now().Add(5 * time.Second); s.Typed() != long+"exit\r"; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("typed %d bytes of %d", len(s.Typed()), len(long)+5)
		}
	}
}

// The Gateway passes on the reasons it knows, and no other.
func TestCodes_AreKnownToTheGateway(t *testing.T) {
	source, err := os.ReadFile("client.go")
	if err != nil {
		t.Fatal(err)
	}
	codes := regexp.MustCompile(`(?m)^\s+Code\w+\s+= "(\w+)"`).FindAllStringSubmatch(string(source), -1)
	if len(codes) != 14 {
		t.Fatalf("%d codes read", len(codes))
	}
	for _, code := range codes {
		if !terminalstream.KnownKubernetesEnd(code[1]) {
			t.Errorf("%s is not", code[1])
		}
	}
}

const web, db = `{"app":"web","v":"1"}`, `{"app":"db"}`

func selecting(t *testing.T) *clustertest.Server {
	s := clustertest.New(t)
	s.Target.Pod, s.Target.PodSelector = "", "app=web"
	return s
}

// ADR-0238 §8: only what the account may open is offered, whatever the cluster lists.
func TestListPods_OffersWhatTheAccountMayOpen(t *testing.T) {
	const privileged = `,"securityContext":{"privileged":true}`
	s := selecting(t)
	s.List = []string{
		clustertest.Labelled("web-1", "u1", web, ""), clustertest.Labelled("web-0", "u0", web, ""),
		clustertest.Labelled("db-0", "u2", db, ""), clustertest.Labelled("none", "u3", "{}", ""),
		clustertest.Labelled("node-0", "u4", web, privileged),
		strings.Replace(clustertest.Labelled("old", "u5", web, ""), `"running":`, `"terminated":`, 1),
	}
	s.Continue = "more"
	c := client(t, s)
	names, cut, err := c.ListPods(context.Background())
	if err != nil || strings.Join(names, ",") != "web-0,web-1" || !cut {
		t.Fatalf("%v %t %v", names, cut, err)
	}
	if got := s.Requests()[0] + "?" + s.Queries()[0].Encode(); got != "GET /api/v1/namespaces/shop/pods?fieldSelector=status.phase%3DRunning&labelSelector=app%3Dweb&limit=100" {
		t.Errorf("asked %s", got)
	}
	for _, name := range []string{"db-0", "node-0", "old", "web-9", ""} {
		if _, err := c.Choose(name); code(err) != CodeNotChosen {
			t.Errorf("%q was taken: %v", name, err)
		}
	}
	if _, err := c.ReadPod(context.Background()); code(err) != CodeNotChosen || len(s.Requests()) != 1 {
		t.Errorf("a pod nobody chose: %v, asked %v", err, s.Requests())
	}
	if target, err := c.Choose("web-1"); err != nil || target.Pod != "web-1" || target.PodSelector != "app=web" {
		t.Errorf("%+v %v", target, err)
	}

	for name, tc := range map[string]struct {
		list []string
		code string
		says string
	}{
		"none":               {nil, CodePod, "no pod of the selection"},
		"none of the labels": {[]string{clustertest.Labelled("db-0", "u", db, "")}, CodePod, "no pod of the selection"},
		"the node alone":     {[]string{clustertest.Labelled("node-0", "u", web, privileged)}, CodeNodeAccess, "privileged"},
		"a name twice":       {[]string{clustertest.Labelled("web-0", "u", web, ""), clustertest.Labelled("web-0", "v", web, "")}, CodeAnswer, "name of a pod"},
		"not a name":         {[]string{clustertest.Labelled("../secrets", "u", web, "")}, CodeAnswer, "name of a pod"},
		"another namespace":  {[]string{strings.Replace(clustertest.Labelled("web-0", "u", web, ""), `"namespace":"shop"`, `"namespace":"bank"`, 1)}, CodeAnswer, "not the pod"},
		"more than asked":    {strings.Split(strings.Repeat("{}|", 100)+"{}", "|"), CodeAnswer, "not the list"},
	} {
		s := selecting(t)
		s.List = tc.list
		if names, _, err := client(t, s).ListPods(context.Background()); names != nil || code(err) != tc.code || !strings.Contains(err.Error(), tc.says) {
			t.Errorf("%s: %v %v", name, names, err)
		}
	}
	s = selecting(t)
	s.Before = func(w http.ResponseWriter, _ *http.Request) bool {
		_, _ = io.WriteString(w, `{"kind":"Pod"}`)
		return true
	}
	if _, _, err := client(t, s).ListPods(context.Background()); code(err) != CodeAnswer {
		t.Errorf("another object: %v", err)
	}
}

// The pod read after the choice is the one of the list, and still carries the labels.
func TestReadPod_TheOneChosen(t *testing.T) {
	for name, tc := range map[string]struct{ pod, code string }{
		"the same":          {clustertest.Single("web-1", "u1", web), ""},
		"its namesake":      {clustertest.Single("web-1", "u9", web), CodeReplaced},
		"without its label": {clustertest.Single("web-1", "u1", db), CodePod},
	} {
		s := selecting(t)
		s.List, s.Others, s.Pods = []string{clustertest.Labelled("web-1", "u1", web, "")}, []string{"web-1"}, []string{tc.pod}
		c := client(t, s)
		if _, _, err := c.ListPods(context.Background()); err != nil {
			t.Fatal(err)
		}
		if _, err := c.Choose("web-1"); err != nil {
			t.Fatal(err)
		}
		if _, err := c.ReadPod(context.Background()); code(err) != tc.code || (tc.code == "") != (err == nil) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
