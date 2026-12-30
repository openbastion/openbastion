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

// CheckOwner refuses what is not a line of text. Empty: nobody is named.
func CheckOwner(owner string) error {
	if !IsLine(owner, MaxOwnerLength) {
		return ErrBadOwner
	}
	return nil
}

// IsLine says whether s is one line of plain text, of at most max characters and without blanks around:
// no control character, nor one that reorders or hides its neighbours on a screen or in a log.
func IsLine(s string, max int) bool {
	return utf8.ValidString(s) && utf8.RuneCountInString(s) <= max && s == strings.TrimSpace(s) &&
		!strings.ContainsFunc(s, func(r rune) bool { return !unicode.IsPrint(r) })
}
