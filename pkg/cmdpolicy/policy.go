// Package cmdpolicy defines the command policy of an SSH account (ADR-0228), shared by the
// Password Vault, the Session Broker and the SSH Proxy. It is a guard-rail against mistakes, not a
// security boundary: an operator who means to can go round it.
//
// This package only describes and validates a policy; reading a command line, with the shell parser
// it needs, is the business of the judge package.
package cmdpolicy

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// MaxRules bounds the rules of one policy.
	MaxRules = 64
	// MaxRuleWords bounds the words of a rule: the program and its first words.
	MaxRuleWords = 8
	// MaxRuleBytes bounds the text of a rule.
	MaxRuleBytes = 200
)

// ErrInvalidPolicy is a policy that cannot be stored nor applied; its text says why.
var ErrInvalidPolicy = errors.New("invalid SSH command policy")

// Outcome is what a policy decides for a command.
type Outcome string

const (
	Allow Outcome = "allow"
	Alert Outcome = "alert"
	// Review holds the line until another person approves it (ADR-0228 § 8).
	Review Outcome = "review"
	Deny   Outcome = "deny"
)

// Severity orders the outcomes: the most severe wins.
func (o Outcome) Severity() int {
	switch o {
	case Alert:
		return 1
	case Review:
		return 2
	case Deny:
		return 3
	}
	return 0
}

// Rule names a program, and its first words if need be ("reboot", "systemctl stop"), and what
// becomes of a command that is one of them.
type Rule struct {
	Command string  `json:"command"`
	Outcome Outcome `json:"outcome"`
}

// Program is the program the rule names.
func (r Rule) Program() string {
	program, _, _ := strings.Cut(r.Command, " ")
	return program
}

// Policy is the command policy of an account. Otherwise is the outcome of a command that no rule
// names: "deny" makes the policy the list of what is permitted. The zero value is no policy.
type Policy struct {
	Rules     []Rule  `json:"rules"`
	Otherwise Outcome `json:"otherwise"`
}

// Normalized validates the policy and returns its canonical form. The order of the rules is kept:
// the audit names a rule by its rank.
func (p Policy) Normalized() (Policy, error) {
	if len(p.Rules) > MaxRules {
		return Policy{}, fmt.Errorf("%w: at most %d rules", ErrInvalidPolicy, MaxRules)
	}
	out := Policy{Rules: make([]Rule, 0, len(p.Rules)), Otherwise: p.Otherwise}
	switch p.Otherwise {
	case "":
		out.Otherwise = Allow
	case Allow, Deny:
	default:
		return Policy{}, fmt.Errorf("%w: otherwise is %q or %q", ErrInvalidPolicy, Allow, Deny)
	}
	seen := make(map[string]int, len(p.Rules))
	for i, r := range p.Rules {
		command, err := normalizeCommand(r.Command)
		if err != nil {
			return Policy{}, fmt.Errorf("%w: rule %d: %v", ErrInvalidPolicy, i+1, err)
		}
		switch r.Outcome {
		case Allow, Alert, Review, Deny:
		default:
			return Policy{}, fmt.Errorf("%w: rule %d: the outcome is %q, %q, %q or %q", ErrInvalidPolicy, i+1, Allow, Alert, Review, Deny)
		}
		if first, ok := seen[command]; ok {
			return Policy{}, fmt.Errorf("%w: rules %d and %d name the same command", ErrInvalidPolicy, first, i+1)
		}
		seen[command] = i + 1
		out.Rules = append(out.Rules, Rule{Command: command, Outcome: r.Outcome})
	}
	return out, nil
}

// normalizeCommand refuses what could never match a command, rather than storing a rule that
// protects nothing: a path, a quote, an option, a pattern.
func normalizeCommand(raw string) (string, error) {
	if len(raw) > MaxRuleBytes {
		return "", fmt.Errorf("a command is at most %d bytes", MaxRuleBytes)
	}
	if !utf8.ValidString(raw) {
		return "", errors.New("a command is valid UTF-8 text")
	}
	for _, r := range raw {
		if r != ' ' && !unicode.IsGraphic(r) || unicode.IsSpace(r) && r != ' ' {
			return "", errors.New("a command holds no control character, and only ordinary spaces")
		}
	}
	words := strings.Fields(raw)
	if len(words) == 0 {
		return "", errors.New("a command names a program")
	}
	if len(words) > MaxRuleWords {
		return "", fmt.Errorf("a command is at most %d words", MaxRuleWords)
	}
	for i, w := range words {
		if i == 0 && w == "[" {
			continue
		}
		if strings.ContainsAny(w, "'\"`\\$;|&<>(){}*?[]!#") {
			return "", fmt.Errorf("%q holds a character of the shell: write the plain word, there are no patterns", w)
		}
		if strings.HasPrefix(w, "-") {
			return "", fmt.Errorf("%q is an option: options are not compared", w)
		}
	}
	if strings.Contains(words[0], "/") {
		return "", fmt.Errorf("%q is a path: name the program alone, it is recognized under any path", words[0])
	}
	if strings.Contains(words[0], "=") {
		return "", fmt.Errorf("%q is an assignment, not a program", words[0])
	}
	return strings.Join(words, " "), nil
}

// Reviews says whether a rule holds a line for another person.
func (p Policy) Reviews() bool {
	return slices.ContainsFunc(p.Rules, func(r Rule) bool { return r.Outcome == Review })
}

// Blocking says whether the policy can refuse a line. Under such a policy the proxy withholds the
// keys it cannot follow, and refuses a line it cannot read (ADR-0228 § 4).
func (p Policy) Blocking() bool {
	if p.Otherwise.Severity() >= Review.Severity() {
		return true
	}
	for _, r := range p.Rules {
		if r.Outcome.Severity() >= Review.Severity() {
			return true
		}
	}
	return false
}

// Inert says whether the policy changes nothing to a session: no command is refused nor signalled.
func (p Policy) Inert() bool {
	if p.Blocking() {
		return false
	}
	for _, r := range p.Rules {
		if r.Outcome != Allow {
			return false
		}
	}
	return true
}

// Clone returns a policy that shares nothing with p.
func (p Policy) Clone() Policy {
	return Policy{Rules: append([]Rule{}, p.Rules...), Otherwise: p.Otherwise}
}

// Digest is the SHA-256 of the canonical policy, the order of its rules included.
func (p Policy) Digest() (string, error) {
	normalized, err := p.Normalized()
	if err != nil {
		return "", err
	}
	raw, err := json.Marshal(normalized)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}
