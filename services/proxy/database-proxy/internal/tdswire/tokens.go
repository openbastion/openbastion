package tdswire

import (
	"encoding/binary"
	"unicode/utf16"
)

const (
	tokenReturnStatus = 0x79
	tokenReturnValue  = 0xac
	tokenError        = 0xaa
	tokenFeatures     = 0xae
	tokenChange       = 0xe3
	tokenDone         = 0xfd
	tokenDoneProc     = 0xfe

	changePacketSize = 4
	changeBegin      = 8
	changeCommit     = 9
	changeRollback   = 10
	changeReset      = 18

	doneMore      = 0x01
	doneError     = 0x02
	doneAttention = 0x20
	doneInBatch   = 0x80

	typeIntN = 0x26
)

// Error is what a client is told of a refusal of the bastion.
type Error struct {
	Number  int32
	Message string
	// Fatal: the connection ends with it.
	Fatal bool
}

func (e *Error) Error() string { return e.Message }

// The numbers of errors, which clients look at.
const (
	NumberBastion       = 50000
	NumberLogin         = 18456
	NumberNotPrepared   = 8179
	severityUser        = 16
	severityFatal       = 20
	maxMessageUTF16     = 2000
	serverInItsMessages = "OpenBastion"
)

func refusal(message string) *Error {
	return &Error{Number: NumberLogin, Message: message, Fatal: true}
}

func appendUTF16(b []byte, s string) []byte {
	for _, unit := range utf16.Encode([]rune(s)) {
		b = binary.LittleEndian.AppendUint16(b, unit)
	}
	return b
}

// shortText is a text whose length, in characters, takes a byte.
func shortText(s string) []byte {
	p := appendUTF16(nil, s)
	return append([]byte{byte(len(p) / 2)}, p...)
}

func sized(token byte, body []byte) []byte {
	return append(binary.LittleEndian.AppendUint16([]byte{token}, uint16(len(body))), body...)
}

func change(kind byte, after, before []byte) []byte {
	return sized(tokenChange, append(append([]byte{kind}, after...), before...))
}

// Token is the error, as a client reads it.
func (e *Error) Token() []byte {
	severity := byte(severityUser)
	if e.Fatal {
		severity = severityFatal
	}
	b := binary.LittleEndian.AppendUint32(nil, uint32(e.Number))
	message := appendUTF16(nil, e.Message)
	message = message[:min(len(message), 2*maxMessageUTF16)]
	b = append(b, 1, severity)
	b = binary.LittleEndian.AppendUint16(b, uint16(len(message)/2))
	b = append(b, message...)
	b = append(b, shortText(serverInItsMessages)...)
	b = append(b, 0)                           // no procedure
	b = binary.LittleEndian.AppendUint32(b, 1) // its line
	return sized(tokenError, b)
}

func done(kind, status byte) []byte { return append([]byte{kind, status}, make([]byte, 11)...) }

// Done ends the answer to a message of a kind. failed: what it asked did not run.
func Done(kind byte, failed bool) []byte {
	status := byte(0)
	if failed {
		status = doneError
	}
	if kind == KindCall {
		return done(tokenDoneProc, status)
	}
	return done(tokenDone, status)
}

// Attention says that what the client asked to stop is stopped.
func Attention() []byte { return done(tokenDone, doneAttention) }

// Follow says, in tokens whose last DONE starts at final, that another answer follows.
func Follow(tokens []byte, final int) { tokens[final+1] |= doneMore | doneInBatch }

// WasReset says that the connection is as new.
func WasReset() []byte { return change(changeReset, []byte{0}, []byte{0}) }

// nobody is the number of a transaction that is only the client's.
var nobody = []byte{8, 1, 0, 0, 0, 0, 0, 0, 0}

// Began and Ended tell a client of a transaction that the target has not.
func Began() []byte { return change(changeBegin, nobody, []byte{0}) }

func Ended(committed bool) []byte {
	kind := byte(changeRollback)
	if committed {
		kind = changeCommit
	}
	return change(kind, []byte{0}, nobody)
}

// Handle gives a client the number of what it prepared, under the name that it chose.
func Handle(name string, number int32) []byte {
	b := append([]byte{tokenReturnValue, 0, 0}, shortText(name)...)
	b = append(b, 1, 0, 0, 0, 0, 0, 0, typeIntN, 4, 4)
	return binary.LittleEndian.AppendUint32(b, uint32(number))
}

// Status is what a call returns.
func Status() []byte { return []byte{tokenReturnStatus, 0, 0, 0, 0} }
