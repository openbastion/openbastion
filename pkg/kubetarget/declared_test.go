package kubetarget_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/openbastion/openbastion/pkg/kubetarget"
)

func TestParseNamespaces_IsAClosedListOfExactNames(t *testing.T) {
	if got, err := kubetarget.ParseNamespaces(" billing, shop "); err != nil || fmt.Sprint(got) != "[billing shop]" {
		t.Fatalf("%v, %v", got, err)
	}
	if got, err := kubetarget.ParseNamespaces("  "); err != nil || got != nil {
		t.Fatalf("empty: %v, %v", got, err)
	}
	many := make([]string, 65)
	for i := range many {
		many[i] = fmt.Sprintf("n%d", i)
	}
	if _, err := kubetarget.ParseNamespaces(strings.Join(many[:64], ",")); err != nil {
		t.Fatalf("64: %v", err)
	}
	for _, bad := range []string{"*", "team-*", "a,,b", "a,a", "A", "a/b", strings.Repeat("a", 64), strings.Join(many, ",")} {
		if got, err := kubetarget.ParseNamespaces(bad); err == nil {
			t.Errorf("%.20q accepted: %v", bad, got)
		}
	}
}
