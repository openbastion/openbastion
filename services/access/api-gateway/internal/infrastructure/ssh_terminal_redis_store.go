package infrastructure

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/openbastion/openbastion/pkg/terminalstream"
	"github.com/redis/go-redis/v9"
)

const (
	sshTerminalRedisGenerationRetention = 24 * time.Hour
	sshTerminalRedisActiveLeaseMin      = 5 * time.Second
	sshTerminalRedisActiveLeaseMax      = 2 * time.Minute
	sshTerminalRedisReservationLease    = 30 * time.Second
	// Bump this marker whenever persisted Lua semantics or key layout become incompatible.
	sshTerminalRedisScriptVersion = "ssh-terminal-registry-v2"
)

var _ SSHTerminalSessionStore = (*SSHTerminalRedisStore)(nil)

// SSHTerminalRedisStore persists only opaque-token hashes and AES-GCM sealed
// proxy connection material. All multi-key state transitions are Lua-atomic.
type SSHTerminalRedisStore struct {
	client            *redis.Client
	namespace         string
	encryptionKey     [32]byte
	cookieKey         [32]byte
	activeLease       time.Duration
	reconcileInterval time.Duration
}

func NewSSHTerminalRedisStore(client *redis.Client, cfg SSHTerminalRedisConfig) (*SSHTerminalRedisStore, error) {
	if client == nil || !validRedisMutualTLS(client.Options().TLSConfig) || client.Options().Addr != cfg.Address || client.Options().Username != cfg.Username || client.Options().Password != cfg.Password || cfg.Username == "" || strings.TrimSpace(cfg.Password) == "" || !validSSHTerminalRedisTiming(cfg.ActiveLease, cfg.ReconcileInterval) {
		return nil, errors.New("SSH terminal Redis store requires the configured ACL identity and verified mutual TLS")
	}
	return newSSHTerminalRedisStore(client, cfg)
}

// newSSHTerminalRedisStore is the transport-neutral constructor used only by
// same-package tests with a loopback Redis process. Production must use the
// public constructor and NewSSHTerminalRedisClient.
func newSSHTerminalRedisStore(client *redis.Client, cfg SSHTerminalRedisConfig) (*SSHTerminalRedisStore, error) {
	var zero [32]byte
	if client == nil || !validSSHTerminalRedisNamespace(cfg.Namespace) || cfg.EncryptionKey == zero || !validSSHTerminalRedisTiming(cfg.ActiveLease, cfg.ReconcileInterval) {
		return nil, errors.New("SSH terminal Redis store configuration is incomplete")
	}
	mac := hmac.New(sha256.New, cfg.EncryptionKey[:])
	_, _ = mac.Write([]byte("OpenBastion SSH terminal cookie derivation v1"))
	var cookieKey [32]byte
	copy(cookieKey[:], mac.Sum(nil))
	activeLease, reconcileInterval := cfg.ActiveLease, cfg.ReconcileInterval
	if activeLease == 0 {
		activeLease = SSHTerminalRedisDefaultActiveLease
	}
	if reconcileInterval == 0 {
		reconcileInterval = SSHTerminalRedisDefaultReconcileInterval
	}
	return &SSHTerminalRedisStore{client: client, namespace: cfg.Namespace, encryptionKey: cfg.EncryptionKey, cookieKey: cookieKey, activeLease: activeLease, reconcileInterval: reconcileInterval}, nil
}

func validRedisMutualTLS(config *tls.Config) bool {
	if config == nil || config.MinVersion < tls.VersionTLS13 || config.ServerName == "" || config.RootCAs == nil || config.InsecureSkipVerify {
		return false
	}
	if config.GetClientCertificate != nil {
		return true
	}
	return len(config.Certificates) > 0 && config.Certificates[0].PrivateKey != nil
}

func (s *SSHTerminalRedisStore) key(parts ...string) string {
	out := s.namespace
	for _, part := range parts {
		out += ":" + part
	}
	return out
}

// sessionKey puts every key touched by one Lua transition in the same Redis
// Cluster hash slot while keeping unrelated sessions independently sharded.
func (s *SSHTerminalRedisStore) sessionKey(kind, sessionHash string, parts ...string) string {
	out := s.key(kind, "{"+sessionHash+"}")
	for _, part := range parts {
		out += ":" + part
	}
	return out
}

