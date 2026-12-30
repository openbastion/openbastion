package infrastructure

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/openbastion/openbastion/pkg/workbench"
)

const (
	screenAttachRedisVersion = "screen-attach-registry-v1"
	// screenPlaceLease is how long a place stays taken when its Gateway says nothing more: a Gateway
	// that is killed gives its places back after it.
	screenPlaceLease = 30 * time.Second
	// ScreenPlaceRenewal is how often a relay renews its place.
	ScreenPlaceRenewal = screenPlaceLease / 3
)

// ScreenAttachRedisStore is the registry several Gateways share (ADR-0241 §16). Redis holds digests
// of the cookies, of the tickets and of the users; what the Gateway must read back — the proxy's
// ticket and address, the cookie to give again — is sealed with AES-256-GCM. One hash per session
// holds everything about it, so each operation is one atomic script:
//
//	c:<user>    expiry|cookie digest|sealed cookie     the cookie of a user
//	p:<attach>  expiry|user|sealed connection          a connection waiting for its ticket
//	t:<ticket>  expiry|user|attach|sealed connection   a ticket waiting for its WebSocket
//	a:<attach>  expiry|                                a place taken, renewed by its relay
type ScreenAttachRedisStore struct {
	client    *redis.Client
	namespace string
	places    int
	aead      cipher.AEAD
}

var _ ScreenAttachStore = (*ScreenAttachRedisStore)(nil)

// NewScreenAttachRedisStores returns the shared registries of the screens and of the workbenches, on
// a client NewSSHTerminalRedisClient has verified.
func NewScreenAttachRedisStores(client *redis.Client, cfg SSHTerminalRedisConfig) (screens, workbenches *ScreenAttachRedisStore, err error) {
	if client == nil || !validRedisMutualTLS(client.Options().TLSConfig) {
		return nil, nil, errors.New("screen attach Redis store requires a verified mutual TLS client")
	}
	if screens, err = newScreenAttachRedisStore(client, cfg, "screen", 1); err != nil {
		return nil, nil, err
	}
	workbenches, err = newScreenAttachRedisStore(client, cfg, "workbench", workbench.MaxConnectionsPerSession)
	return screens, workbenches, err
}

func newScreenAttachRedisStore(client *redis.Client, cfg SSHTerminalRedisConfig, kind string, places int) (*ScreenAttachRedisStore, error) {
	if !validSSHTerminalRedisNamespace(cfg.Namespace) || cfg.EncryptionKey == [32]byte{} {
		return nil, errors.New("screen attach Redis store requires a namespace and an AES-256 key")
	}
	block, err := aes.NewCipher(cfg.EncryptionKey[:])
	if err != nil {
		return nil, errors.New("screen attach Redis store encryption is unavailable")
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, errors.New("screen attach Redis store encryption is unavailable")
	}
	return &ScreenAttachRedisStore{client: client, namespace: cfg.Namespace + ":" + kind, places: places, aead: aead}, nil
}

// The prelude drops what has expired and counts what is left; the epilogue gives the hash the
// lifetime of its last entry. Places are leases on Redis's own clock: the Gateways' may differ.
const screenAttachPrelude = `
local key, now = KEYS[1], tonumber(ARGV[1])
local t = redis.call('TIME')
local clock = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
local entries, waiting, taken = {}, 0, 0
local all = redis.call('HGETALL', key)
for i = 1, #all, 2 do
  local kind, expiry = string.sub(all[i], 1, 2), tonumber(string.match(all[i + 1], '^(%d+)|'))
  if not expiry or expiry <= (kind == 'a:' and clock or now) then
    redis.call('HDEL', key, all[i])
  else
    entries[all[i]] = all[i + 1]
    if kind == 'a:' then taken = taken + 1 elseif kind ~= 'c:' then waiting = waiting + 1 end
  end
end
local function put(field, value) entries[field] = value; redis.call('HSET', key, field, value) end
local function drop(field) entries[field] = nil; redis.call('HDEL', key, field) end
local function holder(cookie)
  for field, value in pairs(entries) do
    if string.sub(field, 1, 2) == 'c:' and string.match(value, '^%d+|([^|]*)|') == cookie then return string.sub(field, 3) end
  end
end
local function finish(answer)
  local last = 0
  for _, value in pairs(entries) do last = math.max(last, tonumber(string.match(value, '^(%d+)|'))) end
  if last > 0 then redis.call('PEXPIREAT', key, last) end
  return answer
end
`

