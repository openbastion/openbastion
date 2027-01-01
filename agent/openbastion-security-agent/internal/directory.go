package internal

import (
	"strconv"
	"strings"

	"github.com/openbastion/openbastion/pkg/agentlink/hostevents"
)

// readDirectory reads what dscl of macOS writes of the accounts and of the groups: records that a line with
// a dash separates, each attribute on a line, or on the ones after it, which a space begins.
func readDirectory(users, groups []byte) ([]account, []accountGroup) {
	var accounts []account
	for _, r := range records(users) {
		a := account{name: r["RecordName"][0], uid: r["UniqueID"][0], gid: r["PrimaryGroupID"][0], home: r["NFSHomeDirectory"][0]}
		// nobody has the number -2, which no event holds: it is 4294967294 for the system.
		if n, err := strconv.ParseInt(a.uid, 10, 64); err == nil && hostevents.ValidAccount(a.name) {
			a.uid = strconv.FormatUint(uint64(uint32(n)), 10)
			accounts = append(accounts, a)
		}
	}
	var list []accountGroup
	for _, r := range records(groups) {
		list = append(list, accountGroup{name: r["RecordName"][0], gid: r["PrimaryGroupID"][0], members: r["GroupMembership"]})
	}
	return accounts, list
}

// record gives the values of an attribute. Each has one at least, be it empty.
type record map[string][]string

func records(text []byte) []record {
	fresh := func() record {
		return record{"RecordName": {""}, "UniqueID": {""}, "PrimaryGroupID": {""}, "NFSHomeDirectory": {""}, "GroupMembership": {""}}
	}
	var out []record
	r, attribute := fresh(), ""
	for line := range strings.Lines(string(text) + "-\n") {
		line = strings.TrimRight(line, "\n")
		if line == "-" {
			if r["RecordName"][0] != "" {
				out = append(out, r)
			}
			r, attribute = fresh(), ""
			continue
		}
		values := line
		if !strings.HasPrefix(line, " ") {
			attribute, values, _ = strings.Cut(line, ":")
			attribute = attribute[strings.LastIndex(attribute, ":")+1:]
		}
		for _, v := range strings.Fields(values) {
			if was := r[attribute]; len(was) == 1 && was[0] == "" {
				r[attribute] = []string{v}
			} else {
				r[attribute] = append(was, v)
			}
		}
	}
	return out
}