func redisDigest(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}
func (s *SSHTerminalRedisStore) sessionHash(sessionID string) string { return redisDigest(sessionID) }
func (s *SSHTerminalRedisStore) userHash(userID string) string       { return redisDigest(userID) }
func (s *SSHTerminalRedisStore) cookieToken(sessionID, userID string, generation int64) string {
	mac := hmac.New(sha256.New, s.cookieKey[:])
	_, _ = fmt.Fprintf(mac, "ssh-web-cookie-v1:%d:%s:%d:%s:%d", len(sessionID), sessionID, len(userID), userID, generation)
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (s *SSHTerminalRedisStore) seal(attach SSHTerminalAttach) (string, error) {
	block, err := aes.NewCipher(s.encryptionKey[:])
	if err != nil {
		return "", errors.New("SSH terminal proxy payload encryption failed")
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return "", errors.New("SSH terminal proxy payload encryption failed")
	}
	plain, err := json.Marshal(attach)
	if err != nil {
		return "", errors.New("SSH terminal proxy payload encoding failed")
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", errors.New("SSH terminal proxy payload encryption failed")
	}
	aad := []byte(s.sessionHash(attach.SessionID) + ":" + attach.AttachID)
	sealed := aead.Seal(nonce, nonce, plain, aad)
	return base64.RawStdEncoding.EncodeToString(sealed), nil
}

func (s *SSHTerminalRedisStore) open(sealed, sessionID, attachID string) (SSHTerminalAttach, error) {
	var attach SSHTerminalAttach
	data, err := base64.RawStdEncoding.DecodeString(sealed)
	if err != nil {
		return attach, ErrSSHTerminalSessionInvalid
	}
	block, err := aes.NewCipher(s.encryptionKey[:])
	if err != nil {
		return attach, ErrSSHTerminalSessionInvalid
	}
	aead, err := cipher.NewGCM(block)
	if err != nil || len(data) < aead.NonceSize() {
		return attach, ErrSSHTerminalSessionInvalid
	}
	nonce, ciphertext := data[:aead.NonceSize()], data[aead.NonceSize():]
	aad := []byte(s.sessionHash(sessionID) + ":" + attachID)
	plain, err := aead.Open(nil, nonce, ciphertext, aad)
	if err != nil {
		return attach, ErrSSHTerminalSessionInvalid
	}
	if err := json.Unmarshal(plain, &attach); err != nil || attach.SessionID != sessionID || attach.AttachID != attachID || attach.UserID == "" || attach.Endpoint == "" || attach.Ticket == "" {
		return SSHTerminalAttach{}, ErrSSHTerminalSessionInvalid
	}
	return attach, nil
}

func redisOperationError(err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return errors.New("SSH terminal Redis operation failed")
}

var ensureSSHSessionCookieScript = redis.NewScript(`
local generation = tonumber(redis.call('GET', KEYS[1]) or '0')
if redis.call('EXISTS', KEYS[5]) == 1 then return -3 end
if generation ~= tonumber(ARGV[1]) then return -2 end
local nowParts = redis.call('TIME')
local now = tonumber(nowParts[1]) * 1000 + math.floor(tonumber(nowParts[2]) / 1000)
local ttl = tonumber(ARGV[5]) - now
if ttl <= 0 then return -1 end
local previous = redis.call('GET', KEYS[3])
if previous and previous ~= ARGV[2] then
  redis.call('DEL', ARGV[6] .. ':' .. previous)
  redis.call('SREM', KEYS[4], previous)
end
local existingTTL = redis.call('PTTL', KEYS[2])
if existingTTL > ttl then ttl = existingTTL end
redis.call('HSET', KEYS[2], 'session', ARGV[3], 'user', ARGV[4], 'generation', generation, 'expiresAt', now + ttl)
redis.call('PEXPIRE', KEYS[2], ttl)
redis.call('SET', KEYS[3], ARGV[2], 'PX', ttl)
redis.call('SADD', KEYS[4], ARGV[2])
local cookieSetTTL = redis.call('PTTL', KEYS[4])
if cookieSetTTL < ttl then redis.call('PEXPIRE', KEYS[4], ttl) end
return ttl
`)

var registerSSHConnectionScript = redis.NewScript(`
local generation = tonumber(redis.call('GET', KEYS[1]) or '0')
if redis.call('EXISTS', KEYS[5]) == 1 then return -3 end
local nowParts = redis.call('TIME')
local now = tonumber(nowParts[1]) * 1000 + math.floor(tonumber(nowParts[2]) / 1000)
local expires = tonumber(ARGV[4])
if expires <= now then return -1 end
local stale = redis.call('ZRANGEBYSCORE', KEYS[2], '-inf', now)
for _, staleID in ipairs(stale) do
  local staleKey = ARGV[8] .. ':' .. staleID
  local staleTicket = redis.call('HGET', staleKey, 'ticketHash')
  if staleTicket then redis.call('DEL', ARGV[9] .. ':' .. staleTicket) end
  redis.call('DEL', staleKey)
  redis.call('SREM', KEYS[4], staleID)
end
redis.call('ZREMRANGEBYSCORE', KEYS[2], '-inf', now)
if redis.call('ZCARD', KEYS[2]) >= tonumber(ARGV[7]) then return -2 end
local pendingExpires = math.min(expires, now + tonumber(ARGV[6]))
local ttl = expires - now
redis.call('HSET', KEYS[3], 'session', ARGV[1], 'user', ARGV[2], 'generation', generation, 'state', 'registered', 'expiresAt', expires, 'pendingExpiresAt', pendingExpires, 'sealed', ARGV[5], 'channel', ARGV[10])
redis.call('PEXPIRE', KEYS[3], ttl)
redis.call('ZADD', KEYS[2], pendingExpires, ARGV[3])
redis.call('SADD', KEYS[4], ARGV[3])
local slotsTTL = redis.call('PTTL', KEYS[2])
if slotsTTL < ttl then redis.call('PEXPIRE', KEYS[2], ttl) end
local attachesTTL = redis.call('PTTL', KEYS[4])
if attachesTTL < ttl then redis.call('PEXPIRE', KEYS[4], ttl) end
return 1
`)

var issueSSHAttachTicketScript = redis.NewScript(`
local nowParts = redis.call('TIME')
local now = tonumber(nowParts[1]) * 1000 + math.floor(tonumber(nowParts[2]) / 1000)
local generation = tonumber(redis.call('GET', KEYS[4]) or '0')
if redis.call('EXISTS', KEYS[6]) == 1 then return -1 end
if redis.call('HGET', KEYS[1], 'session') ~= ARGV[1] or redis.call('HGET', KEYS[1], 'user') ~= ARGV[2] then return -1 end
if tonumber(redis.call('HGET', KEYS[1], 'generation') or '-1') ~= generation then return -1 end
if tonumber(redis.call('HGET', KEYS[1], 'expiresAt') or '0') <= now then return -1 end
if redis.call('HGET', KEYS[2], 'session') ~= ARGV[1] or redis.call('HGET', KEYS[2], 'user') ~= ARGV[2] or redis.call('HGET', KEYS[2], 'channel') ~= ARGV[6] or redis.call('HGET', KEYS[2], 'state') ~= 'registered' then return -1 end
if tonumber(redis.call('HGET', KEYS[2], 'generation') or '-1') ~= generation then return -1 end
if tonumber(redis.call('HGET', KEYS[2], 'pendingExpiresAt') or '0') <= now then return -1 end
if not redis.call('ZSCORE', KEYS[5], ARGV[5]) then return -1 end
local expires = math.min(now + tonumber(ARGV[4]), tonumber(redis.call('HGET', KEYS[1], 'expiresAt')), tonumber(redis.call('HGET', KEYS[2], 'expiresAt')))
local ttl = expires - now
if ttl <= 0 then return -1 end
redis.call('HSET', KEYS[2], 'state', 'ticketed', 'ticketHash', ARGV[3], 'ticketExpiresAt', expires)
redis.call('HDEL', KEYS[2], 'pendingExpiresAt')
redis.call('ZADD', KEYS[5], expires, ARGV[5])
redis.call('SET', KEYS[3], ARGV[5], 'PX', ttl)
return ttl
`)

var consumeSSHAttachTicketScript = redis.NewScript(`
local nowParts = redis.call('TIME')
local now = tonumber(nowParts[1]) * 1000 + math.floor(tonumber(nowParts[2]) / 1000)
local generation = tonumber(redis.call('GET', KEYS[3]) or '0')
if redis.call('EXISTS', KEYS[5]) == 1 then return {0} end
if redis.call('HGET', KEYS[1], 'session') ~= ARGV[1] then return {0} end
local user = redis.call('HGET', KEYS[1], 'user')
if not user or tonumber(redis.call('HGET', KEYS[1], 'generation') or '-1') ~= generation or tonumber(redis.call('HGET', KEYS[1], 'expiresAt') or '0') <= now then return {0} end
local attachID = redis.call('GET', KEYS[2])
if not attachID then return {0} end
local attachKey = ARGV[3] .. ':' .. attachID
if redis.call('HGET', attachKey, 'session') ~= ARGV[1] or redis.call('HGET', attachKey, 'user') ~= user or redis.call('HGET', attachKey, 'state') ~= 'ticketed' then return {0} end
if redis.call('HGET', attachKey, 'ticketHash') ~= ARGV[2] then return {0} end
if tonumber(redis.call('HGET', attachKey, 'generation') or '-1') ~= generation or tonumber(redis.call('HGET', attachKey, 'ticketExpiresAt') or '0') <= now or tonumber(redis.call('HGET', attachKey, 'expiresAt') or '0') <= now then return {0} end
if not redis.call('ZSCORE', KEYS[4], attachID) then return {0} end
local sealed = redis.call('HGET', attachKey, 'sealed')
if not sealed then return {0} end
redis.call('HSET', attachKey, 'state', 'consumed')
local reservationUntil = math.min(now + tonumber(ARGV[4]), tonumber(redis.call('HGET', attachKey, 'expiresAt')))
redis.call('ZADD', KEYS[4], reservationUntil, attachID)
redis.call('HDEL', attachKey, 'ticketHash', 'ticketExpiresAt')
redis.call('DEL', KEYS[2])
return {1, attachID, sealed, generation}
`)

var confirmSSHAttachActiveScript = redis.NewScript(`
local nowParts = redis.call('TIME')
local now = tonumber(nowParts[1]) * 1000 + math.floor(tonumber(nowParts[2]) / 1000)
local generation = tonumber(redis.call('GET', KEYS[1]) or '0')
if redis.call('EXISTS', KEYS[4]) == 1 then return 0 end
if generation ~= tonumber(ARGV[1]) then return 0 end
if redis.call('HGET', KEYS[2], 'session') ~= ARGV[2] or redis.call('HGET', KEYS[2], 'state') ~= 'consumed' and redis.call('HGET', KEYS[2], 'state') ~= 'active' then return 0 end
if tonumber(redis.call('HGET', KEYS[2], 'generation') or '-1') ~= generation then return 0 end
local expires = tonumber(redis.call('HGET', KEYS[2], 'expiresAt') or '0')
if expires <= now or not redis.call('ZSCORE', KEYS[3], ARGV[3]) then return 0 end
local owner = redis.call('HGET', KEYS[2], 'owner')
local previousLease = tonumber(redis.call('HGET', KEYS[2], 'leaseUntil') or '0')
if owner and owner ~= ARGV[4] and previousLease > now then return 0 end
local leaseUntil = math.min(now + tonumber(ARGV[5]), expires)
redis.call('HSET', KEYS[2], 'state', 'active', 'owner', ARGV[4], 'leaseUntil', leaseUntil)
redis.call('ZADD', KEYS[3], leaseUntil, ARGV[3])
return 1
`)

var revokeSSHSessionScript = redis.NewScript(`
local generation = redis.call('INCR', KEYS[1])
redis.call('PEXPIRE', KEYS[1], tonumber(ARGV[6]))
redis.call('SET', KEYS[5], '1', 'PX', tonumber(ARGV[6]))
for _, cookieHash in ipairs(redis.call('SMEMBERS', KEYS[2])) do
  local cookieKey = ARGV[1] .. ':' .. cookieHash
  local user = redis.call('HGET', cookieKey, 'user')
  if user then redis.call('DEL', ARGV[2] .. ':' .. user) end
  redis.call('DEL', cookieKey)
end
for _, attachID in ipairs(redis.call('SMEMBERS', KEYS[3])) do
  local attachKey = ARGV[3] .. ':' .. attachID
  local ticketHash = redis.call('HGET', attachKey, 'ticketHash')
  if ticketHash then redis.call('DEL', ARGV[4] .. ':' .. ticketHash) end
  redis.call('DEL', attachKey)
end
redis.call('DEL', KEYS[2], KEYS[3], KEYS[4])
redis.call('PUBLISH', ARGV[7], cjson.encode({session=ARGV[5], generation=generation}))
return generation
`)

var releaseSSHAttachScript = redis.NewScript(`
local ticketHash = redis.call('HGET', KEYS[1], 'ticketHash')
if ticketHash then redis.call('DEL', ARGV[1] .. ':' .. ticketHash) end
redis.call('DEL', KEYS[1])
redis.call('ZREM', KEYS[2], ARGV[2])
redis.call('SREM', KEYS[3], ARGV[2])
return 1
`)

var verifySSHTerminalRedisVersionScript = redis.NewScript(`
local current = redis.call('GET', KEYS[1])
if current and current ~= ARGV[1] then return 0 end
if not current then redis.call('SET', KEYS[1], ARGV[1], 'NX') end
return 1
`)

const verifySSHTerminalRedisCommandsSource = `
local now = redis.call('TIME')
redis.call('SET', KEYS[1], ARGV[1], 'PX', 5000)
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return -1 end
redis.call('PEXPIRE', KEYS[1], 5000)
redis.call('PTTL', KEYS[1])
redis.call('HSET', KEYS[2], 'field', ARGV[1])
redis.call('PEXPIRE', KEYS[2], 5000)
redis.call('HGET', KEYS[2], 'field')
redis.call('HDEL', KEYS[2], 'field')
redis.call('EXISTS', KEYS[2])
redis.call('INCR', KEYS[3])
redis.call('PEXPIRE', KEYS[3], 5000)
redis.call('ZADD', KEYS[4], tonumber(now[1]), ARGV[1])
redis.call('PEXPIRE', KEYS[4], 5000)
redis.call('ZCARD', KEYS[4])
redis.call('ZSCORE', KEYS[4], ARGV[1])
redis.call('ZRANGEBYSCORE', KEYS[4], '-inf', '+inf')
redis.call('ZREM', KEYS[4], ARGV[1])
redis.call('ZREMRANGEBYSCORE', KEYS[4], '-inf', '+inf')
redis.call('SADD', KEYS[5], ARGV[1])
redis.call('PEXPIRE', KEYS[5], 5000)
redis.call('SMEMBERS', KEYS[5])
redis.call('SREM', KEYS[5], ARGV[1])
redis.call('PUBLISH', ARGV[2], ARGV[3])
redis.call('DEL', KEYS[1], KEYS[2], KEYS[3], KEYS[4], KEYS[5])
return 1
`

var verifySSHTerminalRedisCommandsScript = redis.NewScript(verifySSHTerminalRedisCommandsSource)

// Verify checks the persisted script contract, every Redis command used by
// the adapter, and the dedicated Pub/Sub channel before SSH Web is enabled.
func (s *SSHTerminalRedisStore) Verify(ctx context.Context) error {
	if ctx == nil {
		return ErrSSHTerminalSessionInvalid
	}
	version, err := verifySSHTerminalRedisVersionScript.Run(ctx, s.client, []string{s.key("metadata", "script-version")}, sshTerminalRedisScriptVersion).Int64()
	if err != nil || version != 1 {
		return errors.New("SSH terminal Redis script version is incompatible or unavailable")
	}
	probe, err := opaqueSSHToken()
	if err != nil {
		return errors.New("SSH terminal Redis compatibility probe could not be generated")
	}
	probeHash := redisDigest(probe)
	channel := s.key("revocations")
	payload := `{"session":"0000000000000000000000000000000000000000000000000000000000000000","generation":0}`
	keys := []string{s.sessionKey("probe", probeHash, "string"), s.sessionKey("probe", probeHash, "hash"), s.sessionKey("probe", probeHash, "counter"), s.sessionKey("probe", probeHash, "zset"), s.sessionKey("probe", probeHash, "set")}
	args := []any{probe, channel, payload}
	result, err := s.client.Eval(ctx, verifySSHTerminalRedisCommandsSource, keys, args...).Int64()
	if err != nil || result != 1 {
		return errors.New("SSH terminal Redis EVAL/ACL command verification failed")
	}
	result, err = s.client.EvalSha(ctx, verifySSHTerminalRedisCommandsScript.Hash(), keys, args...).Int64()
	if err != nil || result != 1 {
		return errors.New("SSH terminal Redis EVALSHA/ACL command verification failed")
	}
	pubsub := s.client.Subscribe(ctx, channel)
	defer pubsub.Close()
	if _, err := pubsub.Receive(ctx); err != nil {
		return errors.New("SSH terminal Redis revocation subscription is unavailable")
	}
	if err := s.client.Publish(ctx, channel, payload).Err(); err != nil {
		return errors.New("SSH terminal Redis revocation publication is unavailable")
	}
	message, err := pubsub.ReceiveMessage(ctx)
	if err != nil || message == nil || message.Payload != payload {
		return errors.New("SSH terminal Redis revocation channel verification failed")
	}
	return nil
}

func (s *SSHTerminalRedisStore) EnsureSessionCookie(ctx context.Context, sessionID, userID string, expires time.Time) (string, time.Time, error) {
	if ctx == nil || sessionID == "" || userID == "" || !expires.After(time.Now()) {
		return "", time.Time{}, ErrSSHTerminalSessionInvalid
	}
	sessionHash, userHash := s.sessionHash(sessionID), s.userHash(userID)
	generationKey := s.sessionKey("session", sessionHash, "generation")
	for attempt := 0; attempt < 3; attempt++ {
		generation, err := s.client.Get(ctx, generationKey).Int64()
		if err == redis.Nil {
			generation, err = 0, nil
		}
		if err != nil {
			return "", time.Time{}, redisOperationError(err)
		}
		cookie := s.cookieToken(sessionID, userID, generation)
		cookieHash := redisDigest(cookie)
		identityKey := s.sessionKey("identity", sessionHash, userHash)
		ttl, err := ensureSSHSessionCookieScript.Run(ctx, s.client, []string{generationKey, s.sessionKey("cookie", sessionHash, cookieHash), identityKey, s.sessionKey("session", sessionHash, "cookies"), s.sessionKey("session", sessionHash, "revoked")}, generation, cookieHash, sessionHash, userHash, expires.UnixMilli(), s.sessionKey("cookie", sessionHash)).Int64()
		if err != nil {
			return "", time.Time{}, redisOperationError(err)
		}
		if ttl == -2 {
			continue
		}
		if ttl <= 0 {
			return "", time.Time{}, ErrSSHTerminalSessionInvalid
		}
		return cookie, time.Now().Add(time.Duration(ttl) * time.Millisecond), nil
	}
	return "", time.Time{}, ErrSSHTerminalSessionInvalid
}

func (s *SSHTerminalRedisStore) RegisterConnection(ctx context.Context, attach SSHTerminalAttach) (string, error) {
	if attach.Channel == "" {
		attach.Channel = SSHTerminalAttachChannel
	}
	if ctx == nil || attach.SessionID == "" || attach.UserID == "" || !validSSHAttachChannel(attach.Channel) || attach.Endpoint == "" || attach.Ticket == "" || !attach.ExpiresAt.After(time.Now()) {
		return "", ErrSSHTerminalSessionInvalid
	}
	attachID, err := opaqueSSHToken()
	if err != nil {
		return "", err
	}
	attach.AttachID = attachID
	sealed, err := s.seal(attach)
	if err != nil {
		return "", err
	}
	sessionHash, userHash := s.sessionHash(attach.SessionID), s.userHash(attach.UserID)
	result, err := registerSSHConnectionScript.Run(ctx, s.client, []string{s.sessionKey("session", sessionHash, "generation"), s.sessionKey("session", sessionHash, "slots"), s.sessionKey("attach", sessionHash, attachID), s.sessionKey("session", sessionHash, "attaches"), s.sessionKey("session", sessionHash, "revoked")}, sessionHash, userHash, attachID, attach.ExpiresAt.UnixMilli(), sealed, int64((30*time.Second)/time.Millisecond), terminalstream.MaxConcurrentAttachesPerSession, s.sessionKey("attach", sessionHash), s.sessionKey("ticket", sessionHash), attach.Channel).Int64()
	if err != nil {
		return "", redisOperationError(err)
	}
	if result != 1 {
		return "", ErrSSHTerminalSessionInvalid
	}
	return attachID, nil
}

func (s *SSHTerminalRedisStore) IssueAttachTicket(ctx context.Context, cookie, sessionID, userID, attachID string, now time.Time) (string, time.Time, error) {
	return s.IssueAttachTicketForChannel(ctx, cookie, sessionID, userID, attachID, SSHTerminalAttachChannel, now)
}

func (s *SSHTerminalRedisStore) IssueAttachTicketForChannel(ctx context.Context, cookie, sessionID, userID, attachID, channel string, now time.Time) (string, time.Time, error) {
	if ctx == nil || cookie == "" || sessionID == "" || userID == "" || attachID == "" || !validSSHAttachChannel(channel) {
		return "", time.Time{}, ErrSSHTerminalSessionInvalid
	}
	ticket, err := opaqueSSHToken()
	if err != nil {
		return "", time.Time{}, err
	}
	cookieHash, ticketHash := redisDigest(cookie), redisDigest(ticket)
	sessionHash, userHash := s.sessionHash(sessionID), s.userHash(userID)
	ttl, err := issueSSHAttachTicketScript.Run(ctx, s.client, []string{s.sessionKey("cookie", sessionHash, cookieHash), s.sessionKey("attach", sessionHash, attachID), s.sessionKey("ticket", sessionHash, ticketHash), s.sessionKey("session", sessionHash, "generation"), s.sessionKey("session", sessionHash, "slots"), s.sessionKey("session", sessionHash, "revoked")}, sessionHash, userHash, ticketHash, int64((30*time.Second)/time.Millisecond), attachID, channel).Int64()
	if err != nil {
		return "", time.Time{}, redisOperationError(err)
	}
	if ttl <= 0 {
		return "", time.Time{}, ErrSSHTerminalSessionInvalid
	}
	return ticket, time.Now().Add(time.Duration(ttl) * time.Millisecond), nil
}

func (s *SSHTerminalRedisStore) Consume(ctx context.Context, cookie, ticket, sessionID string, now time.Time) (SSHTerminalAttach, error) {
	if ctx == nil || cookie == "" || ticket == "" || sessionID == "" {
		return SSHTerminalAttach{}, ErrSSHTerminalSessionInvalid
	}
	cookieHash, ticketHash, sessionHash := redisDigest(cookie), redisDigest(ticket), s.sessionHash(sessionID)
	result, err := consumeSSHAttachTicketScript.Run(ctx, s.client, []string{s.sessionKey("cookie", sessionHash, cookieHash), s.sessionKey("ticket", sessionHash, ticketHash), s.sessionKey("session", sessionHash, "generation"), s.sessionKey("session", sessionHash, "slots"), s.sessionKey("session", sessionHash, "revoked")}, sessionHash, ticketHash, s.sessionKey("attach", sessionHash), sshTerminalRedisReservationLease.Milliseconds()).Slice()
	if err != nil {
		return SSHTerminalAttach{}, redisOperationError(err)
	}
	if len(result) < 4 || fmt.Sprint(result[0]) != "1" {
		return SSHTerminalAttach{}, ErrSSHTerminalSessionInvalid
	}
	attachID, sealed := fmt.Sprint(result[1]), fmt.Sprint(result[2])
	generation, parseErr := strconv.ParseUint(fmt.Sprint(result[3]), 10, 64)
	if parseErr != nil {
		return SSHTerminalAttach{}, ErrSSHTerminalSessionInvalid
	}
	attach, err := s.open(sealed, sessionID, attachID)
	if err != nil {
		return SSHTerminalAttach{}, err
	}
	attach.Generation = generation
	return attach, nil
}

func (s *SSHTerminalRedisStore) ConfirmActive(ctx context.Context, sessionID, attachID string, generation uint64, owner string, lease time.Duration) error {
	if ctx == nil || sessionID == "" || attachID == "" || owner == "" || lease < sshTerminalRedisActiveLeaseMin || lease > sshTerminalRedisActiveLeaseMax {
		return ErrSSHTerminalSessionInvalid
	}
	sessionHash := s.sessionHash(sessionID)
	result, err := confirmSSHAttachActiveScript.Run(ctx, s.client, []string{s.sessionKey("session", sessionHash, "generation"), s.sessionKey("attach", sessionHash, attachID), s.sessionKey("session", sessionHash, "slots"), s.sessionKey("session", sessionHash, "revoked")}, generation, sessionHash, attachID, owner, lease.Milliseconds()).Int64()
	if err != nil {
		return redisOperationError(err)
	}
	if result != 1 {
		return ErrSSHTerminalSessionInvalid
	}
	return nil
}

func (s *SSHTerminalRedisStore) RevokeSession(ctx context.Context, sessionID string) (uint64, error) {
	if ctx == nil || sessionID == "" {
		return 0, ErrSSHTerminalSessionInvalid
	}
	sessionHash := s.sessionHash(sessionID)
	generation, err := revokeSSHSessionScript.Run(ctx, s.client, []string{s.sessionKey("session", sessionHash, "generation"), s.sessionKey("session", sessionHash, "cookies"), s.sessionKey("session", sessionHash, "attaches"), s.sessionKey("session", sessionHash, "slots"), s.sessionKey("session", sessionHash, "revoked")}, s.sessionKey("cookie", sessionHash), s.sessionKey("identity", sessionHash), s.sessionKey("attach", sessionHash), s.sessionKey("ticket", sessionHash), sessionHash, sshTerminalRedisGenerationRetention.Milliseconds(), s.key("revocations")).Int64()
	if err != nil {
		return 0, redisOperationError(err)
	}
	return uint64(generation), nil
}

func (s *SSHTerminalRedisStore) Release(ctx context.Context, sessionID, attachID string) error {
	if ctx == nil || sessionID == "" || attachID == "" {
		return ErrSSHTerminalSessionInvalid
	}
	sessionHash := s.sessionHash(sessionID)
	_, err := releaseSSHAttachScript.Run(ctx, s.client, []string{s.sessionKey("attach", sessionHash, attachID), s.sessionKey("session", sessionHash, "slots"), s.sessionKey("session", sessionHash, "attaches")}, s.sessionKey("ticket", sessionHash), attachID).Int64()
	if err != nil {
		return redisOperationError(err)
	}
	return nil
}

// CurrentGeneration reads the authoritative Redis generation for a session.
func (s *SSHTerminalRedisStore) CurrentGeneration(ctx context.Context, sessionID string) (uint64, error) {
	if ctx == nil || sessionID == "" {
		return 0, ErrSSHTerminalSessionInvalid
	}
	generation, err := s.client.Get(ctx, s.sessionKey("session", s.sessionHash(sessionID), "generation")).Uint64()
	if err == redis.Nil {
		return 0, nil
	}
	if err != nil {
		return 0, redisOperationError(err)
	}
	return generation, nil
}

type sshTerminalRevocationEvent struct {
	Session    string `json:"session"`
	Generation uint64 `json:"generation"`
}

// WatchRevocations consumes best-effort wakeups. Redis generation reads remain
// authoritative; callers must reconcile active relays periodically as well.
func (s *SSHTerminalRedisStore) WatchRevocations(ctx context.Context, onRevocation func(string, uint64), onSubscribed func()) error {
	if ctx == nil || onRevocation == nil || onSubscribed == nil {
		return ErrSSHTerminalSessionInvalid
	}
	pubsub := s.client.Subscribe(ctx, s.key("revocations"))
	defer pubsub.Close()
	if _, err := pubsub.Receive(ctx); err != nil {
		return redisOperationError(err)
	}
	onSubscribed()
	for ctx.Err() == nil {
		reply, err := pubsub.ReceiveTimeout(ctx, time.Second)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			var quiet net.Error
			if errors.As(err, &quiet) && quiet.Timeout() {
				continue // no message within the second: that is not an outage
			}
			return redisOperationError(err)
		}
		message, ok := reply.(*redis.Message)
		if !ok || message == nil {
			continue
		}
		var event sshTerminalRevocationEvent
		if json.Unmarshal([]byte(message.Payload), &event) != nil || len(event.Session) != sha256.Size*2 || strings.Trim(event.Session, "0123456789abcdef") != "" || event.Generation == 0 {
			continue
		}
		onRevocation(event.Session, event.Generation)
	}
	return ctx.Err()
}

