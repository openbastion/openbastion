package infrastructure_test

// ADR-0046: a ticket is issued by one instance, in turn; a revocation is asked of all of them, and
// is one only if every one confirms.

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/cmdpolicy"
	"github.com/openbastion/openbastion/pkg/sshtunnel"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/infrastructure"
)

type fakeInstance struct {
	name                                 string
	mu                                   sync.Mutex
	establishes                          int
	revokes                              []string
	establishEr                          error
	revokeErr                            error
	injections                           int
	injectErr                            error
	browserSFTPPolicy                    domain.BrowserSFTPPolicy
	sshTunnelPolicy                      sshtunnel.Policy
	commandPolicy                        cmdpolicy.Policy
	sshTunnelAllowed                     bool
	sshTunnelActorID, sshTunnelAccountID string
	revokeDelay                          time.Duration
	shadowTicket                         string
	shadowExpires                        time.Time
	shadowEstablishErr                   error
	shadowRevokeErr                      error
	shadowRenewErr                       error
	shadowRevokes                        []string
	shadowRenews                         []string
	shadowEstablishes                    []string
	takeoverPrepares                     []string
	takeoverActivates                    []string
	takeoverRevokes                      []string
	takeoverPrepareErr                   error
	takeoverActivateErr                  error
	takeoverRevokeErr                    error
}

func (f *fakeInstance) EstablishSession(_ context.Context, sessionID, _, _, _, _ string, _ time.Duration, _ bool, _ domain.ClipboardRights, _ domain.ScreenChoice) (string, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.establishes++
	if f.establishEr != nil {
		return "", "", f.establishEr
	}
	return f.name + ":2222", "ticket-from-" + f.name, nil
}

func (f *fakeInstance) EstablishSessionWithBrowserSFTPPolicy(ctx context.Context, sessionID, protocol, targetHost, targetUser, scopeToken string, ttl time.Duration, breakGlass bool, clipboard domain.ClipboardRights, screen domain.ScreenChoice, policy domain.BrowserSFTPPolicy) (string, string, error) {
	f.browserSFTPPolicy = policy
	return f.EstablishSession(ctx, sessionID, protocol, targetHost, targetUser, scopeToken, ttl, breakGlass, clipboard, screen)
}
func (f *fakeInstance) EstablishSessionWithSSHTunnelPolicy(ctx context.Context, sessionID, protocol, targetHost, targetUser, scopeToken string, ttl time.Duration, breakGlass bool, clipboard domain.ClipboardRights, screen domain.ScreenChoice, browserSFTP domain.BrowserSFTPPolicy, actorID, accountID string, allowed bool, policy sshtunnel.Policy, commands cmdpolicy.Policy, site string) (string, string, error) {
	f.browserSFTPPolicy = browserSFTP
	f.sshTunnelPolicy, f.commandPolicy = policy, commands
	f.sshTunnelAllowed = allowed
	f.sshTunnelActorID, f.sshTunnelAccountID = actorID, accountID
	return f.EstablishSession(ctx, sessionID, protocol, targetHost, targetUser, scopeToken, ttl, breakGlass, clipboard, screen)
}

func (f *fakeInstance) InjectVaultSecret(_ context.Context, sessionID, accountID, scopeToken string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.injections++
	return f.injectErr
}

