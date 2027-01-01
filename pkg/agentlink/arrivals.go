package agentlink

import (
	"net"
	"sync"
)

// Arrivals bounds the connections of a public port that have not shown a registered key or a good token
// yet: anyone may knock, and whoever does is given little.
type Arrivals struct {
	Max, PerAddress int // in all, and from one address: many agents may come through one load balancer

	mu        sync.Mutex
	byAddress map[string]int
	total     int
}

// Arrive counts a connection until the function it returns is called, or refuses it.
func (a *Arrivals) Arrive(conn net.Conn) (leave func(), ok bool) {
	host, _, err := net.SplitHostPort(conn.RemoteAddr().String())
	if err != nil {
		return nil, false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.byAddress == nil {
		a.byAddress = map[string]int{}
	}
	if a.total >= a.Max || a.byAddress[host] >= a.PerAddress {
		return nil, false
	}
	a.total++
	a.byAddress[host]++
	return sync.OnceFunc(func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		a.total--
		if a.byAddress[host]--; a.byAddress[host] == 0 {
			delete(a.byAddress, host)
		}
	}), true
}

// Held is how many connections count now, and from how many addresses.
func (a *Arrivals) Held() (connections, addresses int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.total, len(a.byAddress)
}
