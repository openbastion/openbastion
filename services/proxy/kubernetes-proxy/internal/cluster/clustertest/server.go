// Package clustertest is an API server that answers what a test decides, for the tests of this proxy.
package clustertest

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/coder/websocket"
	"github.com/openbastion/openbastion/pkg/kubetarget"
	"github.com/openbastion/openbastion/pkg/kubetarget/kubetest"
)

// Token is the one the cluster takes.
const Token = "eyJhbGciOi.eyJjYW5hcnk.Y2FuYXJ5LXRva2Vu"

// DefaultRights is what a token of the documented Role may do, as k3s v1.34 says it.
const DefaultRights = `{"kind":"SelfSubjectRulesReview","status":{"resourceRules":[
{"verbs":["create"],"apiGroups":["authorization.k8s.io"],"resources":["selfsubjectaccessreviews","selfsubjectrulesreviews"]},
{"verbs":["create"],"apiGroups":["authentication.k8s.io"],"resources":["selfsubjectreviews"]},
{"verbs":["create","get"],"apiGroups":[""],"resources":["pods/exec"],"resourceNames":["web-0"]},
{"verbs":["get"],"apiGroups":[""],"resources":["pods"],"resourceNames":["web-0"]}],
"nonResourceRules":[{"verbs":["get"],"nonResourceURLs":["/healthz","/livez","/readyz","/version","/version/"]},
{"verbs":["get"],"nonResourceURLs":["/api","/api/*","/apis","/apis/*","/healthz","/livez","/openapi","/openapi/*","/readyz","/version","/version/"]},
{"verbs":["get"],"nonResourceURLs":["/.well-known/openid-configuration","/.well-known/openid-configuration/","/openid/v1/jwks","/openid/v1/jwks/"]}],
"incomplete":false}}`

// Pod is a running pod whose spec has extra beside its containers, and its container more beside its name.
func Pod(uid, extra, more string) string {
	return fmt.Sprintf(`{"kind":"Pod","metadata":{"name":"web-0","namespace":"shop","uid":%q},"spec":{"serviceAccountName":"web"%s,"containers":[{"name":"app"%s},{"name":"side"}]},
"status":{"phase":"Running","containerStatuses":[{"name":"side","state":{"waiting":{}}},{"name":"app","state":{"running":{"startedAt":"2026-12-27T10:00:00Z"}}}]}}`, uid, extra, more)
}

// Server is the cluster. Its fields change what it answers; its zero values are a cluster in order.
type Server struct {
	*httptest.Server
	Target kubetarget.Target

	Rights string
	// Pods are the answers to the reads of the pod, in order; the last one goes on.
	Pods []string
	// List are the pods of the namespace, as Pod writes them; the answer keeps none back.
	List []string
	// Continue is what the list says of the pods it leaves out.
	Continue string
	// Before, when set, answers instead, if it returns true.
	Before func(w http.ResponseWriter, r *http.Request) bool
	// Exec serves the shell. Nil is a shell that echoes, ends on "exit\r", and on Ctrl-D.
	Exec func(ctx context.Context, conn *websocket.Conn)

	// Others are the names that are served as web-0 is: Pods say what they are.
	Others []string

	mu       sync.Mutex
	requests []string
	headers  []http.Header
	queries  []url.Values
	typed    strings.Builder
	reads    int
}

// New starts a cluster, that proves the name of its target.
func New(t testing.TB) *Server {
	t.Helper()
	authority := kubetest.New(t, true)
	s := &Server{Rights: DefaultRights, Pods: []string{Pod("uid-1", "", "")},
		Target: kubetarget.Target{Authority: authority.PEM, ServerName: "k8s.internal", Namespace: "shop", Pod: "web-0", Container: "app", Command: []string{"/bin/sh", "-i"}}}
	s.Server = httptest.NewUnstartedServer(http.HandlerFunc(s.serve))
	s.TLS = &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{authority.Server(t, "k8s.internal", x509.ExtKeyUsageServerAuth)}}
	s.Config.ErrorLog = log.New(io.Discard, "", 0)
	s.StartTLS()
	t.Cleanup(s.CloseClientConnections)
	return s
}

// Address is host:port.
func (s *Server) Address() string { return s.Listener.Addr().String() }

