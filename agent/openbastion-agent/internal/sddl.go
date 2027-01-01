package internal

import (
	"crypto/sha1"
	"encoding/binary"
	"fmt"
	"slices"
	"strings"
	"unicode/utf16"
)

// ServiceName is the agent's in the service manager of Windows. Its account, NT SERVICE\openbastion-agent,
// is made by Windows with the service and has no password.
const ServiceName = "openbastion-agent"

// serviceSID is the identity Windows derives from the name of a service.
func serviceSID(name string) string {
	var text []byte
	for _, unit := range utf16.Encode([]rune(strings.ToUpper(name))) {
		text = binary.LittleEndian.AppendUint16(text, unit)
	}
	sum := sha1.Sum(text) // the algorithm is Windows's: this is a name, and proves nothing
	sid := "S-1-5-80"
	for i := 0; i < len(sum); i += 4 {
		sid += fmt.Sprintf("-%d", binary.LittleEndian.Uint32(sum[i:]))
	}
	return sid
}

// confined reads the owner and the access list of a file, as Windows writes them (SDDL), and refuses any
// reader but the system, the administrators, the service and those of also. What it does not understand it
// refuses.
func confined(sddl string, also ...string) error {
	may := append([]string{"SY", "S-1-5-18", "BA", "S-1-5-32-544", serviceSID(ServiceName)}, also...)
	owner, list, ok := strings.Cut(strings.TrimPrefix(sddl, "O:"), "D:")
	if !ok || !strings.HasPrefix(sddl, "O:") {
		return fmt.Errorf("its access list cannot be read")
	}
	if !slices.Contains(may, owner) {
		return fmt.Errorf("it belongs to %s", owner)
	}
	flags, entries, ok := strings.Cut(list, "(")
	if !ok || strings.Contains(flags, "NO_ACCESS_CONTROL") {
		return fmt.Errorf("it has no access list")
	}
	for _, entry := range strings.Split(strings.TrimSuffix(entries, ")"), ")(") {
		fields := strings.Split(entry, ";")
		if len(fields) != 6 || fields[0] != "A" && fields[0] != "D" {
			return fmt.Errorf("its access list has an entry of another kind: %s", entry)
		}
		if fields[0] == "A" && !slices.Contains(may, fields[5]) {
			return fmt.Errorf("%s may open it", fields[5])
		}
	}
	return nil
}
