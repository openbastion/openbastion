package accesschange

import "testing"

// The table name goes into the SQL: a name that is not one never gets there. The delivery is tested on
// PostgreSQL by the Authorization Service, whose migration makes a table for it.
func TestNewOutbox_RefusesWhatIsNotATableName(t *testing.T) {
	for _, bad := range []string{"", "a b", "a;b", `a"b`, "a.b", "A"} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%q was taken", bad)
				}
			}()
			NewOutbox(bad, Policy)
		}()
	}
	NewOutbox("some_changes", Policy)
}