func (f *fakeInstance) EstablishShadowAttachment(_ context.Context, sessionID, requestID, leaseID string, ttl, leaseTTL time.Duration, observationExpiresAt time.Time) (string, time.Time, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.shadowEstablishes = append(f.shadowEstablishes, sessionID+":"+requestID)
	if f.shadowEstablishErr != nil {
		return "", time.Time{}, f.shadowEstablishErr
	}
	ticket := f.shadowTicket
	if ticket == "" {
		ticket = "shadow-ticket-" + f.name
	}
	expires := f.shadowExpires
	if expires.IsZero() {
		expires = time.Now().Add(ttl)
	}
	return ticket, expires, nil
}
func (f *fakeInstance) RenewShadowAttachment(_ context.Context, sessionID, requestID, leaseID string, _ time.Duration, _ time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.shadowRenews = append(f.shadowRenews, sessionID+":"+requestID+":"+leaseID)
	return f.shadowRenewErr
}
func (f *fakeInstance) RevokeShadowAttachment(_ context.Context, sessionID, requestID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.shadowRevokes = append(f.shadowRevokes, sessionID+":"+requestID)
	return f.shadowRevokeErr
}
func (f *fakeInstance) PrepareTakeover(_ context.Context, protocol, sessionID, requestID, adminID, requesterID, mode, leaseID string, ttl time.Duration, deadline time.Time) (string, string, time.Time, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.takeoverPrepares = append(f.takeoverPrepares, sessionID+":"+requestID+":"+protocol+":"+mode)
	if f.takeoverPrepareErr != nil {
		return "", "", time.Time{}, f.takeoverPrepareErr
	}
	return "takeover-ticket-" + f.name, "https://" + f.name + ":8090/internal/v1/takeover-screen", time.Now().Add(ttl), nil
}
func (f *fakeInstance) ActivateTakeover(_ context.Context, sessionID, requestID, leaseID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.takeoverActivates = append(f.takeoverActivates, sessionID+":"+requestID)
	return f.takeoverActivateErr
}
func (f *fakeInstance) RevokeTakeover(_ context.Context, protocol, sessionID, requestID, leaseID string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.takeoverRevokes = append(f.takeoverRevokes, sessionID+":"+requestID)
	if f.takeoverRevokeErr != nil {
		return false, f.takeoverRevokeErr
	}
	return true, nil
}

func (f *fakeInstance) ScreenEndpoint() string { return f.name + ":8090" }

func (f *fakeInstance) RevokeSession(_ context.Context, sessionID string, _ time.Duration) error {
	time.Sleep(f.revokeDelay)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.revokes = append(f.revokes, sessionID)
	return f.revokeErr
}