func screenAttachScript(body string) *redis.Script {
	return redis.NewScript(screenAttachPrelude + body)
}

var (
	// ARGV: now, user, expiry, cookie digest, sealed cookie.
	screenCookieScript = screenAttachScript(`
local field, expiry = 'c:' .. ARGV[2], tonumber(ARGV[3])
local cookie, sealed = ARGV[4], ARGV[5]
if entries[field] then
  local old, c, s = string.match(entries[field], '^(%d+)|([^|]*)|(.*)$')
  expiry, cookie, sealed = math.max(expiry, tonumber(old)), c, s
end
put(field, string.format('%d', expiry) .. '|' .. cookie .. '|' .. sealed)
return finish({string.format('%d', expiry), sealed})`)
	// ARGV: now, cookie digest.
	screenHoldsScript = screenAttachScript(`return finish(holder(ARGV[2]) and 1 or 0)`)
	// ARGV: now, attach, user, expiry, sealed connection, places.
	screenRegisterScript = screenAttachScript(`
local places = tonumber(ARGV[6])
if places == 1 then
  for field in pairs(entries) do
    local kind = string.sub(field, 1, 2)
    if kind == 'p:' or kind == 't:' then drop(field) end
  end
  waiting = 0
end
if taken + waiting >= places then return finish(0) end
put('p:' .. ARGV[2], ARGV[4] .. '|' .. ARGV[3] .. '|' .. ARGV[5])
return finish(1)`)
	// ARGV: now, cookie digest, user, attach, ticket digest.
	screenIssueScript = screenAttachScript(`
local entry = entries['p:' .. ARGV[4]]
if holder(ARGV[2]) ~= ARGV[3] or not entry then return finish({}) end
local expiry, user, sealed = string.match(entry, '^(%d+)|([^|]*)|(.*)$')
if user ~= ARGV[3] then return finish({}) end
drop('p:' .. ARGV[4])
put('t:' .. ARGV[5], expiry .. '|' .. user .. '|' .. ARGV[4] .. '|' .. sealed)
return finish({sealed})`)
	// ARGV: now, cookie digest, ticket digest, places, lease.
	screenConsumeScript = screenAttachScript(`
local entry, owner = entries['t:' .. ARGV[3]], holder(ARGV[2])
if not entry or not owner then return finish({}) end
local user, attach, sealed = string.match(entry, '^%d+|([^|]*)|([^|]*)|(.*)$')
if user ~= owner then return finish({}) end
drop('t:' .. ARGV[3])
if taken >= tonumber(ARGV[4]) then return finish({}) end
put('a:' .. attach, string.format('%d', clock + tonumber(ARGV[5])) .. '|')
return finish({attach, sealed})`)
	// ARGV: now, attach, places, lease. A place lost with Redis's memory is taken again if one is free.
	screenKeepScript = screenAttachScript(`
if not entries['a:' .. ARGV[2]] and taken >= tonumber(ARGV[3]) then return finish(0) end
put('a:' .. ARGV[2], string.format('%d', clock + tonumber(ARGV[4])) .. '|')
return finish(1)`)
	// ARGV: now, attach.
	screenReleaseScript = screenAttachScript(`drop('a:' .. ARGV[2]); return finish(1)`)
	// ARGV: now. The places stay taken until their streams end: the proxy closes them.
	screenRevokeScript = screenAttachScript(`
for field in pairs(entries) do if string.sub(field, 1, 2) ~= 'a:' then drop(field) end end
return finish(1)`)
	// ARGV: how many a minute.
	screenUpgradeScript = redis.NewScript(`
local n = redis.call('INCR', KEYS[1])
if n == 1 then redis.call('PEXPIRE', KEYS[1], 60000) end
return n <= tonumber(ARGV[1]) and 1 or 0`)
)

