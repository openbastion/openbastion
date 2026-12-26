package infrastructure

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

const shadowAttachRedisScriptVersion = "shadow-attach-registry-v1"

// ShadowAttachRedisStore persists only SHA-256 token digests and AES-256-GCM
// sealed Proxy capabilities. Lua scripts make registration, consumption,
// release and rate limiting atomic across Gateway replicas.
type ShadowAttachRedisStore struct {
	client        *redis.Client
	namespace     string
	encryptionKey [32]byte
}

func NewShadowAttachRedisStore(client *redis.Client, cfg SSHTerminalRedisConfig) (*ShadowAttachRedisStore, error) {
	var zero [32]byte
	if client == nil || !validRedisMutualTLS(client.Options().TLSConfig) || client.Options().Addr != cfg.Address || client.Options().Username != cfg.Username || client.Options().Password != cfg.Password || cfg.Username == "" || strings.TrimSpace(cfg.Password) == "" || !validSSHTerminalRedisNamespace(cfg.Namespace) || cfg.EncryptionKey == zero {
		return nil, errors.New("Shadow Redis store requires an independent namespace, AES-256 key, configured ACL identity and verified mutual TLS")
	}
	return newShadowAttachRedisStore(client, cfg)
}
func newShadowAttachRedisStore(client *redis.Client, cfg SSHTerminalRedisConfig) (*ShadowAttachRedisStore, error) {
	var zero [32]byte
	if client == nil || !validSSHTerminalRedisNamespace(cfg.Namespace) || cfg.EncryptionKey == zero {
		return nil, errors.New("Shadow Redis store configuration is incomplete")
	}
	return &ShadowAttachRedisStore{client: client, namespace: cfg.Namespace, encryptionKey: cfg.EncryptionKey}, nil
}
func (s *ShadowAttachRedisStore) key(parts ...string) string {
	out := s.namespace
	for _, p := range parts {
		out += ":" + p
	}
	return out
}
func shadowRedisDigest(v string) string {
	sum := sha256.Sum256([]byte(v))
	return hex.EncodeToString(sum[:])
}
func (s *ShadowAttachRedisStore) sessionKey(session string) string {
	return s.key("session", "{"+shadowRedisDigest(session)+"}", "state")
}
func (s *ShadowAttachRedisStore) seal(a ShadowAttach) (string, error) {
	block, err := aes.NewCipher(s.encryptionKey[:])
	if err != nil {
		return "", errors.New("Shadow capability encryption failed")
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return "", errors.New("Shadow capability encryption failed")
	}
	plain, err := json.Marshal(a)
	if err != nil {
		return "", errors.New("Shadow capability encoding failed")
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", errors.New("Shadow capability encryption failed")
	}
	aad := []byte(shadowRedisDigest(a.SessionID) + ":" + a.RequestID)
	return base64.RawStdEncoding.EncodeToString(aead.Seal(nonce, nonce, plain, aad)), nil
}
func (s *ShadowAttachRedisStore) open(sealed, session, request string) (ShadowAttach, error) {
	var a ShadowAttach
	data, err := base64.RawStdEncoding.DecodeString(sealed)
	if err != nil {
		return a, ErrShadowAttachInvalid
	}
	block, err := aes.NewCipher(s.encryptionKey[:])
	if err != nil {
		return a, ErrShadowAttachInvalid
	}
	aead, err := cipher.NewGCM(block)
	if err != nil || len(data) < aead.NonceSize() {
		return a, ErrShadowAttachInvalid
	}
	plain, err := aead.Open(nil, data[:aead.NonceSize()], data[aead.NonceSize():], []byte(shadowRedisDigest(session)+":"+request))
	if err != nil {
		return a, ErrShadowAttachInvalid
	}
	if err = json.Unmarshal(plain, &a); err != nil || a.SessionID != session || a.RequestID != request || a.UserID == "" || a.Endpoint == "" || a.ProxyTicket == "" || !a.ExpiresAt.After(time.Now()) {
		return ShadowAttach{}, ErrShadowAttachInvalid
	}
	return a, nil
}
func (s *ShadowAttachRedisStore) Verify(ctx context.Context) error {
	if ctx == nil {
		return errors.New("Shadow Redis preflight requires context")
	}
	if err := s.client.Ping(ctx).Err(); err != nil {
		return errors.New("Shadow Redis connection preflight failed")
	}
	const src = `local v=redis.call('GET',KEYS[1]); if v and v~=ARGV[1] then return 0 end; redis.call('SET',KEYS[1],ARGV[1]); return 1`
	v, err := s.client.Eval(ctx, src, []string{s.key("script-version")}, shadowAttachRedisScriptVersion).Int64()
	if err != nil || v != 1 {
		return errors.New("Shadow Redis Lua script compatibility preflight failed")
	}
	return nil
}

