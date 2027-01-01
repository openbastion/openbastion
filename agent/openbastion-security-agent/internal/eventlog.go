package internal

import (
	"encoding/binary"
	"encoding/xml"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/openbastion/openbastion/pkg/agentlink/hostevents"
)

// The logs of Windows. Only its security service writes in the first, which an account reads as a member of
// Event Log Readers. Any user may write in the second: each event there says who wrote it.
const (
	securityLog = "Security"
	sshLog      = "OpenSSH/Operational"
)

// What is read of the first: who entered by the network (3), by a desktop (10) or took one up again (7), and
// what became of the accounts, of the groups, of this log and of what Windows records.
const securityQuery = `(EventID=1102 or EventID=4719 or EventID=4720 or EventID=4722 or EventID=4724 or EventID=4725 or EventID=4726 or ` +
	`EventID=4728 or EventID=4729 or EventID=4732 or EventID=4733 or EventID=4756 or EventID=4757 or EventID=4781)`

const securityLogins = `(EventID=4624 or EventID=4625)`
const loginTypes = `(Data[@Name='LogonType']=3 or Data[@Name='LogonType']=7 or Data[@Name='LogonType']=10)`

// eventQuery selects the entries of a log after a number, as Windows wants it.
func eventQuery(log string, after int64) string {
	selects := []string{"]]"}
	if log == securityLog {
		selects = []string{" and " + securityQuery + "]]", " and " + securityLogins + "] and EventData[" + loginTypes + "]]"}
	}
	var out strings.Builder
	out.WriteString(`<QueryList><Query Id="0">`)
	for _, rest := range selects {
		fmt.Fprintf(&out, `<Select Path="%s">*[System[EventRecordID&gt;%d%s</Select>`, log, after, rest)
	}
	out.WriteString(`</Query></QueryList>`)
	return out.String()
}

// windowsEvent is an entry as Windows gives it.
type windowsEvent struct {
	System struct {
		Provider struct {
			Name string `xml:"Name,attr"`
		}
		EventID     int
		TimeCreated struct {
			SystemTime string `xml:"SystemTime,attr"`
		}
		EventRecordID int64
		Security      struct {
			UserID string `xml:"UserID,attr"`
		}
	}
	EventData struct {
		Data []struct {
			Name  string `xml:"Name,attr"`
			Value string `xml:",chardata"`
		}
	}
}

func (e windowsEvent) data(name string) string {
	for _, d := range e.EventData.Data {
		if d.Name == name {
			return strings.TrimSpace(d.Value)
		}
	}
	return ""
}

// windowsNames tells the names of this host.
type windowsNames struct {
	computer string                            // its own
	account  func(sid string) (string, string) // the domain and the name of an identity, or nothing
}

var recordNumber = regexp.MustCompile(`<EventRecordID>(\d+)</EventRecordID>`)

// readWindowsEvent gives the entry of a log of Windows, and its number. One that is not understood is one
// more of those that are counted.
func (n windowsNames) read(log string, text []byte) (item, error) {
	var e windowsEvent
	at := time.Time{}
	err := xml.Unmarshal(text, &e)
	if err == nil {
		at, err = time.Parse(time.RFC3339Nano, e.System.TimeCreated.SystemTime)
	}
	if err != nil { // a text that XML does not allow, put there by whoever connects
		m := recordNumber.FindSubmatch(text)
		if m == nil {
			return item{}, fmt.Errorf("an event without a number: %w", err)
		}
		number, _ := strconv.ParseInt(string(m[1]), 10, 64)
		if at.IsZero() {
			at = time.Now().UTC()
		}
		return item{number, entry{At: at, Fact: &hostevents.Event{Program: log}}}, nil
	}
	out := entry{At: at.UTC()}
	if log == sshLog {
		out.Identifier, out.Message, out.System = e.data("process"), e.data("payload"), e.System.Security.UserID == "S-1-5-18"
		return item{e.System.EventRecordID, out}, nil
	}
	out.Passed = true
	if event, as := n.security(e); as != ofNoInterest {
		out.Passed = false
		if out.As = as; as == notUnderstood || !understood(event, at) {
			event, out.As = hostevents.Event{Program: log}, notUnderstood
		}
		out.Fact = &event
	}
	return item{e.System.EventRecordID, out}, nil
}

