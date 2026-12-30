package targetdial

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// CategoryServiceMoved: a service of the cluster no longer answers the address it was opened at.
const CategoryServiceMoved = "cluster_service_moved"

// maxServices bounds TARGET_CLUSTER_SERVICES.
const maxServices = 64

// service is one service of the cluster that is a target although the cluster's ranges are refused
// (ADR-0242 §16): by this exact name and port, and at this address only. Whoever owns the namespace can
// make its name answer anything: the address is the one thing they do not choose.
type service struct {
	name, namespace, domain string
	port                    uint16
	address                 netip.Addr
}

func (s service) host() string { return s.name + "." + s.namespace + ".svc." + s.domain }

func (s service) hostPort() string { return net.JoinHostPort(s.host(), strconv.Itoa(int(s.port))) }

var (
	serviceForm  = regexp.MustCompile(`^([a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?)\.([a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?)\.svc\.([a-z0-9]([-a-z0-9.]{0,120}[a-z0-9])?)$`)
	serviceUsage = "is not <name>.<namespace>.svc.<cluster domain>:<port>=<clusterIP>, such as db.shop.svc.cluster.local:5432=10.43.7.9"
)

// PolicyFromEnv is the policy of a service of OpenBastion: TARGET_ALLOWED_CIDRS, TARGET_DENIED_CIDRS and
// TARGET_CLUSTER_SERVICES. In a cluster, POD_NAMESPACE is OpenBastion's own namespace and
// KUBERNETES_SERVICE_HOST the cluster's API: neither can be opened.
func PolicyFromEnv(get func(string) string) (Policy, error) {
	p, err := ParsePolicy(get("TARGET_ALLOWED_CIDRS"), get("TARGET_DENIED_CIDRS"))
	if err != nil {
		return Policy{}, err
	}
	if p.services, err = p.parseServices(get("TARGET_CLUSTER_SERVICES"), get("POD_NAMESPACE"), get("KUBERNETES_SERVICE_HOST")); err != nil {
		return Policy{}, fmt.Errorf("TARGET_CLUSTER_SERVICES: %w", err)
	}
	return p, nil
}

func (p Policy) parseServices(value, own, api string) ([]service, error) {
	if strings.TrimSpace(value) == "" {
		return nil, nil
	}
	items := strings.Split(value, ",")
	if len(items) > maxServices {
		return nil, fmt.Errorf("at most %d services, got %d", maxServices, len(items))
	}
	apiAddress, _ := netip.ParseAddr(api)
	var out []service
	for _, item := range items {
		item = strings.TrimSpace(item)
		target, ip, _ := strings.Cut(item, "=")
		host, port, err := net.SplitHostPort(target)
		form := serviceForm.FindStringSubmatch(host)
		n, portErr := strconv.ParseUint(port, 10, 16)
		address, ipErr := netip.ParseAddr(ip)
		if err != nil || form == nil || portErr != nil || n == 0 || ipErr != nil || address.Zone() != "" || address.Is4In6() {
			return nil, fmt.Errorf("%q %s", item, serviceUsage)
		}
		s := service{name: form[1], namespace: form[3], domain: form[5], port: uint16(n), address: address}
		switch {
		case s.namespace == own:
			return nil, fmt.Errorf("%s is in OpenBastion's own namespace, which is never a target", host)
		case s.namespace == "default" && s.name == "kubernetes", address == apiAddress:
			return nil, fmt.Errorf("%s is the API of the cluster, which is never opened here", host)
		case slices.ContainsFunc(out, func(o service) bool { return o.host() == s.host() && o.port == s.port }):
			return nil, fmt.Errorf("%s is listed twice", target)
		}
		// The cluster's ranges are what it opens. What is refused anywhere stays so.
		if err := (Policy{allowed: p.allowed}).Check(address); err != nil {
			return nil, fmt.Errorf("%s: %w", target, err)
		}
		out = append(out, s)
	}
	return out, nil
}

// Services are the opened services of the cluster, as text, for the startup log and the audit.
func (p Policy) Services() string {
	if len(p.services) == 0 {
		return "none"
	}
	out := make([]string, len(p.services))
	for i, s := range p.services {
		out[i] = s.hostPort() + "=" + s.address.String()
	}
	return strings.Join(out, ",")
}

// ClusterService is the address of an opened service of the cluster, as an account names it.
func (p Policy) ClusterService(namespace, name string, port int) (hostPort string, opened bool) {
	for _, s := range p.services {
		if s.namespace == namespace && s.name == name && int(s.port) == port {
			return s.hostPort(), true
		}
	}
	return "", false
}

// OpensHost says whether a service of the cluster is opened under this name, on any port.
func (p Policy) OpensHost(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	return slices.ContainsFunc(p.services, func(s service) bool { return s.host() == host })
}

func (p Policy) serviceAt(address string) (service, bool) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return service{}, false
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	i := slices.IndexFunc(p.services, func(s service) bool { return s.host() == host && strconv.Itoa(int(s.port)) == port })
	if i < 0 {
		return service{}, false
	}
	return p.services[i], true
}

// dialService connects to the address the service was opened at, if its name still answers it: never to
// another answer, nor to whoever took the address after it.
func (d *Dialer) dialService(ctx context.Context, network string, s service) (net.Conn, error) {
	resolver := d.Resolver
	if resolver == nil {
		resolver = net.DefaultResolver
	}
	// The final dot: the name is whole, and the search list of the pod is not tried before it.
	answers, err := resolver.LookupNetIP(ctx, "ip", s.host()+".")
	if err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(answers, func(a netip.Addr) bool { return a.Unmap() == s.address }) {
		refused := &RefusedError{Category: CategoryServiceMoved}
		if len(answers) > 0 {
			refused.Address = answers[0].Unmap().String()
		}
		return nil, refused
	}
	return new(net.Dialer).DialContext(ctx, network, netip.AddrPortFrom(s.address, s.port).String())
}
