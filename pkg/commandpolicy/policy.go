// Package commandpolicy defines the SSH command policy of an account, shared by Password Vault,
// Session Broker and SSH Proxy (ADR-0228). It is a guardrail against mistakes, not a security
// boundary: a determined operator gets around it with a script, an alias or an interpreter.
package commandpolicy

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

const (
	MaxRules     = 64
	MaxWords     = 8
	MaxWordBytes = 64
)

var ErrInvalidPolicy = errors.New("invalid SSH command policy")

// Outcome is what happens to a command. The most severe one of a line applies to the line.
type Outcome string

const (
	Allow Outcome = "allow"
	Alert Outcome = "alert"
	// Review needs another person's decision. It is not enforced yet (ADR-0228, increment c), so
	// a policy that holds it is refused everywhere rather than read as something else.
	Review Outcome = "review"
	Deny   Outcome = "deny"
)

func (o Outcome) severity() int {
	switch o {
	case Allow:
		return 1
	case Alert:
		return 2
	case Review:
		return 3
	case Deny:
		return 4
	}
	return 0
}

// MoreSevere reports whether o wins over other.
func (o Outcome) MoreSevere(other Outcome) bool { return o.severity() > other.severity() }

// Rule names a program, without its path, and optionally its first words: "systemctl stop".
type Rule struct {
	Program string   `json:"program"`
	Words   []string `json:"words"`
	Outcome Outcome  `json:"outcome"`
}

// Policy is the ordered rules of an account and the outcome of a command that none of them names.
// The zero value is the empty policy: nothing is judged.
type Policy struct {
	Default Outcome `json:"default"`
	Rules   []Rule  `json:"rules"`
}

// Empty reports whether the policy changes nothing: no rule, and everything allowed by default.
func (p Policy) Empty() bool {
	return len(p.Rules) == 0 && (p.Default == "" || p.Default == Allow)
}

// Blocking reports whether the policy can refuse a line. The terminal then only takes the keys the
// proxy can follow.
func (p Policy) Blocking() bool {
	if p.Default == Deny || p.Default == Review {
		return true
	}
	for _, r := range p.Rules {
		if r.Outcome == Deny || r.Outcome == Review {
			return true
		}
	}
	return false
}

// Normalized validates the policy and returns a copy of it with its default written out. The order
// of the rules is kept: a refusal cites the rank of its rule.
func (p Policy) Normalized() (Policy, error) {
	out := Policy{Default: p.Default, Rules: make([]Rule, 0, len(p.Rules))}
	switch p.Default {
	case "":
		out.Default = Allow
	case Allow, Deny:
	default:
		return Policy{}, fmt.Errorf("%w: the default must be allow or deny", ErrInvalidPolicy)
	}
	if len(p.Rules) > MaxRules {
		return Policy{}, fmt.Errorf("%w: at most %d rules", ErrInvalidPolicy, MaxRules)
	}
	seen := make(map[string]struct{}, len(p.Rules))
	for i, r := range p.Rules {
		if err := r.validate(); err != nil {
			return Policy{}, fmt.Errorf("%w: rule %d: %v", ErrInvalidPolicy, i+1, err)
		}
		key := r.String()
		if _, ok := seen[key]; ok {
			return Policy{}, fmt.Errorf("%w: rule %d repeats an earlier one", ErrInvalidPolicy, i+1)
		}
		seen[key] = struct{}{}
		out.Rules = append(out.Rules, Rule{Program: r.Program, Words: append([]string{}, r.Words...), Outcome: r.Outcome})
	}
	return out, nil
}

// String is the command the rule names.
func (r Rule) String() string { return strings.Join(append([]string{r.Program}, r.Words...), " ") }

func (r Rule) validate() error {
	if !validProgram(r.Program) {
		return fmt.Errorf("the program must be a name of 1 to %d letters, digits or . _ + -, without its path", MaxWordBytes)
	}
	if len(r.Words) > MaxWords {
		return fmt.Errorf("at most %d words after the program", MaxWords)
	}
	for _, w := range r.Words {
		if strings.HasPrefix(w, "-") {
			return errors.New("options are not compared: a word may not start with -")
		}
		if !plain(w, "._+-@:/=,%") {
			return fmt.Errorf("a word must be 1 to %d letters, digits or . _ + - @ : / = , %%", MaxWordBytes)
		}
	}
	switch r.Outcome {
	case Allow, Alert, Deny:
		return nil
	case Review:
		return errors.New("review is not available yet")
	}
	return errors.New("the outcome must be allow, alert or deny")
}

func validProgram(name string) bool {
	if name == "[" || name == ":" {
		return true
	}
	return plain(name, "._+-") && name[0] != '-'
}

func plain(s, punctuation string) bool {
	if s == "" || len(s) > MaxWordBytes {
		return false
	}
	for _, c := range []byte(s) {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte(punctuation, c) >= 0) {
			return false
		}
	}
	return true
}

// Digest returns a stable SHA-256 of the normalized policy, order of the rules included.
func (p Policy) Digest() (string, error) {
	normalized, err := p.Normalized()
	if err != nil {
		return "", err
	}
	raw, err := json.Marshal(normalized)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:]), nil
}