// understood says whether the event is one, once it has the dates the collector gives it.
func understood(e hostevents.Event, at time.Time) bool {
	e.At = at
	switch e.Kind {
	case hostevents.KindRemoteFailed:
		e.Until, e.Count = at, 1
	case hostevents.KindLost:
		e.Until = at
	}
	return e.Validate() == nil
}

const yes = "%%1842"

// security gives the event of an entry of the Security log, without its date.
func (n windowsNames) security(e windowsEvent) (hostevents.Event, meaning) {
	none := hostevents.Event{}
	target := n.name(e.data("TargetDomainName"), e.data("TargetUserName"))
	switch e.System.EventID {
	case 4624:
		event := hostevents.Event{Kind: hostevents.KindRemote, Account: target, Address: hostevents.Address(e.data("IpAddress"))}
		if event.Address == "" { // sshd's own, which says more in its log, or a service
			return none, ofNoInterest
		}
		local := event.Address == "127.0.0.1" || event.Address == "::1"
		// Who is an administrator enters twice at once: with all their rights, and with less.
		if linked := e.data("TargetLinkedLogonId"); linked != "" && linked != "0x0" && e.data("ElevatedToken") != yes {
			return none, ofNoInterest
		}
		switch e.data("LogonType") {
		case "7": // the same unlocks the screen of this host
			if local {
				return none, ofNoInterest
			}
			fallthrough
		case "10":
			event.Method = "rdp"
			return event, oneEvent
		}
		// By the network, who is no administrator opens a share, and a computer does what it does all day.
		if local || e.data("ElevatedToken") != yes || strings.HasSuffix(event.Account, "$") {
			return none, ofNoInterest
		}
		event.Method = "network"
		return event, oneFailure // grouped by the minute, as failures are
	case 4625:
		event := hostevents.Event{Kind: hostevents.KindRemoteFailed, Method: "network", Address: hostevents.Address(e.data("IpAddress"))}
		if event.Address == "" {
			return none, ofNoInterest
		}
		if e.data("LogonType") == "10" {
			event.Method = "rdp"
		}
		// What was typed where no account has that name may be a password.
		if why := strings.ToLower(e.data("SubStatus")); nameExists[why] || nameExists[strings.ToLower(e.data("Status"))] {
			event.Account = target
		}
		return event, oneFailure
	case 1102:
		return hostevents.Event{Kind: hostevents.KindLost, Reason: hostevents.LostJournal}, oneEvent
	case 4719:
		return recording(e)
	case 4781:
		old, now := n.name(e.data("TargetDomainName"), e.data("OldTargetUserName")), n.name(e.data("TargetDomainName"), e.data("NewTargetUserName"))
		return hostevents.Event{Kind: hostevents.KindAccountRenamed, Account: now, Target: old, UID: lastOf(e.data("TargetSid"))}, oneEvent
	case 4728, 4732, 4756, 4729, 4733, 4757:
		group := e.data("TargetSid")
		if lastOf(group) != nil && *lastOf(group) == 513 && strings.HasPrefix(group, "S-1-5-21-") { // every account is in it
			return none, ofNoInterest
		}
		event := hostevents.Event{Kind: hostevents.KindGroupJoined, Account: n.identity(e.data("MemberSid")), Target: n.name(e.data("TargetDomainName"), e.data("TargetUserName"))}
		if id := e.System.EventID; id == 4729 || id == 4733 || id == 4757 {
			event.Kind = hostevents.KindGroupLeft
		}
		return event, oneEvent
	}
	kind, known := map[int]string{4720: hostevents.KindAccountAdded, 4722: hostevents.KindAccountEnabled, 4724: hostevents.KindPasswordReset,
		4725: hostevents.KindAccountDisabled, 4726: hostevents.KindAccountRemoved}[e.System.EventID]
	if !known {
		return none, ofNoInterest
	}
	event := hostevents.Event{Kind: kind, Account: target}
	if kind != hostevents.KindAccountRemoved {
		event.UID = lastOf(e.data("TargetSid"))
	}
	return event, oneEvent
}

