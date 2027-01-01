package targetdial

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func category(err error) string {
	var refused *RefusedError
	if errors.As(err, &refused) {
		return refused.Category
	}
	return ""
}

func mustPolicy(t *testing.T, allowed, denied string) Policy {
	t.Helper()
	p, err := ParsePolicy(allowed, denied)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// refusedIPv4 is one address, at least, of every IPv4 range refused, edges included.
var refusedIPv4 = map[string]string{
	"0.0.0.0": CategoryUnspecified, "0.255.255.255": CategoryUnspecified,
	"224.0.0.1": CategoryMulticast, "239.255.255.255": CategoryMulticast,
	"240.0.0.1": CategoryReserved, "255.255.255.255": CategoryReserved,
	"169.254.169.254": CategoryMetadata, "168.63.129.16": CategoryMetadata, "100.100.100.200": CategoryMetadata,
	"127.0.0.1": CategoryLoopback, "127.255.255.255": CategoryLoopback,
	"169.254.0.1": CategoryLinkLocal, "100.64.0.0": CategoryShared, "100.127.255.255": CategoryShared,
	"192.0.0.1": CategoryTest, "192.0.2.1": CategoryTest, "198.18.0.1": CategoryTest, "198.19.255.255": CategoryTest,
	"198.51.100.1": CategoryTest, "203.0.113.1": CategoryTest,
}

func TestCheck_TheDefaultRefusesEveryIPv4RangeInEveryFormThatCarriesIt(t *testing.T) {
	for raw, want := range refusedIPv4 {
		v4 := netip.MustParseAddr(raw).As4()
		forms := map[string]netip.Addr{"plain": netip.AddrFrom4(v4)}
		put := func(name, prefix string, at int) {
			b := netip.MustParseAddr(prefix).As16()
			copy(b[at:], v4[:])
			forms[name] = netip.AddrFrom16(b)
		}
		put("mapped", "::ffff:0:0", 12)
		put("NAT64", "64:ff9b::", 12)
		put("NAT64 local /96", "64:ff9b:1::", 12)
		put("NAT64 local /64", "64:ff9b:1::", 9)
		put("6to4", "2002::", 2)
		if raw != "0.0.0.0" { // "::" itself, below
			put("compatible", "::", 12)
		}
		for name, a := range forms {
			got := category(Policy{}.Check(a))
			if got == "" || (got != want && name != "NAT64 local /64") {
				t.Errorf("%s as %s (%s): category %q, want %q", raw, name, a, got, want)
			}
		}
	}
}

func TestCheck_IPv6AndWhatStaysAllowed(t *testing.T) {
	for raw, want := range map[string]string{
		"::": CategoryUnspecified, "::1": CategoryLoopback, "ff02::1": CategoryMulticast, "fe80::1": CategoryLinkLocal,
		"fe80::1%eth0": CategoryLinkLocal, "fd00:ec2::254": CategoryMetadata, "fd00:ec2::254%eth0": CategoryMetadata,
		"2001:db8::1": CategoryTest, "2001:10::1": CategoryTest, "2001:20::1": CategoryTest,
		// the /48 form of the local NAT64 range ends with zeros
		"64:ff9b:1:7f00:0:100::": CategoryUnspecified,
	} {
		if got := category(Policy{}.Check(netip.MustParseAddr(raw))); got != want {
			t.Errorf("%s: category %q, want %q", raw, got, want)
		}
	}
	// Targets live on private addresses; the neighbours of each refused range are not refused.
	for _, raw := range []string{"10.0.0.5", "172.16.0.2", "192.168.1.4", "fd12:3456::1", "fc00::1", "8.8.8.8", "2606:4700::1",
		"1.0.0.0", "126.255.255.255", "128.0.0.1", "100.63.255.255", "100.128.0.0", "169.253.255.255", "169.255.0.0",
		"223.255.255.255", "198.17.255.255", "198.20.0.0", "64:ff9b::a00:5", "2002:a00:5::1", "::ffff:10.0.0.5"} {
		if err := (Policy{}).Check(netip.MustParseAddr(raw)); err != nil {
			t.Errorf("%s refused: %v", raw, err)
		}
	}
	if category(Policy{}.Check(netip.Addr{})) != CategoryUnreadable {
		t.Error("the zero address is not refused")
	}
}

func TestCheck_AnExceptionOpensItsRangeAndNeverTheMetadataInsideIt(t *testing.T) {
	p := mustPolicy(t, "100.64.0.0/10, 169.254.0.0/16,127.0.0.0/8", "127.0.0.9/32,10.9.0.0/16")
	for _, raw := range []string{"100.64.0.1", "169.254.1.1", "127.0.0.1", "64:ff9b::7f00:1", "10.8.0.1"} {
		if err := p.Check(netip.MustParseAddr(raw)); err != nil {
			t.Errorf("%s refused: %v", raw, err)
		}
	}
	for raw, want := range map[string]string{
		"100.100.100.200": CategoryMetadata, "169.254.169.254": CategoryMetadata, "::ffff:169.254.169.254": CategoryMetadata,
		"127.0.0.9": CategoryDenied, // a denial wins over an exception
		"10.9.1.1":  CategoryDenied, "::ffff:10.9.1.1": CategoryDenied, "2002:a09:101::": CategoryDenied,
		"::1": CategoryLoopback, "192.0.2.1": CategoryTest, // not declared
	} {
		if got := category(p.Check(netip.MustParseAddr(raw))); got != want {
			t.Errorf("%s: category %q, want %q", raw, got, want)
		}
	}
	strict := p.WithoutExceptions()
	if category(strict.Check(netip.MustParseAddr("127.0.0.1"))) != CategoryLoopback || category(strict.Check(netip.MustParseAddr("10.9.1.1"))) != CategoryDenied {
		t.Error("WithoutExceptions keeps an exception or loses a denial")
	}
}

func TestParsePolicy_RefusesWhatItCannotReadExactly(t *testing.T) {
	tooMany := strings.TrimSuffix(strings.Repeat("10.0.0.0/8,", MaxPrefixes+1), ",")
	for _, bad := range []string{"10.0.0.1", "10.0.0.1/8", "10.0.0.0/33", "10.0.0.0/8,", ",", "localhost/8", "::ffff:10.0.0.0/104", "10.0.0.0/8;10.1.0.0/16", tooMany} {
		if _, err := ParsePolicy(bad, ""); err == nil {
			t.Errorf("TARGET_ALLOWED_CIDRS=%q accepted", bad)
		}
		if _, err := ParsePolicy("", bad); err == nil {
			t.Errorf("TARGET_DENIED_CIDRS=%q accepted", bad)
		}
	}
	for _, bad := range []string{"0.0.0.0/0", "::/0", "0.0.0.0/8", "224.0.0.0/4", "ff02::/16", "255.255.255.255/32", "169.254.169.254/32", "fd00:ec2::254/128"} {
		if _, err := ParsePolicy(bad, ""); err == nil {
			t.Errorf("exception %q accepted", bad)
		}
		if _, err := ParsePolicy("", bad); err != nil {
			t.Errorf("denial %q refused: %v", bad, err)
		}
	}
	p := mustPolicy(t, " ", strings.TrimSuffix(strings.Repeat("10.0.0.0/8,", MaxPrefixes), ","))
	if p.Allowed() != "none" || !strings.HasPrefix(p.Denied(), "10.0.0.0/8,10.0.0.0/8") {
		t.Errorf("allowed %q, denied %q", p.Allowed(), p.Denied())
	}
}

func TestRefusedError_DoesNotSayTheAddress(t *testing.T) {
	err := Policy{}.Check(netip.MustParseAddr("127.0.0.1"))
	if !errors.Is(err, ErrRefused) || strings.Contains(err.Error(), "127") {
		t.Fatalf("%v", err)
	}
}

// witness is a listener on the loopback that counts the connections it receives.
func witness(t *testing.T, address string) (port string, got *atomic.Int32) {
	t.Helper()
	ln, err := net.Listen("tcp", address)
	if err != nil {
		t.Skipf("no listener on %s: %v", address, err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	got = &atomic.Int32{}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			got.Add(1)
			_ = c.Close()
		}
	}()
	_, port, _ = net.SplitHostPort(ln.Addr().String())
	return port, got
}

// dns answers A queries for any name with what answer says, call after call; AAAA with nothing.
func dns(t *testing.T, answer func(call int) []string) *net.Resolver {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pc.Close() })
	go func() {
		buf, calls := make([]byte, 1500), 0
		for {
			n, from, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			end := 12
			for buf[end] != 0 {
				end += int(buf[end]) + 1
			}
			end += 5
			var ips []string
			if n >= end && binary.BigEndian.Uint16(buf[end-4:]) == 1 {
				ips = answer(calls)
				calls++
			}
			out := append([]byte(nil), buf[:end]...)
			out[2], out[3] = 0x81, 0x80
			binary.BigEndian.PutUint16(out[6:], uint16(len(ips)))
			binary.BigEndian.PutUint32(out[8:], 0)
			for _, ip := range ips {
				a := netip.MustParseAddr(ip).As4()
				out = append(out, 0xc0, 12, 0, 1, 0, 1, 0, 0, 0, 0, 0, 4)
				out = append(out, a[:]...)
			}
			_, _ = pc.WriteTo(out, from)
		}
	}()
	return &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "udp", pc.LocalAddr().String())
	}}
}