var registerShadowAttachScript = redis.NewScript(`
if redis.call('EXISTS',KEYS[1])==1 and redis.call('HEXISTS',KEYS[1],'active_request')==1 then return 0 end
redis.call('HSET',KEYS[1],'cookie_hash',ARGV[1],'ticket_hash',ARGV[2],'sealed',ARGV[3],'request_id',ARGV[4],'expires_ms',ARGV[5])
redis.call('PEXPIREAT',KEYS[1],ARGV[5]); return 1`)
var consumeShadowAttachScript = redis.NewScript(`
local cookie=redis.call('HGET',KEYS[1],'cookie_hash');local ticket=redis.call('HGET',KEYS[1],'ticket_hash');local exp=tonumber(redis.call('HGET',KEYS[1],'expires_ms') or '0');local now=tonumber(ARGV[3])
if not cookie or not ticket or cookie~=ARGV[1] or ticket~=ARGV[2] or exp<=now then return {0} end
if redis.call('HEXISTS',KEYS[1],'active_request')==1 then return {0} end
local sealed=redis.call('HGET',KEYS[1],'sealed');local request=redis.call('HGET',KEYS[1],'request_id');if not sealed or not request then return {0} end
redis.call('HDEL',KEYS[1],'cookie_hash','ticket_hash','sealed','request_id','expires_ms');redis.call('HSET',KEYS[1],'active_request',request);return {1,sealed,request}`)
var releaseShadowAttachScript = redis.NewScript(`if redis.call('HGET',KEYS[1],'active_request')==ARGV[1] then redis.call('HDEL',KEYS[1],'active_request');return 1 end;return 0`)
var shadowUpgradeLimitScript = redis.NewScript(`local t=redis.call('TIME');local ms=tonumber(t[1])*1000+math.floor(tonumber(t[2])/1000);local window=math.floor(ms/60000);local k=KEYS[1]..':'..window;local n=redis.call('INCR',k);if n==1 then redis.call('PEXPIRE',k,120000) end;if n>10 then return 0 end;return 1`)

func (s *ShadowAttachRedisStore) RegisterContext(ctx context.Context, a ShadowAttach) (string, string, error) {
	if ctx == nil || a.SessionID == "" || a.UserID == "" || a.RequestID == "" || a.Endpoint == "" || a.ProxyTicket == "" || !a.ExpiresAt.After(time.Now()) {
		return "", "", ErrShadowAttachInvalid
	}
	if err := ctx.Err(); err != nil {
		return "", "", err
	}
	cookie, err := opaqueSSHToken()
	if err != nil {
		return "", "", errors.New("Shadow cookie generation failed")
	}
	ticket, err := opaqueSSHToken()
	if err != nil {
		return "", "", errors.New("Shadow ticket generation failed")
	}
	sealed, err := s.seal(a)
	if err != nil {
		return "", "", err
	}
	res, err := registerShadowAttachScript.Run(ctx, s.client, []string{s.sessionKey(a.SessionID)}, shadowRedisDigest(cookie), shadowRedisDigest(ticket), sealed, a.RequestID, a.ExpiresAt.UnixMilli()).Int64()
	if err != nil {
		return "", "", errors.New("Shadow Redis registration failed")
	}
	if res != 1 {
		return "", "", ErrShadowAttachInvalid
	}
	return cookie, ticket, nil
}
func (s *ShadowAttachRedisStore) ConsumeContext(ctx context.Context, cookie, ticket, session string, now time.Time) (ShadowAttach, error) {
	if ctx == nil || cookie == "" || ticket == "" || session == "" {
		return ShadowAttach{}, ErrShadowAttachInvalid
	}
	res, err := consumeShadowAttachScript.Run(ctx, s.client, []string{s.sessionKey(session)}, shadowRedisDigest(cookie), shadowRedisDigest(ticket), now.UnixMilli()).Slice()
	if err != nil {
		return ShadowAttach{}, errors.New("Shadow Redis consumption failed")
	}
	if len(res) != 3 || fmt.Sprint(res[0]) != "1" {
		return ShadowAttach{}, ErrShadowAttachInvalid
	}
	request := fmt.Sprint(res[2])
	return s.open(fmt.Sprint(res[1]), session, request)
}
func (s *ShadowAttachRedisStore) ReleaseSessionContext(ctx context.Context, session, request string) error {
	if ctx == nil || session == "" || request == "" {
		return ErrShadowAttachInvalid
	}
	if err := releaseShadowAttachScript.Run(ctx, s.client, []string{s.sessionKey(session)}, request).Err(); err != nil {
		return errors.New("Shadow Redis release failed")
	}
	return nil
}
func (s *ShadowAttachRedisStore) AllowUpgradeContext(ctx context.Context, user string, now time.Time) (bool, error) {
	if ctx == nil || user == "" {
		return false, ErrShadowAttachInvalid
	}
	allowed, err := shadowUpgradeLimitScript.Run(ctx, s.client, []string{s.key("upgrade", shadowRedisDigest(user))}).Int64()
	if err != nil {
		return false, errors.New("Shadow Redis rate-limit operation failed")
	}
	return allowed == 1, nil
}

