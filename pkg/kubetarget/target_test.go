package kubetarget_test

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"net"
	"reflect"
	"strings"
	"testing"

	. "github.com/openbastion/openbastion/pkg/kubetarget"
	"github.com/openbastion/openbastion/pkg/kubetarget/kubetest"
)

func valid(t *testing.T) Target {
	return Target{Authority: kubetest.New(t, true).PEM, ServerName: "K8s.Example", Namespace: "shop", Pod: "web-0", Container: "app"}
}

func TestNormalized(t *testing.T) {
	good := valid(t)
	got, err := good.Normalized()
	if err != nil {
		t.Fatal(err)
	}
	if got.ServerName != "k8s.example" || !reflect.DeepEqual(got.Command, []string{"/bin/sh"}) || got.NodeAccess {
		t.Fatalf("%+v", got)
	}
	if again, err := got.Normalized(); err != nil || !reflect.DeepEqual(again, got) {
		t.Fatalf("not stable: %v", err)
	}
	accept := func(name string, change func(*Target)) {
		t.Helper()
		target := good
		change(&target)
		if _, err := target.Normalized(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	accept("an IP address", func(t *Target) { t.ServerName = "fd00::1" })
	accept("a pod with dots", func(t *Target) { t.Pod = "web.0-a" })
	accept("arguments", func(t *Target) { t.Command = []string{"/bin/bash", "-l", ""} })
	accept("two authorities", func(target *Target) { target.Authority += "\n" + kubetest.New(t, true).PEM })

	leaf := kubetest.New(t, false).PEM
	key := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: []byte("secret")}))
	refuse := func(name string, change func(*Target)) {
		t.Helper()
		target := good
		change(&target)
		if _, err := target.Normalized(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	refuse("no authority", func(t *Target) { t.Authority = " \n" })
	refuse("a certificate that is no authority", func(t *Target) { t.Authority = leaf })
	refuse("a key after the authority", func(t *Target) { t.Authority += key })
	refuse("a key before the authority", func(t *Target) { t.Authority = key + t.Authority })
	refuse("a text before the authority", func(t *Target) { t.Authority = "token: abc\n" + t.Authority })
	refuse("nine authorities", func(t *Target) { t.Authority = strings.Repeat(t.Authority, 9) })
	refuse("too long an authority", func(t *Target) { t.Authority += strings.Repeat(" ", 64<<10) })
	for _, name := range []string{"", "*.example", "https://k8s", "k8s:6443", "k8s_1", "-a", strings.Repeat("a.", 130) + "a"} {
		refuse("server name "+name, func(t *Target) { t.ServerName = name })
	}
	for _, name := range []string{"", "Shop", "a.b", "a/b", "..", "a\n", strings.Repeat("a", 64)} {
		refuse("namespace "+name, func(t *Target) { t.Namespace = name })
		refuse("container "+name, func(t *Target) { t.Container = name })
	}
	for _, name := range []string{"", "Web", "web/exec", "../web", "web?x=1", "web..0", strings.Repeat("a", 254)} {
		refuse("pod "+name, func(t *Target) { t.Pod = name })
	}
	refuse("an empty shell", func(t *Target) { t.Command = []string{" "} })
	refuse("a control character", func(t *Target) { t.Command = []string{"sh", "a\x1b"} })
	refuse("not UTF-8", func(t *Target) { t.Command = []string{"\xff"} })
	refuse("too long a word", func(t *Target) { t.Command = []string{strings.Repeat("a", 257)} })
	refuse("too many words", func(t *Target) { t.Command = strings.Fields(strings.Repeat("a ", 17)) })
}

// ADR-0238 §8: a pod is named, or chosen among those that carry every label; never both, never neither.
func TestNormalized_APodByItsLabels(t *testing.T) {
	good := valid(t)
	good.Pod = ""
	good.PodSelector = " tier=front , app.kubernetes.io/name=Web_1.x"
	got, err := good.Normalized()
	if err != nil || got.PodSelector != "app.kubernetes.io/name=Web_1.x,tier=front" || got.Pod != "" {
		t.Fatalf("%q %v", got.PodSelector, err)
	}
	if again, err := got.Normalized(); err != nil || !reflect.DeepEqual(again, got) {
		t.Fatalf("not stable: %v", err)
	}
	for _, selector := range []string{"", " ", "app", "app=", "=web", "app!=web", "app==web", "app in (web)", "!app", "app=web,", "app=web,app=db", "app=web;x", "app=we b", "a/b/c=d", "/a=b", "UP/a=b", "app=-web",
		"app=" + strings.Repeat("a", 64), "a=1,b=1,c=1,d=1,e=1,f=1,g=1,h=1,i=1", "app=web&limit=1", "app=web\n"} {
		target := good
		target.PodSelector = selector
		if normal, err := target.Normalized(); selector != "app=web\n" && !errors.Is(err, ErrInvalid) || strings.ContainsAny(normal.PodSelector, "\n&") {
			t.Errorf("%q: %q %v", selector, normal.PodSelector, err)
		}
	}
	both := good
	both.Pod = "web-0"
	if _, err := both.Normalized(); !errors.Is(err, ErrInvalid) {
		t.Errorf("a name and labels: %v", err)
	}
	for _, c := range []struct {
		labels map[string]string
		want   bool
	}{
		{map[string]string{"app.kubernetes.io/name": "Web_1.x", "tier": "front", "more": "1"}, true},
		{map[string]string{"app.kubernetes.io/name": "Web_1.x"}, false},
		{map[string]string{"app.kubernetes.io/name": "Web_1.x", "tier": "back"}, false},
		{nil, false},
	} {
		if got.Selects(c.labels) != c.want {
			t.Errorf("%v: selected %t", c.labels, !c.want)
		}
	}
	if !valid(t).Selects(nil) || (Target{PodSelector: "bad"}).Selects(map[string]string{"bad": ""}) {
		t.Error("a named pod needs no label, and a selector that cannot be read selects nothing")
	}
}

func TestCheckToken(t *testing.T) {
	for _, good := range []string{"eyJhbGciOi.eyJpc3Mi.c2ln_x-y", "abcdefabcdefabcdef=="} {
		if err := CheckToken([]byte(good)); err != nil {
			t.Errorf("%s: %v", good, err)
		}
	}
	for _, bad := range []string{"", "short", "eyJhbGciOi.eyJpc3Mi.c2ln\n", "apiVersion: v1\nkind: Config", "-----BEGIN CERTIFICATE-----", "a token with spaces", strings.Repeat("a", 16<<10+1)} {
		if err := CheckToken([]byte(bad)); !errors.Is(err, ErrInvalidToken) || (len(bad) > 6 && strings.Contains(err.Error(), bad)) {
			t.Errorf("%.20q: %v", bad, err)
		}
	}
}

func TestTLS_OnlyThePinnedClusterIsRecognised(t *testing.T) {
	pinned, other := kubetest.New(t, true), kubetest.New(t, true)
	const server = x509.ExtKeyUsageServerAuth
	handshake := func(cert tls.Certificate, maxVersion uint16) error {
		t.Helper()
		target := valid(t)
		target.Authority, target.ServerName = pinned.PEM, "k8s.example"
		config, err := target.TLS()
		if err != nil {
			t.Fatal(err)
		}
		listener, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS10, MaxVersion: maxVersion})
		if err != nil {
			t.Fatal(err)
		}
		defer listener.Close()
		go func() {
			if c, err := listener.Accept(); err == nil {
				_ = c.(*tls.Conn).Handshake()
				_ = c.Close()
			}
		}()
		raw, err := net.Dial("tcp", listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		defer raw.Close()
		return tls.Client(raw, config).Handshake()
	}
	if err := handshake(pinned.Server(t, "k8s.example", server), 0); err != nil {
		t.Fatalf("the pinned cluster: %v", err)
	}
	if err := handshake(pinned.Server(t, "k8s.example", server), tls.VersionTLS12); err != nil {
		t.Fatalf("TLS 1.2: %v", err)
	}
	for name, refused := range map[string]func() error{
		"another authority": func() error { return handshake(other.Server(t, "k8s.example", server), 0) },
		"another name":      func() error { return handshake(pinned.Server(t, "other.example", server), 0) },
		"a client certificate": func() error {
			return handshake(pinned.Server(t, "k8s.example", x509.ExtKeyUsageClientAuth), 0)
		},
		"a certificate without usage": func() error { return handshake(pinned.Server(t, "k8s.example"), 0) },
		"TLS 1.1":                     func() error { return handshake(pinned.Server(t, "k8s.example", server), tls.VersionTLS11) },
	} {
		if refused() == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}
