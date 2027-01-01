package application

import (
	"context"
	"fmt"
	"net/netip"
	"strings"
	"time"

	"github.com/openbastion/openbastion/pkg/agentlink"
	"github.com/openbastion/openbastion/pkg/agentlink/hostevents"
	"github.com/openbastion/openbastion/services/recording-audit/host-telemetry/internal/domain"
)

// claimsPerHost bounds what one host may have the Broker asked at a time.
const claimsPerHost = 20

// relateFor is how long a round may ask it: silence and alerts are not to wait for more.
const relateFor = 10 * time.Second

// Bastion holds the addresses OpenBastion connects from, by site: the same private address is another
// machine in another site. "" is for the hosts reached directly.
type Bastion map[string][]netip.Prefix

// ParseBastion reads addresses and networks separated by commas, each preceded by "site=" for the hosts of a
// remote site. A network so wide that it would hide the logins that matter is refused.
func ParseBastion(text string) (Bastion, error) {
	out := Bastion{}
	for _, one := range strings.Split(text, ",") {
		one = strings.TrimSpace(one)
		if one == "" {
			continue
		}
		site, address, named := strings.Cut(one, "=")
		if !named {
			site, address = "", one
		} else if !agentlink.ValidName(site) {
			return nil, fmt.Errorf("%q does not name a site", one)
		}
		network, err := netip.ParsePrefix(address)
		if ip, ipErr := netip.ParseAddr(address); ipErr == nil {
			ip = ip.Unmap().WithZone("")
			network, err = netip.PrefixFrom(ip, ip.BitLen()), nil
		}
		if err != nil || network.Addr().Is4In6() {
			return nil, fmt.Errorf("%q is neither an address nor a network", one)
		}
		if least := map[bool]int{true: 8, false: 32}[network.Addr().Is4()]; network.Bits() < least {
			return nil, fmt.Errorf("%q is too wide: every login from it would be taken for OpenBastion's", one)
		}
		out[site] = append(out[site], network.Masked())
	}
	return out, nil
}

func (b Bastion) holds(site, address string) bool {
	ip, err := netip.ParseAddr(address)
	if err != nil {
		return false
	}
	for _, network := range b[site] {
		if network.Contains(ip) {
			return true
		}
	}
	return false
}

// origin is what is known of a login as it arrives. One that claims a session is judged on that claim
// alone: a wrong number is no better for coming from the right address.
func (s *Service) origin(site string, e hostevents.Event) string {
	switch {
	case e.Session != "":
		return domain.OriginPending
	case s.bastion.holds(site, e.Address):
		return domain.OriginBastion
	}
	return domain.OriginOutside
}

// relate asks the Broker about the logins that claim a session. The first it cannot answer for ends the
// round, and goes behind the others.
func (s *Service) relate(ctx context.Context) error {
	claims, err := s.store.Claims(ctx, claimsPerHost)
	if err != nil {
		return fmt.Errorf("the logins to relate: %w", err)
	}
	for began, i := s.now(), 0; i < len(claims) && s.now().Sub(began) < relateFor; i++ {
		c := claims[i]
		recognised, why, err := s.broker.Recognise(ctx, c)
		if err != nil {
			if later := s.store.Postpone(ctx, c); later != nil {
				return fmt.Errorf("postponing a login: %w", later)
			}
			return fmt.Errorf("a login is not related to its session yet: %w", err)
		}
		origin := domain.OriginOutside
		if recognised {
			origin = domain.OriginSession
		}
		if err := s.store.Settle(ctx, c, origin, why); err != nil {
			return fmt.Errorf("relating a login: %w", err)
		}
	}
	return nil
}