func (s *ScreenAttachRedisStore) run(ctx context.Context, script *redis.Script, sessionID string, now time.Time, args ...any) *redis.Cmd {
	key := s.namespace + ":{" + shadowRedisDigest(sessionID) + "}"
	return script.Run(ctx, s.client, []string{key}, append([]any{now.UnixMilli()}, args...)...)
}

// accepted reads a script that answers 1 or 0. Redis's own words stay out of the error.
func accepted(cmd *redis.Cmd) error {
	switch n, err := cmd.Int64(); {
	case err != nil:
		return ErrAttachStoreUnavailable
	case n != 1:
		return ErrScreenAttachInvalid
	}
	return nil
}

func (s *ScreenAttachRedisStore) seal(plain []byte, context string) (string, error) {
	nonce := make([]byte, s.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", errors.New("screen attach encryption failed")
	}
	return base64.RawStdEncoding.EncodeToString(s.aead.Seal(nonce, nonce, plain, []byte(context))), nil
}

func (s *ScreenAttachRedisStore) open(sealed, context string) ([]byte, error) {
	data, err := base64.RawStdEncoding.DecodeString(sealed)
	if err != nil || len(data) < s.aead.NonceSize() {
		return nil, ErrScreenAttachInvalid
	}
	plain, err := s.aead.Open(nil, data[:s.aead.NonceSize()], data[s.aead.NonceSize():], []byte(context))
	if err != nil {
		return nil, ErrScreenAttachInvalid
	}
	return plain, nil
}

// What is sealed names what it is for: moved to another session, user, connection or registry, it
// does not open.
func (s *ScreenAttachRedisStore) cookieContext(sessionID, userID string) string {
	return s.namespace + "|cookie|" + shadowRedisDigest(sessionID) + "|" + shadowRedisDigest(userID)
}

func (s *ScreenAttachRedisStore) attachContext(sessionID, attachID string) string {
	return s.namespace + "|attach|" + shadowRedisDigest(sessionID) + "|" + attachID
}

func (s *ScreenAttachRedisStore) openAttach(sealed, sessionID, attachID string) (ScreenAttach, error) {
	var a ScreenAttach
	plain, err := s.open(sealed, s.attachContext(sessionID, attachID))
	if err != nil || json.Unmarshal(plain, &a) != nil {
		return ScreenAttach{}, ErrScreenAttachInvalid
	}
	return a, nil
}

// Verify checks, before the Gateway serves, that Redis answers, lets this identity run the scripts,
// and holds entries of this version only.
func (s *ScreenAttachRedisStore) Verify(ctx context.Context) error {
	const src = `local v = redis.call('GET', KEYS[1]); if v and v ~= ARGV[1] then return 0 end; redis.call('SET', KEYS[1], ARGV[1]); return 1`
	if v, err := s.client.Eval(ctx, src, []string{s.namespace + ":version"}, screenAttachRedisVersion).Int64(); err != nil || v != 1 {
		return errors.New("screen attach Redis script compatibility preflight failed")
	}
	const probe = "preflight"
	attachID, err := s.Register(ctx, ScreenAttach{SessionID: probe, UserID: probe, Protocol: probe, Endpoint: probe, Ticket: probe, ExpiresAt: time.Now().Add(time.Second)})
	if err != nil && !errors.Is(err, ErrScreenAttachInvalid) { // several Gateways may start at once
		return err
	}
	if err := s.Release(ctx, probe, attachID); err != nil {
		return err
	}
	if _, err := s.AllowUpgrade(ctx, probe, time.Now()); err != nil {
		return err
	}
	return s.RevokeSession(ctx, probe)
}