// LoadShadowAttachRedisConfig maps an independent deployment secret set onto
// the shared strict Redis TLS/ACL parser. No SSH terminal key or namespace is reused.
func LoadShadowAttachRedisConfig(lookup func(string) string) (SSHTerminalRedisConfig, error) {
	if lookup == nil {
		return SSHTerminalRedisConfig{}, errors.New("Shadow Redis configuration lookup is required")
	}
	mapping := map[string]string{"SSH_TERMINAL_REDIS_ADDR": "SHADOW_ATTACH_REDIS_ADDR", "SSH_TERMINAL_REDIS_USERNAME": "SHADOW_ATTACH_REDIS_USERNAME", "SSH_TERMINAL_REDIS_PASSWORD": "SHADOW_ATTACH_REDIS_PASSWORD", "SSH_TERMINAL_REDIS_NAMESPACE": "SHADOW_ATTACH_REDIS_NAMESPACE", "SSH_TERMINAL_REDIS_TLS_SERVER_NAME": "SHADOW_ATTACH_REDIS_TLS_SERVER_NAME", "SSH_TERMINAL_REDIS_TLS_CA_FILE": "SHADOW_ATTACH_REDIS_TLS_CA_FILE", "SSH_TERMINAL_REDIS_TLS_CERT_FILE": "SHADOW_ATTACH_REDIS_TLS_CERT_FILE", "SSH_TERMINAL_REDIS_TLS_KEY_FILE": "SHADOW_ATTACH_REDIS_TLS_KEY_FILE", "SSH_TERMINAL_REDIS_ENCRYPTION_KEY": "SHADOW_ATTACH_REDIS_ENCRYPTION_KEY"}
	cfg, err := LoadSSHTerminalRedisConfig(func(k string) string {
		if mapped, ok := mapping[k]; ok {
			return lookup(mapped)
		}
		return ""
	})
	if err != nil {
		return SSHTerminalRedisConfig{}, errors.New("Shadow Redis configuration is incomplete or invalid")
	}
	if cfg.Namespace == strings.TrimSpace(lookup("SSH_TERMINAL_REDIS_NAMESPACE")) || cfg.Username == strings.TrimSpace(lookup("SSH_TERMINAL_REDIS_USERNAME")) {
		return SSHTerminalRedisConfig{}, errors.New("Shadow Redis ACL identity and namespace must be isolated from SSH terminal")
	}
	if sshKey, decodeErr := base64.StdEncoding.DecodeString(strings.TrimSpace(lookup("SSH_TERMINAL_REDIS_ENCRYPTION_KEY"))); decodeErr == nil && len(sshKey) == len(cfg.EncryptionKey) && subtle.ConstantTimeCompare(sshKey, cfg.EncryptionKey[:]) == 1 {
		return SSHTerminalRedisConfig{}, errors.New("Shadow Redis AES-256 key must be independent from SSH terminal")
	}
	return cfg, nil
}
func NewShadowAttachRedisClient(ctx context.Context, cfg SSHTerminalRedisConfig) (*redis.Client, error) {
	return NewSSHTerminalRedisClient(ctx, cfg)
}

var _ ShadowAttachStore = (*ShadowAttachRedisStore)(nil)
var _ ShadowAttachStore = (*ShadowAttachRegistry)(nil)

