package mysqlclient

import (
	"bytes"
	"crypto/sha1" // #nosec G505 -- mysql_native_password is defined on it, and only runs inside the pinned TLS
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
)

// The two ways of an account to log in. Any other is refused, those that ask for the password itself first.
const (
	nativePassword = "mysql_native_password"
	cachingSHA2    = "caching_sha2_password"
)

const (
	saltBytes     = 20
	maxAuthRounds = 8
)

// scramble answers the salt of the target for a method, or nil for one that is not spoken here.
func scramble(method string, salt, password []byte) []byte {
	switch method {
	case nativePassword: // SHA1(password) XOR SHA1(salt, SHA1(SHA1(password)))
		once := sha1.Sum(password)                               // #nosec G401
		twice := sha1.Sum(once[:])                               // #nosec G401
		mask := sha1.Sum(append(bytes.Clone(salt), twice[:]...)) // #nosec G401
		defer clear(once[:])
		subtle.XORBytes(mask[:], mask[:], once[:])
		return mask[:]
	case cachingSHA2: // SHA256(password) XOR SHA256(SHA256(SHA256(password)), salt)
		once := sha256.Sum256(password)
		twice := sha256.Sum256(once[:])
		mask := sha256.Sum256(append(bytes.Clone(twice[:]), salt...))
		defer clear(once[:])
		subtle.XORBytes(mask[:], mask[:], once[:])
		return mask[:]
	}
	return nil
}

// authenticate logs in. It runs inside TLS, to the proven server only: caching_sha2_password sends the
// password itself, there and nowhere else, when the server does not hold its digest in memory.
func (l *link) authenticate(cfg Config, hello greeting, password []byte) error {
	method, salt := hello.method, hello.salt
	if scramble(method, salt, password) == nil {
		method = cachingSHA2 // the server then says what the account wants
	}
	if err := l.write(loginPacket(cfg, method, scramble(method, salt, password))); err != nil {
		return fmt.Errorf("%w: %w", ErrUnreachable, err)
	}
	switched, given := false, false
	for range maxAuthRounds {
		body, err := l.in.packet()
		if err != nil {
			return fmt.Errorf("%w: %w", ErrUnreachable, err)
		}
		if len(body) == 0 {
			return ErrProtocol
		}
		switch body[0] {
		case headOK:
			return l.finished(body)
		case headError:
			return refusal(parseServerError(body))
		case headEOF: // another method, and another salt
			name, rest, ok := bytes.Cut(body[1:], []byte{0})
			if !ok {
				return ErrAuthMethod // the method of before MySQL 4.1
			}
			if switched {
				return ErrProtocol
			}
			switched = true
			method, salt = string(name), bytes.TrimSuffix(rest, []byte{0})
			if method != nativePassword && method != cachingSHA2 {
				return ErrAuthMethod
			}
			if len(salt) != saltBytes {
				return ErrProtocol
			}
			if err := l.write(scramble(method, salt, password)); err != nil {
				return fmt.Errorf("%w: %w", ErrUnreachable, err)
			}
		case headMore:
			if method != cachingSHA2 || len(body) != 2 || given {
				return ErrProtocol
			}
			switch body[1] {
			case 3: // the digest was known: OK follows
			case 4:
				given = true
				secret := append(bytes.Clone(password), 0)
				err := l.write(secret)
				clear(secret)
				if err != nil {
					return fmt.Errorf("%w: %w", ErrUnreachable, err)
				}
			default:
				return ErrProtocol
			}
		default:
			return ErrProtocol
		}
	}
	return ErrProtocol
}

// refusal says when what the target refused is the account itself (class 28).
func refusal(err error) error {
	var server *ServerError
	if errors.As(err, &server) && len(server.State) == 5 && server.State[:2] == "28" {
		return fmt.Errorf("%w: %w", ErrAuthFailed, err)
	}
	return err
}