func (s *ScreenAttachRedisStore) EnsureSessionCookie(ctx context.Context, sessionID, userID string, expires time.Time) (string, time.Time, error) {
	now := time.Now()
	if sessionID == "" || userID == "" || !expires.After(now) {
		return "", time.Time{}, ErrScreenAttachInvalid
	}
	fresh, err := opaqueScreenToken()
	if err != nil {
		return "", time.Time{}, err
	}
	sealed, err := s.seal([]byte(fresh), s.cookieContext(sessionID, userID))
	if err != nil {
		return "", time.Time{}, err
	}
	answer, err := s.run(ctx, screenCookieScript, sessionID, now, shadowRedisDigest(userID), expires.UnixMilli(), shadowRedisDigest(fresh), sealed).StringSlice()
	if err != nil || len(answer) != 2 {
		return "", time.Time{}, ErrAttachStoreUnavailable
	}
	cookie, err := s.open(answer[1], s.cookieContext(sessionID, userID))
	if err != nil {
		return "", time.Time{}, err
	}
	var until int64
	if _, err := fmt.Sscan(answer[0], &until); err != nil {
		return "", time.Time{}, ErrAttachStoreUnavailable
	}
	return string(cookie), time.UnixMilli(until), nil
}

func (s *ScreenAttachRedisStore) HoldsCookie(ctx context.Context, cookie, sessionID string, now time.Time) (bool, error) {
	if cookie == "" || sessionID == "" {
		return false, nil
	}
	err := accepted(s.run(ctx, screenHoldsScript, sessionID, now, shadowRedisDigest(cookie)))
	if errors.Is(err, ErrScreenAttachInvalid) {
		return false, nil
	}
	return err == nil, err
}

func (s *ScreenAttachRedisStore) Register(ctx context.Context, a ScreenAttach) (string, error) {
	now := time.Now()
	if a.SessionID == "" || a.UserID == "" || a.Protocol == "" || a.Endpoint == "" || a.Ticket == "" || !a.ExpiresAt.After(now) {
		return "", ErrScreenAttachInvalid
	}
	id, err := opaqueScreenToken()
	if err != nil {
		return "", err
	}
	a.AttachID = id
	plain, err := json.Marshal(a)
	if err != nil {
		return "", errors.New("screen attach encoding failed")
	}
	sealed, err := s.seal(plain, s.attachContext(a.SessionID, id))
	if err != nil {
		return "", err
	}
	if err := accepted(s.run(ctx, screenRegisterScript, a.SessionID, now, id, shadowRedisDigest(a.UserID), a.ExpiresAt.UnixMilli(), sealed, s.places)); err != nil {
		return "", err
	}
	return id, nil
}

func (s *ScreenAttachRedisStore) IssueAttachTicket(ctx context.Context, cookie, sessionID, userID, attachID string, now time.Time) (string, ScreenAttach, error) {
	if cookie == "" || sessionID == "" || userID == "" || attachID == "" {
		return "", ScreenAttach{}, ErrScreenAttachInvalid
	}
	ticket, err := opaqueScreenToken()
	if err != nil {
		return "", ScreenAttach{}, err
	}
	answer, err := s.run(ctx, screenIssueScript, sessionID, now, shadowRedisDigest(cookie), shadowRedisDigest(userID), attachID, shadowRedisDigest(ticket)).StringSlice()
	if err != nil {
		return "", ScreenAttach{}, ErrAttachStoreUnavailable
	}
	if len(answer) != 1 {
		return "", ScreenAttach{}, ErrScreenAttachInvalid
	}
	a, err := s.openAttach(answer[0], sessionID, attachID)
	if err != nil {
		return "", ScreenAttach{}, err
	}
	return ticket, a, nil
}