// nameExists: why Windows refused a login whose account exists.
var nameExists = map[string]bool{
	"0xc000006a": true, // a wrong password
	"0xc000006e": true, // a restriction of the account
	"0xc000006f": true, // at this hour
	"0xc0000070": true, // from there
	"0xc0000071": true, // its password expired
	"0xc0000072": true, // disabled
	"0xc000015b": true, // not this way
	"0xc0000193": true, // it expired
	"0xc0000224": true, // its password must be changed
	"0xc0000234": true, // locked
}

// recording says that Windows no longer records what this agent reads, or does again.
func recording(e windowsEvent) (hostevents.Event, meaning) {
	event := hostevents.Event{Kind: hostevents.KindWatchStarted}
	switch strings.ToLower(strings.Trim(e.data("SubcategoryGuid"), "{}")) {
	case "0cce9215-69ae-11d9-bed3-505054503030":
		event.Watch = hostevents.WatchLogins
	case "0cce9235-69ae-11d9-bed3-505054503030", "0cce9237-69ae-11d9-bed3-505054503030":
		event.Watch = hostevents.WatchAccounts
	default:
		return hostevents.Event{}, ofNoInterest
	}
	changes := e.data("AuditPolicyChanges")
	switch {
	case strings.Contains(changes, "%%8448") || strings.Contains(changes, "%%8450"): // successes, failures: removed
		event.Kind = hostevents.KindWatchStopped
	case !strings.Contains(changes, "%%8449") && !strings.Contains(changes, "%%8451"):
		return hostevents.Event{}, ofNoInterest
	}
	return event, oneEvent
}

// name is that of an account or a group: alone when it is this host's own.
func (n windowsNames) name(domain, name string) string {
	netbios := n.computer[:min(len(n.computer), 15)]
	if domain == "" || domain == "-" || strings.EqualFold(domain, "Builtin") || strings.EqualFold(domain, netbios) || strings.Contains(name, "@") {
		return name
	}
	return domain + `\` + name
}

// identity names a member, or gives its number when it has no name any more.
func (n windowsNames) identity(sid string) string {
	if domain, name := n.account(sid); name != "" {
		return n.name(domain, name)
	}
	return sid
}

// directoryEntry finds a name in what Windows says of a directory, FILE_ID_BOTH_DIR_INFO one after another, and
// gives when the system last changed that file.
func directoryEntry(text []byte, name string) (time.Time, bool) {
	for len(text) >= 104 {
		long := int(binary.LittleEndian.Uint32(text[60:]))
		if long < 0 || long > len(text)-104 {
			break
		}
		units := make([]uint16, long/2)
		for i := range units {
			units[i] = binary.LittleEndian.Uint16(text[104+2*i:])
		}
		if strings.EqualFold(string(utf16.Decode(units)), name) {
			const since1601 = 116444736000000000 // to 1970, in tenths of microseconds
			return time.Unix(0, (int64(binary.LittleEndian.Uint64(text[32:]))-since1601)*100), true
		}
		next := binary.LittleEndian.Uint32(text)
		if next == 0 || int64(next) > int64(len(text)) {
			break
		}
		text = text[next:]
	}
	return time.Time{}, false
}

// lastOf is the number of an account in its domain, the end of its identity.
func lastOf(sid string) *int64 {
	n, err := strconv.ParseUint(sid[strings.LastIndex(sid, "-")+1:], 10, 32)
	if err != nil {
		return nil
	}
	return new(int64(n))
}