// LoadTakeoverAttachRedisConfig maps an independent ACL identity, namespace and AES-256 key
// onto the shared strict Redis TLS parser. It may not reuse Shadow or SSH terminal credentials.
func LoadTakeoverAttachRedisConfig(lookup func(string) string) (SSHTerminalRedisConfig, error) {
	if lookup == nil {
		return SSHTerminalRedisConfig{}, errors.New("takeover Redis configuration lookup is required")
	}
	mapping := map[string]string{"SSH_TERMINAL_REDIS_ADDR": "TAKEOVER_ATTACH_REDIS_ADDR", "SSH_TERMINAL_REDIS_USERNAME": "TAKEOVER_ATTACH_REDIS_USERNAME", "SSH_TERMINAL_REDIS_PASSWORD": "TAKEOVER_ATTACH_REDIS_PASSWORD", "SSH_TERMINAL_REDIS_NAMESPACE": "TAKEOVER_ATTACH_REDIS_NAMESPACE", "SSH_TERMINAL_REDIS_TLS_SERVER_NAME": "TAKEOVER_ATTACH_REDIS_TLS_SERVER_NAME", "SSH_TERMINAL_REDIS_TLS_CA_FILE": "TAKEOVER_ATTACH_REDIS_TLS_CA_FILE", "SSH_TERMINAL_REDIS_TLS_CERT_FILE": "TAKEOVER_ATTACH_REDIS_TLS_CERT_FILE", "SSH_TERMINAL_REDIS_TLS_KEY_FILE": "TAKEOVER_ATTACH_REDIS_TLS_KEY_FILE", "SSH_TERMINAL_REDIS_ENCRYPTION_KEY": "TAKEOVER_ATTACH_REDIS_ENCRYPTION_KEY"}
	cfg, err := LoadSSHTerminalRedisConfig(func(k string) string {
		if mapped, ok := mapping[k]; ok {
			return lookup(mapped)
		}
		return ""
	})
	if err != nil {
		return SSHTerminalRedisConfig{}, errors.New("takeover Redis configuration is incomplete or invalid")
	}
	if cfg.Namespace == strings.TrimSpace(lookup("SHADOW_ATTACH_REDIS_NAMESPACE")) || cfg.Username == strings.TrimSpace(lookup("SHADOW_ATTACH_REDIS_USERNAME")) {
		return SSHTerminalRedisConfig{}, errors.New("takeover Redis ACL identity and namespace must be isolated from Shadow")
	}
	if raw := strings.TrimSpace(lookup("SHADOW_ATTACH_REDIS_ENCRYPTION_KEY")); raw != "" {
		if key, decodeErr := base64.StdEncoding.DecodeString(raw); decodeErr == nil && len(key) == len(cfg.EncryptionKey) && subtle.ConstantTimeCompare(key, cfg.EncryptionKey[:]) == 1 {
			return SSHTerminalRedisConfig{}, errors.New("takeover Redis AES-256 key must be independent from Shadow")
		}
	}
	if cfg.Namespace == strings.TrimSpace(lookup("SSH_TERMINAL_REDIS_NAMESPACE")) || cfg.Username == strings.TrimSpace(lookup("SSH_TERMINAL_REDIS_USERNAME")) {
		return SSHTerminalRedisConfig{}, errors.New("takeover Redis ACL identity and namespace must be isolated from SSH terminal")
	}
	for _, other := range []string{lookup("SSH_TERMINAL_REDIS_PASSWORD"), lookup("SHADOW_ATTACH_REDIS_PASSWORD")} {
		if subtle.ConstantTimeCompare([]byte(cfg.Password), []byte(other)) == 1 {
			return SSHTerminalRedisConfig{}, errors.New("takeover Redis password must be independent from SSH terminal and Shadow")
		}
	}
	if raw := strings.TrimSpace(lookup("SSH_TERMINAL_REDIS_ENCRYPTION_KEY")); raw != "" {
		if key, decodeErr := base64.StdEncoding.DecodeString(raw); decodeErr == nil && len(key) == len(cfg.EncryptionKey) && subtle.ConstantTimeCompare(key, cfg.EncryptionKey[:]) == 1 {
			return SSHTerminalRedisConfig{}, errors.New("takeover Redis AES-256 key must be independent from SSH terminal")
		}
	}
	return cfg, nil
}