func TestDialer_ARefusedAddressReceivesNoConnection(t *testing.T) {
	port, got := witness(t, "127.0.0.1:0")
	to := func(ips ...string) *net.Resolver { return dns(t, func(int) []string { return ips }) }
	for name, c := range map[string]struct {
		host     string
		resolver *net.Resolver
	}{
		"literal":               {host: "127.0.0.1"},
		"mapped literal":        {host: "::ffff:127.0.0.1"},
		"name":                  {host: "db.internal.test.", resolver: to("127.0.0.1")},
		"name, a later address": {host: "db.internal.test.", resolver: to("169.254.169.254", "127.0.0.1")},
	} {
		conn, err := (&Dialer{Resolver: c.resolver, Timeout: 2 * time.Second}).DialContext(context.Background(), "tcp", net.JoinHostPort(c.host, port))
		if conn != nil || !errors.Is(err, ErrRefused) {
			t.Errorf("%s: conn=%v err=%v, want a refusal", name, conn, err)
		}
	}
	time.Sleep(50 * time.Millisecond)
	if n := got.Load(); n != 0 {
		t.Fatalf("the refused target received %d connection(s)", n)
	}
}

// The first refused address ends the attempt: the next one, though allowed, is not tried.
func TestDialer_ARefusalIsNotFollowedByTheNextAddress(t *testing.T) {
	port, got := witness(t, "127.0.0.1:0")
	d := &Dialer{Policy: mustPolicy(t, "127.0.0.1/32", ""), Timeout: 2 * time.Second,
		Resolver: dns(t, func(int) []string { return []string{"127.0.0.2", "127.0.0.1"} })}
	if _, err := d.DialContext(context.Background(), "tcp", "db.internal.test.:"+port); !errors.Is(err, ErrRefused) {
		t.Fatalf("err=%v, want a refusal", err)
	}
	time.Sleep(50 * time.Millisecond)
	if n := got.Load(); n != 0 {
		t.Fatalf("the next address received %d connection(s)", n)
	}
}