// Requests is what was asked, in order: method and path.
func (s *Server) Requests() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.requests)
}

// Headers and Queries are those of the requests.
func (s *Server) Headers() []http.Header {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.headers)
}

func (s *Server) Queries() []url.Values {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.queries)
}

// Typed is all the shell received on its input.
func (s *Server) Typed() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.typed.String()
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.requests = append(s.requests, r.Method+" "+r.URL.Path)
	s.headers = append(s.headers, r.Header.Clone())
	s.queries = append(s.queries, r.URL.Query())
	s.mu.Unlock()
	if s.Before != nil && s.Before(w, r) {
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+Token {
		http.Error(w, `{"kind":"Status"}`, http.StatusUnauthorized)
		return
	}
	path := r.URL.Path
	for _, name := range s.Others {
		path = strings.Replace(path, "/pods/"+name, "/pods/web-0", 1)
	}
	switch r.Method + " " + path {
	case "GET /api/v1/namespaces/shop/pods":
		_, _ = fmt.Fprintf(w, `{"kind":"PodList","metadata":{"continue":%q},"items":[%s]}`, s.Continue, strings.Join(s.List, ","))
	case "POST /apis/authorization.k8s.io/v1/selfsubjectrulesreviews":
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, s.Rights)
	case "GET /api/v1/namespaces/shop/pods/web-0":
		s.mu.Lock()
		pod := s.Pods[min(s.reads, len(s.Pods)-1)]
		s.reads++
		s.mu.Unlock()
		_, _ = io.WriteString(w, pod)
	case "GET /api/v1/namespaces/shop/pods/web-0/exec":
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"v5.channel.k8s.io"}})
		if err != nil {
			return
		}
		defer conn.CloseNow()
		conn.SetReadLimit(33 << 10) // a message holds little: the proxy cuts what it types
		if s.Exec != nil {
			s.Exec(r.Context(), conn)
			return
		}
		s.Echo(r.Context(), conn, true)
	default:
		http.Error(w, `{"kind":"Status"}`, http.StatusNotFound)
	}
}

// End says that the shell ended.
func End(ctx context.Context, conn *websocket.Conn) {
	_ = conn.Write(ctx, websocket.MessageBinary, []byte("\x03"+`{"metadata":{},"status":"Success"}`))
	_ = conn.Close(websocket.StatusNormalClosure, "")
}

// Input reads one message, keeps what it types, and returns it with its channel.
func (s *Server) Input(ctx context.Context, conn *websocket.Conn) (channel byte, data string, err error) {
	_, message, err := conn.Read(ctx)
	if err != nil {
		return 0, "", err
	}
	if message[0] == 0 {
		s.mu.Lock()
		s.typed.Write(message[1:])
		s.mu.Unlock()
	}
	return message[0], string(message[1:]), nil
}

// Echo is a shell. When it does not obey, Ctrl-C and Ctrl-D do nothing to it.
func (s *Server) Echo(ctx context.Context, conn *websocket.Conn, obeys bool) {
	_ = conn.Write(ctx, websocket.MessageBinary, []byte{1})
	_ = conn.Write(ctx, websocket.MessageBinary, []byte("\x01/ # "))
	for {
		channel, data, err := s.Input(ctx, conn)
		if err != nil {
			return
		}
		if channel != 0 {
			_ = conn.Write(ctx, websocket.MessageBinary, []byte("\x01<"+data+">"))
			continue
		}
		if strings.Contains(data, "exit\r") || obeys && strings.Contains(data, "\x04") {
			End(ctx, conn)
			return
		}
		if err := conn.Write(ctx, websocket.MessageBinary, append([]byte{1}, data...)); err != nil {
			return
		}
	}
}

// Labelled is a running pod of that name, with labels as JSON.
func Labelled(name, uid, labels, more string) string {
	pod := strings.Replace(Pod(uid, "", more), `"name":"web-0"`, fmt.Sprintf(`"name":%q,"labels":%s`, name, labels), 1)
	return strings.Replace(pod, `"kind":"Pod",`, "", 1) // as the items of a list are written
}

// Single is Labelled as the cluster answers it alone.
func Single(name, uid, labels string) string {
	return strings.Replace(Labelled(name, uid, labels, ""), "{", `{"kind":"Pod",`, 1)
}
