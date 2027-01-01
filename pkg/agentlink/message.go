// Package agentlink is what the agent of a remote site and Agent Control say to each other, and how a
// proxy asks for a connection through them (ADR-0250).
//
// A link is one TLS connection the agent opened. It waits; when a target is asked for, it becomes the
// tunnel to that target, for as long as it lasts, and the agent opens another. Nothing is multiplexed.
package agentlink

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"
	"unicode"
)

const (
	// LinkProtocol and EnrollProtocol are the TLS protocols (ALPN) of the public port: a link needs a
	// registered key, an enrolment a token.
	LinkProtocol   = "openbastion-agent/1"
	EnrollProtocol = "openbastion-agent-enroll/1"

	// MaxMessage bounds a control message, in bytes.
	MaxMessage = 4 << 10
	// WaitingLinks is how many links an agent keeps waiting on each instance of Agent Control.
	WaitingLinks = 4
	// MaxTunnels bounds the tunnels of one agent.
	MaxTunnels = 256
	// MaxAgents bounds the agents of one site.
	MaxAgents = 8

	// Heartbeat is how often a waiting link is asked for a sign of life.
	Heartbeat = 20 * time.Second
	// AnswerTimeout bounds the answer to a sign of life, and each step of a handshake.
	AnswerTimeout = 10 * time.Second
	// OpenTimeout bounds the opening of a tunnel, from the request to the target's answer.
	OpenTimeout = 10 * time.Second
	// ConnectTimeout is what whoever asks for a tunnel waits at least: Agent Control answers first.
	ConnectTimeout = OpenTimeout + 5*time.Second
	// SilenceTimeout is when an agent gives up a waiting link that is no longer asked anything.
	SilenceTimeout = 3 * Heartbeat
)

// The types of a Message.
const (
	TypeEnroll   = "enroll"   // agent: Token, Version, Arch
	TypeEnrolled = "enrolled" // Agent Control: Site, Agent
	TypeHello    = "hello"    // agent: Run, Version, Arch
	TypeWelcome  = "welcome"  // Agent Control: Instance, Instances
	TypePing     = "ping"     // Agent Control: Instances
	TypePong     = "pong"     // agent
	TypeOpen     = "open"     // Agent Control: Tunnel, Host, Port
	TypeOpened   = "opened"   // agent: the tunnel's bytes follow
	TypeRefused  = "refused"  // either side: Category
	TypeFailed   = "failed"   // agent: the target did not answer
)

// The categories of a refusal by Agent Control.
const (
	RefusedToken    = "token"    // unknown, used, expired, or the agent was revoked
	RefusedKey      = "key"      // this key belongs to another agent
	RefusedFull     = "full"     // the agent has enough waiting links here
	RefusedReplaced = "replaced" // another process holds the same key
	RefusedBusy     = "busy"     // try again
	RefusedInvalid  = "invalid"
)

// The categories of a refusal by an agent, besides those of pkg/targetdial.
const (
	RefusedNotAllowed = "not_allowed_by_site" // its local list does not permit the address and the port
	RefusedTooMany    = "too_many_tunnels"
)

// Message is one control message: a length on two bytes, then JSON. Which fields count depends on Type.
type Message struct {
	Type string `json:"type"`

	Token   string `json:"token,omitempty"`
	Site    string `json:"site,omitempty"`
	Agent   string `json:"agent,omitempty"`
	Version string `json:"version,omitempty"`
	Arch    string `json:"arch,omitempty"`
	// Run is drawn by each process of an agent: two of them with one key are told apart by it.
	Run string `json:"run,omitempty"`

	// Instance names the instance of Agent Control that answered, and Instances says how many there are.
	Instance  string `json:"instance,omitempty"`
	Instances int    `json:"instances,omitempty"`

	// Tunnel is a number without meaning outside the two logs: not a session, an account or a person.
	Tunnel string `json:"tunnel,omitempty"`
	Host   string `json:"host,omitempty"`
	Port   int    `json:"port,omitempty"`

	Category string `json:"category,omitempty"`
}

// ErrMessage is a message that cannot be read: too long, not JSON, or without a type.
var ErrMessage = errors.New("agentlink: unreadable control message")

// Write sends m in one write.
func Write(w io.Writer, m Message) error {
	body, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if len(body) > MaxMessage {
		return fmt.Errorf("%w: %d bytes", ErrMessage, len(body))
	}
	_, err = w.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(body))), body...))
	return err
}

// Read takes one message from r, and not one byte more: what follows may be the tunnel's.
func Read(r io.Reader) (Message, error) {
	var size [2]byte
	if _, err := io.ReadFull(r, size[:]); err != nil {
		return Message{}, err
	}
	n := binary.BigEndian.Uint16(size[:])
	if n == 0 || n > MaxMessage {
		return Message{}, fmt.Errorf("%w: %d bytes", ErrMessage, n)
	}
	body := make([]byte, n)
	if _, err := io.ReadFull(r, body); err != nil {
		return Message{}, err
	}
	var m Message
	if err := json.Unmarshal(body, &m); err != nil || m.Type == "" {
		return Message{}, ErrMessage
	}
	return m, nil
}

var siteRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// ValidName says whether s can name a site, or an agent in its site.
func ValidName(s string) bool { return siteRE.MatchString(s) }

// Printable is s as a log or a screen may show it: what an agent says of itself is not trusted.
func Printable(s string, limit int) string {
	s = strings.Map(func(r rune) rune {
		if r > unicode.MaxASCII || !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, s)
	if len(s) > limit {
		s = s[:limit]
	}
	return s
}