func pool(t *testing.T, fs ...*fakeInstance) *infrastructure.ProxyPool {
	t.Helper()
	var in []infrastructure.ProxyInstance
	for _, f := range fs {
		in = append(in, infrastructure.ProxyInstance{Name: "https://" + f.name + ":8085", Client: f})
	}
	p, err := infrastructure.NewProxyPool(in)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestProxyPool_ARevocationIsAskedOfEveryInstance(t *testing.T) {
	a, b, c := &fakeInstance{name: "a"}, &fakeInstance{name: "b"}, &fakeInstance{name: "c"}
	if err := pool(t, a, b, c).RevokeSession(context.Background(), "s1", time.Minute); err != nil {
		t.Fatal(err)
	}
	for _, f := range []*fakeInstance{a, b, c} {
		if len(f.revokes) != 1 || f.revokes[0] != "s1" {
			t.Fatalf("instance %s was asked %v, want [s1]", f.name, f.revokes)
		}
	}
}

func TestProxyPool_OneInstanceThatDoesNotConfirm_IsNoRevocation(t *testing.T) {
	// The attack this closes: two instances, the operator on the second; a revocation that
	// reached the first only would end a session that is still open.
	for _, failing := range []int{0, 1, 2} {
		fs := []*fakeInstance{{name: "a"}, {name: "b"}, {name: "c"}}
		fs[failing].revokeErr = errors.New("revoke-session: status 503")
		err := pool(t, fs...).RevokeSession(context.Background(), "s1", time.Minute)
		if err == nil {
			t.Fatalf("instance %d did not confirm, and the revocation was called done", failing)
		}
		if !strings.Contains(err.Error(), "1 of 3") || !strings.Contains(err.Error(), "https://"+fs[failing].name+":8085") {
			t.Fatalf("the error does not say which instance failed: %v", err)
		}
		for _, f := range fs {
			if len(f.revokes) != 1 {
				t.Fatalf("instance %s was asked %d times: every instance is asked even when one fails", f.name, len(f.revokes))
			}
		}
	}
}

func TestProxyPool_TheInstancesAreAskedAtOnce(t *testing.T) {
	slow := 200 * time.Millisecond
	fs := []*fakeInstance{{name: "a", revokeDelay: slow}, {name: "b", revokeDelay: slow}, {name: "c", revokeDelay: slow}}
	start := time.Now()
	if err := pool(t, fs...).RevokeSession(context.Background(), "s1", time.Minute); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d >= 2*slow {
		t.Fatalf("three instances of %s each took %s: they were asked one after the other", slow, d)
	}
}

func ownerIndex(sessionID string, names []string) int {
	chosen, highest := 0, uint64(0)
	for i, name := range names {
		sum := sha256.Sum256([]byte(sessionID + "\x00" + name))
		score := binary.BigEndian.Uint64(sum[:8])
		if i == 0 || score > highest {
			chosen, highest = i, score
		}
	}
	return chosen
}

func sessionForOwner(names []string, owner int) string {
	for i := 0; ; i++ {
		sessionID := fmt.Sprintf("session-%d", i)
		if ownerIndex(sessionID, names) == owner {
			return sessionID
		}
	}
}

func TestProxyPool_AssignsSessionsDeterministicallyAcrossBrokerReplicas(t *testing.T) {
	names := []string{"https://a:8085", "https://b:8085", "https://c:8085"}
	instancesA := []*fakeInstance{{name: "a"}, {name: "b"}, {name: "c"}}
	instancesB := []*fakeInstance{{name: "c"}, {name: "b"}, {name: "a"}}
	p1, p2 := pool(t, instancesA...), pool(t, instancesB...)
	counts := make([]int, len(names))
	for i := 0; i < 90; i++ {
		sessionID := fmt.Sprintf("session-%d", i)
		endpoint, _, err := p1.EstablishSession(context.Background(), sessionID, "ssh", "h", "u", "scope", time.Minute, false, domain.ClipboardRights{}, domain.ScreenChoice{})
		if err != nil {
			t.Fatal(err)
		}
		owner := ownerIndex(sessionID, names)
		want := strings.TrimSuffix(strings.TrimPrefix(names[owner], "https://"), ":8085") + ":2222"
		if endpoint != want {
			t.Fatalf("session %s endpoint=%s want deterministic owner %s", sessionID, endpoint, want)
		}
		counts[owner]++
		before := make([]int, len(instancesB))
		for j, in := range instancesB {
			before[j] = in.injections
		}
		if err := p2.InjectVaultSecret(context.Background(), sessionID, "account", "scope-inject"); err != nil {
			t.Fatal(err)
		}
		for j, in := range instancesB {
			wantCalls := before[j]
			if in.name == strings.TrimSuffix(strings.TrimPrefix(names[owner], "https://"), ":8085") {
				wantCalls++
			}
			if in.injections != wantCalls {
				t.Fatalf("replica B routed session %s to %s (%d calls), owner %s; want %d", sessionID, in.name, in.injections, strings.TrimSuffix(strings.TrimPrefix(names[owner], "https://"), ":8085"), wantCalls)
			}
		}
	}
	for i, count := range counts {
		if count == 0 {
			t.Fatalf("rendezvous hashing never selected %s", names[i])
		}
	}
}

func TestProxyPool_DoesNotFailOverToAnotherInstanceForAControlBoundSession(t *testing.T) {
	names := []string{"https://a:8085", "https://b:8085", "https://c:8085"}
	owner := ownerIndex(sessionForOwner(names, 0), names)
	if owner != 0 {
		t.Fatal("test helper failed to select instance a")
	}
	a, b, c := &fakeInstance{name: "a", establishEr: errors.New("dial tcp: refused")}, &fakeInstance{name: "b"}, &fakeInstance{name: "c"}
	sessionID := sessionForOwner(names, 0)
	if _, _, err := pool(t, a, b, c).EstablishSession(context.Background(), sessionID, "ssh", "h", "u", "scope", time.Minute, false, domain.ClipboardRights{}, domain.ScreenChoice{}); err == nil {
		t.Fatal("unavailable deterministic owner unexpectedly fell back")
	}
	if a.establishes != 1 || b.establishes != 0 || c.establishes != 0 {
		t.Fatalf("establish attempts a=%d b=%d c=%d", a.establishes, b.establishes, c.establishes)
	}
}

func TestProxyPool_ARefusalToRecordIsWhatTheCallerIsTold(t *testing.T) {
	rec := fmt.Errorf("%w: establish-session refused by the proxy", domain.ErrRecordingUnavailable)
	fs := []*fakeInstance{{name: "a", establishEr: rec}, {name: "b", establishEr: errors.New("dial tcp: refused")}}
	sessionID := sessionForOwner([]string{"https://a:8085", "https://b:8085"}, 0)
	_, _, err := pool(t, fs...).EstablishSession(context.Background(), sessionID, "ssh", "h", "u", "scope", time.Minute, false, domain.ClipboardRights{}, domain.ScreenChoice{})
	if !errors.Is(err, domain.ErrRecordingUnavailable) {
		t.Fatalf("err = %v, want the refusal to record (ADR-0008)", err)
	}
}

func TestProxyPool_HoldsOneToSixteenInstances(t *testing.T) {
	if _, err := infrastructure.NewProxyPool(nil); err == nil {
		t.Fatal("an empty pool was accepted")
	}
	in := make([]infrastructure.ProxyInstance, infrastructure.MaxProxyInstances+1)
	for i := range in {
		in[i] = infrastructure.ProxyInstance{Name: fmt.Sprint(i), Client: &fakeInstance{}}
	}
	if _, err := infrastructure.NewProxyPool(in); err == nil {
		t.Fatalf("%d instances were accepted", len(in))
	}
	if _, err := infrastructure.NewProxyPool(in[:infrastructure.MaxProxyInstances]); err != nil {
		t.Fatalf("%d instances: %v", infrastructure.MaxProxyInstances, err)
	}
}

func TestProxyPool_SecretInjectionUsesTheDeterministicSessionOwner(t *testing.T) {
	names := []string{"https://a:8085", "https://b:8085"}
	a, b := &fakeInstance{name: "a"}, &fakeInstance{name: "b"}
	sessionID := sessionForOwner(names, 1)
	p1 := pool(t, a, b)
	endpoint, _, err := p1.EstablishSession(context.Background(), sessionID, "ssh", "host:22", "root", "scope", time.Minute, false, domain.ClipboardRights{}, domain.ScreenChoice{})
	if err != nil || endpoint != "b:2222" {
		t.Fatalf("establish endpoint=%q err=%v", endpoint, err)
	}
	// A second Broker replica with the same pool configuration resolves the same owner.
	c, d := &fakeInstance{name: "b"}, &fakeInstance{name: "a"}
	if err := pool(t, c, d).InjectVaultSecret(context.Background(), sessionID, "account-1", "scope-inject"); err != nil {
		t.Fatal(err)
	}
	if c.injections != 1 || d.injections != 0 {
		t.Fatalf("injection routed to b=%d a=%d", c.injections, d.injections)
	}
}

func TestProxyPool_ControlEndpointIsTheSameDeterministicOwnerAsTheTicket(t *testing.T) {
	names := []string{"https://a:8085", "https://b:8085", "https://c:8085"}
	first := pool(t, &fakeInstance{name: "a"}, &fakeInstance{name: "b"}, &fakeInstance{name: "c"})
	second := pool(t, &fakeInstance{name: "c"}, &fakeInstance{name: "a"}, &fakeInstance{name: "b"})
	for i := 0; i < 60; i++ {
		sessionID := fmt.Sprintf("terminal-session-%d", i)
		owner := ownerIndex(sessionID, names)
		want := strings.TrimPrefix(names[owner], "https://")
		got, err := first.ControlEndpoint(sessionID)
		if err != nil || got != want {
			t.Fatalf("first owner=%q want=%q err=%v", got, want, err)
		}
		got, err = second.ControlEndpoint(sessionID)
		if err != nil || got != want {
			t.Fatalf("second owner=%q want=%q err=%v", got, want, err)
		}
	}
}

func TestProxyPool_ControlEndpointRejectsNonURLInstanceName(t *testing.T) {
	p, err := infrastructure.NewProxyPool([]infrastructure.ProxyInstance{{Name: "ssh-proxy:8085", Client: &fakeInstance{name: "ssh"}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.ControlEndpoint("session"); err == nil {
		t.Fatal("a host:port without a configured scheme was accepted as an internal control endpoint")
	}
}

func TestProxyPoolPropagatesBrowserSFTPPolicyToItsSelectedInstance(t *testing.T) {
	f := &fakeInstance{name: "proxy-one"}
	p := pool(t, f)
	want := domain.BrowserSFTPPolicy{UploadEnabled: true, DownloadEnabled: false}
	if _, _, err := p.EstablishSessionWithBrowserSFTPPolicy(context.Background(), "session-sftp", "ssh", "h", "u", "scope", time.Minute, false, domain.ClipboardRights{}, domain.ScreenChoice{}, want); err != nil {
		t.Fatal(err)
	}
	if f.browserSFTPPolicy != want || f.establishes != 1 {
		t.Fatalf("policy=%+v establishes=%d", f.browserSFTPPolicy, f.establishes)
	}
}

func TestProxyPool_SSHTunnelPolicyIsSentOnlyToDeterministicOwner(t *testing.T) {
	a, b := &fakeInstance{name: "a"}, &fakeInstance{name: "b"}
	names := []string{"https://a:8085", "https://b:8085"}
	sessionID := sessionForOwner(names, 1)
	p := pool(t, a, b)
	if !p.SupportsSSHTunnelPolicy(sessionID) {
		t.Fatal("selected SSH proxy does not advertise tunnel policy support")
	}
	policy := sshtunnel.Policy{Destinations: []sshtunnel.Destination{{Host: "db.internal", Port: 5432}}}
	endpoint, ticket, err := p.EstablishSessionWithSSHTunnelPolicy(context.Background(), sessionID, "ssh", "target:22", "root", "scope", time.Minute, false, domain.ClipboardRights{}, domain.ScreenChoice{}, domain.BrowserSFTPPolicy{}, "operator-1", "account-1", true, policy, cmdpolicy.Policy{Otherwise: cmdpolicy.Deny}, "")
	if err != nil || endpoint != "b:2222" || ticket != "ticket-from-b" {
		t.Fatalf("endpoint=%q ticket=%q err=%v", endpoint, ticket, err)
	}
	if a.establishes != 0 || b.establishes != 1 || !b.sshTunnelAllowed || b.sshTunnelActorID != "operator-1" || b.sshTunnelAccountID != "account-1" || len(b.sshTunnelPolicy.Destinations) != 1 || b.commandPolicy.Otherwise != cmdpolicy.Deny {
		t.Fatalf("policy was not bound to the deterministic owner: a=%+v b=%+v", a, b)
	}
}

func TestProxyPool_ShadowAttachAndRevokeUseSameDeterministicOwnerAcrossBrokerReplicas(t *testing.T) {
	a1, b1 := &fakeInstance{name: "a"}, &fakeInstance{name: "b"}
	b2, a2 := &fakeInstance{name: "b"}, &fakeInstance{name: "a"}
	brokerA, brokerB := pool(t, a1, b1), pool(t, b2, a2)
	sessionID := "shadow-affinity-session"
	ticket, endpoint, _, err := brokerA.EstablishShadowAttachment(context.Background(), sessionID, "request-1", "lease_"+strings.Repeat("a", 64), 30*time.Second, 15*time.Second, time.Now().Add(time.Minute))
	if err != nil || (ticket != "shadow-ticket-a" && ticket != "shadow-ticket-b") || endpoint == "" {
		t.Fatalf("ticket=%q err=%v", ticket, err)
	}
	leaseID := "lease_" + strings.Repeat("a", 64)
	if err := brokerA.RenewShadowAttachment(context.Background(), sessionID, "request-1", leaseID, 15*time.Second, time.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := brokerB.RenewShadowAttachment(context.Background(), sessionID, "request-1", leaseID, 15*time.Second, time.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := brokerB.RevokeShadowAttachment(context.Background(), sessionID, "request-1"); err != nil {
		t.Fatal(err)
	}
	ownerA, otherA, ownerB, otherB := a1, b1, a2, b2
	if ticket == "shadow-ticket-b" {
		ownerA, otherA, ownerB, otherB = b1, a1, b2, a2
	}
	if len(ownerA.shadowEstablishes) != 1 || len(ownerA.shadowRenews) != 1 || len(ownerA.shadowRevokes) != 0 || len(otherA.shadowEstablishes) != 0 ||
		len(ownerB.shadowEstablishes) != 0 || len(ownerB.shadowRenews) != 1 || len(ownerB.shadowRevokes) != 1 || len(otherB.shadowEstablishes) != 0 || len(otherB.shadowRenews) != 0 || len(otherB.shadowRevokes) != 0 {
		t.Fatalf("broker replicas did not preserve proxy affinity: A owner=%+v other=%+v; B owner=%+v other=%+v", ownerA, otherA, ownerB, otherB)
	}
}

func TestProxyPool_ShadowAttachmentFailsClosedOnDeterministicOwnerPartitionAcrossBrokerReplicas(t *testing.T) {
	names := []string{"https://a:8090", "https://b:8090"}
	sessionID := sessionForOwner(names, 0)
	if got := ownerIndex(sessionID, names); got != 0 {
		t.Fatalf("test fixture selected proxy %d, want proxy a", got)
	}

	// Each Broker replica has its own HTTP clients, but the same stable pool membership.
	// A failed owner must not cause either operation to drift to the healthy non-owner.
	aBrokerA := &fakeInstance{name: "a", shadowEstablishErr: errors.New("proxy a partition")}
	bBrokerA := &fakeInstance{name: "b"}
	aBrokerB := &fakeInstance{name: "a", shadowRevokeErr: errors.New("proxy a partition"), shadowRenewErr: errors.New("proxy a partition")}
	bBrokerB := &fakeInstance{name: "b"}
	brokerA := pool(t, aBrokerA, bBrokerA)
	brokerB := pool(t, bBrokerB, aBrokerB) // deliberately reversed configuration order

	if ticket, endpoint, _, err := brokerA.EstablishShadowAttachment(context.Background(), sessionID, "request-ha", "lease_"+strings.Repeat("b", 64), 30*time.Second, 15*time.Second, time.Now().Add(time.Minute)); err == nil || ticket != "" || endpoint != "" {
		t.Fatalf("partitioned owner established Shadow attachment: ticket=%q endpoint=%q err=%v", ticket, endpoint, err)
	}
	if len(aBrokerA.shadowEstablishes) != 1 || len(bBrokerA.shadowEstablishes) != 0 {
		t.Fatalf("establishment drifted from the deterministic owner: owner=%v non-owner=%v", aBrokerA.shadowEstablishes, bBrokerA.shadowEstablishes)
	}

	if err := brokerB.RenewShadowAttachment(context.Background(), sessionID, "request-ha", "lease_"+strings.Repeat("b", 64), 15*time.Second, time.Now().Add(time.Minute)); err == nil {
		t.Fatal("Broker replica B reported Shadow renewal successful while the deterministic owner was partitioned")
	}
	if len(aBrokerB.shadowRenews) != 1 || len(bBrokerB.shadowRenews) != 0 {
		t.Fatalf("renewal drifted from the deterministic owner: owner=%v non-owner=%v", aBrokerB.shadowRenews, bBrokerB.shadowRenews)
	}
	if err := brokerB.RevokeShadowAttachment(context.Background(), sessionID, "request-ha"); err == nil {
		t.Fatal("Broker replica B reported Shadow revocation successful while the deterministic owner was partitioned")
	}
	if len(aBrokerB.shadowRevokes) != 1 || len(bBrokerB.shadowRevokes) != 0 {
		t.Fatalf("revocation drifted from the deterministic owner: owner=%v non-owner=%v", aBrokerB.shadowRevokes, bBrokerB.shadowRevokes)
	}
}

func TestProxyPool_TakeoverUsesSameDeterministicOwnerAcrossBrokerReplicas(t *testing.T) {
	a1, b1 := &fakeInstance{name: "a"}, &fakeInstance{name: "b"}
	b2, a2 := &fakeInstance{name: "b"}, &fakeInstance{name: "a"}
	brokerA, brokerB := pool(t, a1, b1), pool(t, b2, a2)
	sessionID := sessionForOwner([]string{"https://a:8085", "https://b:8085"}, 1)
	ticket, endpoint, _, err := brokerA.PrepareTakeover(context.Background(), "rdp", sessionID, "tak-1", "admin-1", "requester-1", "exclusive", "lease-1", 15*time.Second, time.Now().Add(time.Minute))
	if err != nil || ticket == "" || endpoint == "" {
		t.Fatalf("ticket=%q endpoint=%q err=%v", ticket, endpoint, err)
	}
	if err := brokerA.ActivateTakeover(context.Background(), sessionID, "tak-1", "lease-1"); err != nil {
		t.Fatal(err)
	}
	confirmed, err := brokerB.RevokeTakeover(context.Background(), "rdp", sessionID, "tak-1", "lease-1")
	if err != nil || !confirmed {
		t.Fatalf("confirmed=%v err=%v", confirmed, err)
	}
	if len(b1.takeoverPrepares) != 1 || len(b1.takeoverActivates) != 1 || len(b1.takeoverRevokes) != 0 || len(a1.takeoverPrepares) != 0 || len(a1.takeoverActivates) != 0 || len(a1.takeoverRevokes) != 0 ||
		len(b2.takeoverPrepares) != 0 || len(b2.takeoverActivates) != 0 || len(b2.takeoverRevokes) != 1 || len(a2.takeoverPrepares) != 0 || len(a2.takeoverActivates) != 0 || len(a2.takeoverRevokes) != 0 {
		t.Fatalf("takeover proxy affinity lost: A=(%+v,%+v) B=(%+v,%+v)", a1, b1, a2, b2)
	}
}
