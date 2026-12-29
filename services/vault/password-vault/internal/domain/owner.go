package domain

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaxOwnerLength bounds the owner of an account, in characters (ADR-0127).
const MaxOwnerLength = 128

// ErrBadOwner: the owner is too long, holds a character that does not print, or blanks around it.
var ErrBadOwner = errors.New("the owner of an account is at most 128 printable characters, without blanks around")

// CheckOwner refuses what a screen or a log could not show as one line of plain text: a control
// character, or one that reorders or hides its neighbours. Empty: nobody is named.
func CheckOwner(owner string) error {
	if !utf8.ValidString(owner) || utf8.RuneCountInString(owner) > MaxOwnerLength || owner != strings.TrimSpace(owner) {
		return ErrBadOwner
	}
	for _, r := range owner {
		if !unicode.IsPrint(r) {
			return ErrBadOwner
		}
	}
	return nil
}
