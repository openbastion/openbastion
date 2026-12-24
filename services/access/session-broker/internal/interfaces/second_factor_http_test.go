package interfaces

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
)

func TestSecondFactorHTTP_ARefusedFactorIsA403ThatSaysSo(t *testing.T) {
	for name, write := range map[string]func(http.ResponseWriter, error){"takeover": writeTakeoverError, "observation": writeShadowError} {
		for _, c := range []struct {
			err    error
			status int
			says   string
		}{
			{fmt.Errorf("verifying: %w", domain.ErrSecondFactorRefused), http.StatusForbidden, "the second factor was refused"},
			{fmt.Errorf("starting: %w", domain.ErrSecondFactorRequired), http.StatusForbidden, "an eligible second factor is required"},
			{domain.ErrForbidden, http.StatusForbidden, "forbidden"},
			{fmt.Errorf("%w: verifying: secret detail", domain.ErrUnavailable), http.StatusServiceUnavailable, "unavailable"},
		} {
			w := httptest.NewRecorder()
			write(w, c.err)
			if w.Code != c.status || !strings.Contains(w.Body.String(), c.says) || strings.Contains(w.Body.String(), "ing:") {
				t.Errorf("%s, %v: %d %s", name, c.err, w.Code, w.Body)
			}
		}
	}
}
