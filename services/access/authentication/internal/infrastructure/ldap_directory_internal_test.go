package infrastructure

import (
	"testing"

	"github.com/go-ldap/ldap/v3"
)

// objectGUID is written by AD with its first three groups little-endian: the bytes of
// {3f2504e0-4f89-11d3-9a0c-0305e82c3301} are e0 04 25 3f 89 4f d3 11 9a 0c 03 05 e8 2c 33 01.
func TestStableID_ObjectGUIDInTheFormADWritesIt_EntryUUIDAsItIs(t *testing.T) {
	raw := []byte{0xe0, 0x04, 0x25, 0x3f, 0x89, 0x4f, 0xd3, 0x11, 0x9a, 0x0c, 0x03, 0x05, 0xe8, 0x2c, 0x33, 0x01}
	e := ldap.NewEntry("cn=alice,dc=example,dc=test", nil)
	e.Attributes = []*ldap.EntryAttribute{{Name: "objectGUID", ByteValues: [][]byte{raw}, Values: []string{string(raw)}}}
	if got := stableID("objectGUID", e); got != "3f2504e0-4f89-11d3-9a0c-0305e82c3301" {
		t.Fatalf("objectGUID: %q", got)
	}
	short := ldap.NewEntry("cn=x", nil)
	short.Attributes = []*ldap.EntryAttribute{{Name: "objectGUID", ByteValues: [][]byte{raw[:15]}}}
	if got := stableID("objectGUID", short); got != "" {
		t.Fatalf("a GUID of 15 bytes: %q, want none", got)
	}
	u := ldap.NewEntry("uid=bob,dc=example,dc=test", map[string][]string{"entryUUID": {"7C3E9C3A-1111-4222-8333-444455556666"}})
	if got := stableID("entryUUID", u); got != "7c3e9c3a-1111-4222-8333-444455556666" {
		t.Fatalf("entryUUID: %q", got)
	}
}

// ADR-0176: a passkey's directory account is read again by its stable identifier. The filter value
// is the bytes AD keeps — the inverse of stableID — and nothing in an identifier is read as filter.
func TestIDFilterValue_TheInverseOfStableID_AndNothingIsReadAsFilter(t *testing.T) {
	raw := []byte{0xe0, 0x04, 0x25, 0x3f, 0x89, 0x4f, 0xd3, 0x11, 0x9a, 0x0c, 0x03, 0x05, 0xe8, 0x2c, 0x33, 0x01}
	got, ok := idFilterValue("objectGUID", "3f2504e0-4f89-11d3-9a0c-0305e82c3301")
	want := `\e0\04\25\3f\89\4f\d3\11\9a\0c\03\05\e8\2c\33\01`
	if !ok || got != want {
		t.Fatalf("objectGUID: %q %v, want %q", got, ok, want)
	}
	e := ldap.NewEntry("cn=alice", nil)
	e.Attributes = []*ldap.EntryAttribute{{Name: "objectGUID", ByteValues: [][]byte{raw}}}
	if back, _ := idFilterValue("objectGUID", stableID("objectGUID", e)); back != want {
		t.Fatalf("round trip: %q", back)
	}
	for _, bad := range []string{"", "3f2504e0-4f89-11d3-9a0c", "3f2504e0-4f89-11d3-9a0c-0305e82c330z", "3f2504e0x4f89-11d3-9a0c-0305e82c3301", "*", "3f2504e0-4f89-11d3-9a0c-0305e82c3301)(cn=*"} {
		if v, ok := idFilterValue("objectGUID", bad); ok {
			t.Fatalf("objectGUID %q gave %q", bad, v)
		}
	}
	if v, ok := idFilterValue("entryUUID", "7c3e9c3a-1111-4222-8333-444455556666"); !ok || v != "7c3e9c3a-1111-4222-8333-444455556666" {
		t.Fatalf("entryUUID: %q %v", v, ok)
	}
	if v, ok := idFilterValue("entryUUID", "*)(uid=*"); !ok || v != `\2a\29\28uid=\2a` {
		t.Fatalf("an identifier with filter in it: %q %v", v, ok)
	}
	for _, bad := range []string{"", string(make([]byte, 65))} {
		if _, ok := idFilterValue("entryUUID", bad); ok {
			t.Fatalf("entryUUID of %d bytes accepted", len(bad))
		}
	}
}

// What a directory says of a disabled account: AD's ACCOUNTDISABLE bit, OpenLDAP's permanent ppolicy
// lock, 389-DS's nsAccountLock — and a userAccountControl it cannot read counts as disabled. A lock
// for a time, which anybody causes with wrong passwords, is a lock, not a disabling (ADR-0229 §12).
func TestDisabled_EachDirectorysFlag_AndAnUnreadableOneIsDisabled(t *testing.T) {
	for attrs, want := range map[string]bool{
		"":                                     false,
		"userAccountControl=512":               false,
		"userAccountControl=514":               true,
		"userAccountControl=66050":             true,
		"userAccountControl=66048":             false,
		"userAccountControl=x":                 true,
		"pwdAccountLockedTime=000001010000Z":   true,
		"pwdAccountLockedTime=20261223120000Z": false,
		"nsAccountLock=TRUE":                   true,
		"nsAccountLock=false":                  false,
	} {
		values := map[string][]string{"cn": {"alice"}}
		if attrs != "" {
			for i := range attrs {
				if attrs[i] == '=' {
					values[attrs[:i]] = []string{attrs[i+1:]}
					break
				}
			}
		}
		if got := disabled(ldap.NewEntry("cn=alice", values)); got != want {
			t.Fatalf("%q: %v, want %v", attrs, got, want)
		}
		if got := locked(ldap.NewEntry("cn=alice", values)); got != (values["pwdAccountLockedTime"] != nil) {
			t.Fatalf("%q: locked %v", attrs, got)
		}
	}
}