func (s *ScreenAttachRedisStore) Consume(ctx context.Context, cookie, ticket, sessionID string, now time.Time) (ScreenAttach, error) {
	if cookie == "" || ticket == "" || sessionID == "" {
		return ScreenAttach{}, ErrScreenAttachInvalid
	}
	answer, err := s.run(ctx, screenConsumeScript, sessionID, now, shadowRedisDigest(cookie), shadowRedisDigest(ticket), s.places, screenPlaceLease.Milliseconds()).StringSlice()
	if err != nil {
		return ScreenAttach{}, ErrAttachStoreUnavailable
	}
	if len(answer) != 2 {
		return ScreenAttach{}, ErrScreenAttachInvalid
	}
	return s.openAttach(answer[1], sessionID, answer[0])
}

func (s *ScreenAttachRedisStore) Keep(ctx context.Context, sessionID, attachID string) error {
	return accepted(s.run(ctx, screenKeepScript, sessionID, time.Now(), attachID, s.places, screenPlaceLease.Milliseconds()))
}

func (s *ScreenAttachRedisStore) Release(ctx context.Context, sessionID, attachID string) error {
	return accepted(s.run(ctx, screenReleaseScript, sessionID, time.Now(), attachID))
}

func (s *ScreenAttachRedisStore) RevokeSession(ctx context.Context, sessionID string) error {
	return accepted(s.run(ctx, screenRevokeScript, sessionID, time.Now()))
}

func (s *ScreenAttachRedisStore) AllowUpgrade(ctx context.Context, userID string, _ time.Time) (bool, error) {
	if userID == "" {
		return false, nil
	}
	err := accepted(screenUpgradeScript.Run(ctx, s.client, []string{s.namespace + ":upgrade:" + shadowRedisDigest(userID)}, screenUpgradesPerMinute))
	if errors.Is(err, ErrScreenAttachInvalid) {
		return false, nil
	}
	return err == nil, err
}

// screenAttachRedisNeighbours are the prefixes of the other registries: a stolen identity or key of
// one must not open this one.
var screenAttachRedisNeighbours = []string{"SSH_TERMINAL_REDIS_", "SHADOW_ATTACH_REDIS_", "TAKEOVER_ATTACH_REDIS_"}

// LoadScreenAttachRedisConfig reads SCREEN_ATTACH_REDIS_*, with the rules of the SSH terminal's.
func LoadScreenAttachRedisConfig(lookup func(string) string) (SSHTerminalRedisConfig, error) {
	const prefix = "SCREEN_ATTACH_REDIS_"
	cfg, err := LoadSSHTerminalRedisConfig(func(name string) string {
		return lookup(prefix + strings.TrimPrefix(name, "SSH_TERMINAL_REDIS_"))
	})
	if err != nil {
		return SSHTerminalRedisConfig{}, errors.New(strings.ReplaceAll(strings.ReplaceAll(err.Error(), "SSH_TERMINAL_REDIS_", prefix), "SSH terminal", "screen attach"))
	}
	for _, other := range screenAttachRedisNeighbours {
		key, _ := base64.StdEncoding.DecodeString(strings.TrimSpace(lookup(other + "ENCRYPTION_KEY")))
		switch {
		case cfg.Namespace == strings.TrimSpace(lookup(other+"NAMESPACE")),
			cfg.Username == strings.TrimSpace(lookup(other+"USERNAME")),
			subtle.ConstantTimeCompare([]byte(cfg.Password), []byte(lookup(other+"PASSWORD"))) == 1,
			subtle.ConstantTimeCompare(cfg.EncryptionKey[:], key) == 1:
			return SSHTerminalRedisConfig{}, fmt.Errorf("the identity, namespace, password and key of %s* must differ from those of %s*", prefix, other)
		}
	}
	return cfg, nil
}