// A name that changes its answer is judged on the answer the connection uses.
func TestDialer_ANameThatChangesItsAnswerIsRefusedWhenItDoes(t *testing.T) {
	port, got := witness(t, "127.0.0.1:0")
	d := &Dialer{Policy: mustPolicy(t, "127.0.0.1/32", ""), Timeout: 2 * time.Second, Resolver: dns(t, func(call int) []string {
		if call == 0 {
			return []string{"127.0.0.1"}
		}
		return []string{"127.0.0.2"}
	})}
	conn, err := d.DialContext(context.Background(), "tcp", "db.internal.test.:"+port)
	if err != nil {
		t.Fatalf("first answer, allowed: %v", err)
	}
	_ = conn.Close()
	if _, err := d.DialContext(context.Background(), "tcp", "db.internal.test.:"+port); !errors.Is(err, ErrRefused) {
		t.Fatalf("second answer: err=%v, want a refusal", err)
	}
	time.Sleep(50 * time.Millisecond)
	if n := got.Load(); n != 1 {
		t.Fatalf("%d connections, want 1", n)
	}
}

func TestDialer_AFailureThatIsNotARefusalIsNotOne_AndTheTimeoutHolds(t *testing.T) {
	d := &Dialer{Policy: mustPolicy(t, "127.0.0.0/8", ""), Timeout: 2 * time.Second}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := ln.Addr().String()
	_ = ln.Close()
	if _, err := d.DialContext(context.Background(), "tcp", address); err == nil || errors.Is(err, ErrRefused) {
		t.Fatalf("closed port: %v", err)
	}
	slow := &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	start := time.Now()
	if _, err := (&Dialer{Timeout: 100 * time.Millisecond, Resolver: slow}).DialContext(context.Background(), "tcp", "db.internal.test.:22"); err == nil {
		t.Fatal("a resolver that never answers gave a connection")
	}
	if waited := time.Since(start); waited > 2*time.Second {
		t.Fatalf("waited %s", waited)
	}
}

// Permits only refuses more (ADR-0250): what the policy refuses stays refused, whatever it says, and no
// packet leaves for what it refuses.
func TestDialer_PermitsRefusesMoreAndNeverLess(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	reached := make(chan struct{}, 8)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			reached <- struct{}{}
			_ = c.Close()
		}
	}()
	open, err := ParsePolicy("127.0.0.0/8", "")
	if err != nil {
		t.Fatal(err)
	}
	refusal := &RefusedError{Category: "not_allowed_by_site"}
	for name, tc := range map[string]struct {
		policy  Policy
		permits error
		want    string
	}{"both": {open, nil, ""}, "the list alone refuses": {open, refusal, "not_allowed_by_site"}, "the policy alone refuses": {Policy{}, nil, "loopback"}} {
		var asked []string
		d := &Dialer{Policy: tc.policy, Permits: func(a netip.AddrPort) error { asked = append(asked, a.String()); return tc.permits }}
		conn, err := d.DialContext(context.Background(), "tcp", ln.Addr().String())
		if err == nil {
			_ = conn.Close()
			<-reached
		}
		var refused *RefusedError
		if errors.As(err, &refused); (tc.want == "") != (err == nil) || refused != nil && refused.Category != tc.want {
			t.Errorf("%s: %v", name, err)
		}
		if tc.want != "loopback" && (len(asked) != 1 || asked[0] != ln.Addr().String()) {
			t.Errorf("%s: asked of %v", name, asked)
		}
	}
	select {
	case <-reached:
		t.Error("a refused address was connected to")
	case <-time.After(50 * time.Millisecond):
	}
}
