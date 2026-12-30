package interfaces

import (
	"context"
	"errors"
	"net/http"
	"time"

	gatewayinfra "github.com/openbastion/openbastion/services/access/api-gateway/internal/infrastructure"
)

// WithAttachStores replaces the registries of the screens and of the workbenches, which are in this
// process's memory by default, with those several Gateways share (ADR-0241 §16).
func (g *GatewayServer) WithAttachStores(screens, workbenches gatewayinfra.ScreenAttachStore) *GatewayServer {
	g.screenAttaches, g.workbenchAttaches = screens, workbenches
	return g
}

// admitAttachCookie answers 401 to a cookie that is not the session's, and 503 when the registry
// cannot say: the browser then knows to come back.
func (g *GatewayServer) admitAttachCookie(w http.ResponseWriter, r *http.Request, store gatewayinfra.ScreenAttachStore, cookie, sessionID, refusal string) bool {
	switch held, err := store.HoldsCookie(r.Context(), cookie, sessionID, time.Now()); {
	case err != nil:
		http.Error(w, refusal, http.StatusServiceUnavailable)
	case !held:
		http.Error(w, refusal, http.StatusUnauthorized)
	default:
		return true
	}
	return false
}

// attachPlaceRenewal is a variable for the tests alone.
var attachPlaceRenewal = gatewayinfra.ScreenPlaceRenewal

// holdPlace renews the place of an attachment until giveBack, which releases it. The context it
// returns ends if others have taken the place: a session never has more streams than its places. A
// registry that does not answer ends nothing — the stream goes on, and the Broker can still end the
// session at the proxy.
func holdPlace(parent context.Context, store gatewayinfra.ScreenAttachStore, sessionID, attachID string) (ctx context.Context, giveBack func()) {
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(attachPlaceRenewal)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				if err := store.Keep(ctx, sessionID, attachID); errors.Is(err, gatewayinfra.ErrScreenAttachInvalid) {
					cancel()
					return
				}
			}
		}
	}()
	return ctx, func() {
		cancel()
		<-done // a renewal still under way would take the place again
		release, stop := context.WithTimeout(context.WithoutCancel(parent), 2*time.Second)
		defer stop()
		_ = store.Release(release, sessionID, attachID)
	}
}