// RunSSHTerminalRedisMonitor delivers Pub/Sub revocations and reconciles every
// locally active relay against Redis generation and owner lease. Any uncertainty
// is fail-closed: local relays are cancelled rather than left attached.
func RunSSHTerminalRedisMonitor(ctx context.Context, store *SSHTerminalRedisStore, relays *SSHTerminalRelayRegistry, owner string) {
	if ctx == nil || store == nil || relays == nil || owner == "" {
		return
	}
	watchDone := make(chan struct{})
	go func() {
		defer close(watchDone)
		for ctx.Err() == nil {
			err := store.WatchRevocations(ctx, relays.RevokeSessionHash, func() { reconcileSSHTerminalRelays(ctx, store, relays, owner) })
			if ctx.Err() != nil {
				return
			}
			for session := range relays.ActiveSessionGenerations() {
				relays.RevokeAll(session)
			}
			if err != nil {
				timer := time.NewTimer(time.Second)
				select {
				case <-ctx.Done():
					timer.Stop()
					return
				case <-timer.C:
				}
			}
		}
	}()
	ticker := time.NewTicker(store.reconcileInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			<-watchDone
			return
		case <-ticker.C:
			reconcileSSHTerminalRelays(ctx, store, relays, owner)
		}
	}
}

func reconcileSSHTerminalRelays(ctx context.Context, store *SSHTerminalRedisStore, relays *SSHTerminalRelayRegistry, owner string) {
	for _, relay := range relays.ActiveRelays() {
		checkCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		generation, err := store.CurrentGeneration(checkCtx, relay.SessionID)
		if err == nil && generation == relay.Generation {
			err = store.ConfirmActive(checkCtx, relay.SessionID, relay.AttachID, relay.Generation, owner, store.activeLease)
		} else if err == nil {
			err = ErrSSHTerminalSessionInvalid
		}
		cancel()
		if err != nil {
			relays.CancelAttach(relay.SessionID, relay.AttachID)
		}
	}
}
