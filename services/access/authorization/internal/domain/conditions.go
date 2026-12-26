package domain

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/openbastion/openbastion/pkg/accesscontext"
)

// The conditions of an allow (ADR-0236): when, from where, and after which login it grants. They only
// ever take away from what the policy gives: a fact that is missing, a condition that this version
// cannot read, is a condition that is not met.

// Unmet is the kind of a condition that is not met. It is all that whoever is refused reads of it.
type Unmet string

const (
	UnmetTime         Unmet = "time"
	UnmetNetwork      Unmet = "network"
	UnmetSecondFactor Unmet = "second_factor"
	UnmetUnknown      Unmet = "unknown" // the conditions cannot be read by this version
)

// SecondFactorRequired is the one value of Conditions.SecondFactor.
const SecondFactorRequired = "required"

const maxNetworks = 16

// The actions an allow with conditions may give, written exactly (ADR-0236 §3): the administration of
// the platform is not among them, so nobody is locked out of it by a schedule.
var conditionalActions = []string{"session:create", "session:breakglass"}

// ErrInvalidConditions refuses conditions; what wraps it says why.
var ErrInvalidConditions = errors.New("invalid conditions")

// Facts is what a question is asked with. Now is always this service's clock.
type Facts struct {
	Now time.Time
	accesscontext.Facts
}

// Conditions must all be met for their policy to grant. One of Time, Networks and SecondFactor is there
// at least. Their JSON is canonical: two conditions that read alike are written alike.
type Conditions struct {
	Time         *TimeCondition `json:"time,omitempty"`
	Networks     []string       `json:"networks,omitempty"` // CIDR
	SecondFactor string         `json:"secondFactor,omitempty"`

	problem  string // why they cannot be used; empty, they can
	networks []netip.Prefix
}

// TimeCondition is a window of some days of the week, in a time zone. One that ends before it starts
// passes midnight, and belongs to the day it starts.
type TimeCondition struct {
	Days     []string `json:"days"`
	From     string   `json:"from"` // HH:MM
	To       string   `json:"to"`   // HH:MM, 24:00 for the end of the day
	TimeZone string   `json:"timeZone"`

	zone     *time.Location
	from, to int // minutes since midnight; to is after from, beyond 24 h if the window passes midnight
}

var weekdays = []string{"mon", "tue", "wed", "thu", "fri", "sat", "sun"}

func weekday(t time.Time) string { return weekdays[(int(t.Weekday())+6)%7] }

// ReadConditions reads the conditions of a request or of the store: nil if there are none. Those that
// cannot be used are returned all the same: they grant nothing, and Check says why.
func ReadConditions(data []byte) *Conditions {
	if len(data) == 0 || string(data) == "null" {
		return nil
	}
	c := &Conditions{}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if dec.Decode(c) != nil || dec.Decode(new(any)) != io.EOF {
		return &Conditions{problem: "only time (days, from, to, timeZone), networks and secondFactor are accepted"}
	}
	if err := c.normalize(); err != nil {
		return &Conditions{problem: err.Error()}
	}
	return c
}

// Check refuses conditions that cannot be used.
func (c *Conditions) Check() error {
	if c == nil || c.problem == "" {
		return nil
	}
	return fmt.Errorf("%w: %s", ErrInvalidConditions, c.problem)
}

// Canonical is c as it is stored, compared and proved; empty for none.
func (c *Conditions) Canonical() string {
	if c == nil {
		return ""
	}
	if c.problem != "" {
		return "unreadable"
	}
	data, _ := json.Marshal(c) // strings alone
	return string(data)
}

func (c *Conditions) normalize() error {
	if c.Time == nil && c.Networks == nil && c.SecondFactor == "" {
		return errors.New("at least one condition is required")
	}
	if c.SecondFactor != "" && c.SecondFactor != SecondFactorRequired {
		return errors.New("secondFactor can only be required")
	}
	if c.Networks != nil {
		if len(c.Networks) < 1 || len(c.Networks) > maxNetworks {
			return fmt.Errorf("networks holds 1 to %d networks", maxNetworks)
		}
		for _, text := range c.Networks {
			p, err := readNetwork(text)
			if err != nil {
				return err
			}
			c.networks = append(c.networks, p)
		}
		slices.SortFunc(c.networks, func(a, b netip.Prefix) int { return strings.Compare(a.String(), b.String()) })
		c.networks = slices.Compact(c.networks)
		c.Networks = nil
		for _, p := range c.networks {
			c.Networks = append(c.Networks, p.String())
		}
	}
	if c.Time != nil {
		return c.Time.normalize()
	}
	return nil
}

// readNetwork holds a network to the rules of TRUSTED_PROXY_CIDRS (ADR-0015): no doubt on which one is
// meant, and never every address.
func readNetwork(text string) (netip.Prefix, error) {
	refused := errors.New("a network is an address or a CIDR network, without host bits, and never every address")
	p, err := netip.ParsePrefix(text)
	if err != nil {
		a, err := netip.ParseAddr(text)
		if err != nil || a.Zone() != "" {
			return netip.Prefix{}, refused
		}
		p = netip.PrefixFrom(a, a.BitLen())
	}
	if p.Addr().Is4In6() {
		if p.Bits() <= 96 {
			return netip.Prefix{}, refused
		}
		p = netip.PrefixFrom(p.Addr().Unmap(), p.Bits()-96)
	}
	if p.Bits() < 1 || p != p.Masked() {
		return netip.Prefix{}, refused
	}
	return p, nil
}

func (t *TimeCondition) normalize() error {
	var days []string
	for _, day := range weekdays {
		if slices.Contains(t.Days, day) {
			days = append(days, day)
		}
	}
	if len(days) == 0 || len(days) != len(t.Days) {
		return errors.New("days holds 1 to 7 different days among mon, tue, wed, thu, fri, sat and sun")
	}
	t.Days = days
	var okFrom, okTo bool
	t.from, okFrom = minutes(t.From)
	t.to, okTo = minutes(t.To)
	if !okFrom || !okTo || t.from == 24*60 || t.from == t.to {
		return errors.New("from and to are two different times, HH:MM; to may be 24:00")
	}
	if t.to < t.from {
		t.to += 24 * 60
	}
	if t.zone = zoneOf(t.TimeZone); t.zone == nil {
		return errors.New("timeZone is not a time zone of the IANA database")
	}
	return nil
}

func minutes(text string) (int, bool) {
	if text == "24:00" {
		return 24 * 60, true
	}
	t, err := time.Parse("15:04", text)
	return t.Hour()*60 + t.Minute(), err == nil && len(text) == 5
}

var zones sync.Map // by name: a zone is read from a file, and conditions are read at every decision

// zoneOf is the time zone name, nil if there is none. "Local" and "" are those of the host: they would
// mean something else on another replica.
func zoneOf(name string) *time.Location {
	if name == "" || name == "Local" || !ValidText(name) {
		return nil
	}
	if z, ok := zones.Load(name); ok {
		return z.(*time.Location)
	}
	z, err := time.LoadLocation(name)
	if err != nil {
		return nil
	}
	zones.Store(name, z)
	return z
}

// openUntil is the end of the window now is in; zero if it is in none. Windows that follow one another
// are one, for a week at most: no session lasts longer.
func (t *TimeCondition) openUntil(now time.Time) time.Time {
	var end time.Time
	for at := now; at.Before(now.AddDate(0, 0, 7)); at = end {
		next := t.windowEnd(at)
		if next.IsZero() {
			break
		}
		end = next
	}
	return end
}

func (t *TimeCondition) windowEnd(now time.Time) time.Time {
	local := now.In(t.zone)
	var end time.Time
	for back := 1; back >= 0; back-- { // a window of the day before may have passed midnight
		day := time.Date(local.Year(), local.Month(), local.Day()-back, 12, 0, 0, 0, t.zone)
		if !slices.Contains(t.Days, weekday(day)) {
			continue
		}
		at := func(m int) time.Time { return time.Date(day.Year(), day.Month(), day.Day(), 0, m, 0, 0, t.zone) }
		if from, to := at(t.from), at(t.to); !now.Before(from) && now.Before(to) && to.After(end) {
			end = to
		}
	}
	return end
}

// judge returns the conditions that f does not meet, none if it meets them all, and then until when
// their schedule lasts: zero, without end.
func (c *Conditions) judge(f Facts) (unmet []Unmet, until time.Time) {
	if c == nil {
		return nil, time.Time{}
	}
	if c.problem != "" {
		return []Unmet{UnmetUnknown}, time.Time{}
	}
	if c.Time != nil {
		if until = c.Time.openUntil(f.Now); until.IsZero() {
			unmet = append(unmet, UnmetTime)
		}
	}
	if c.networks != nil && !slices.ContainsFunc(c.networks, func(p netip.Prefix) bool { return p.Contains(f.SourceAddress) }) {
		unmet = append(unmet, UnmetNetwork)
	}
	if c.SecondFactor != "" && !f.SecondFactor {
		unmet = append(unmet, UnmetSecondFactor)
	}
	return unmet, until
}

// Details is c in the words of an audit event, each within MaxTextBytes.
func (c *Conditions) Details() map[string]string {
	out := map[string]string{}
	if c == nil {
		return out
	}
	if c.problem != "" {
		out["conditions"] = "unreadable"
		return out
	}
	if t := c.Time; t != nil {
		out["condition_time"] = strings.Join(t.Days, ",") + " " + t.From + "-" + t.To
		out["condition_time_zone"] = t.TimeZone
	}
	name, line := "condition_networks", ""
	for i, network := range c.Networks {
		if len(line)+1+len(network) > MaxTextBytes {
			out[name] = line
			name, line = fmt.Sprintf("condition_networks_from_%d", i+1), ""
		}
		line = strings.TrimPrefix(line+","+network, ",")
	}
	if line != "" {
		out[name] = line
	}
	if c.SecondFactor != "" {
		out["condition_second_factor"] = c.SecondFactor
	}
	return out
}

// CheckConditions refuses conditions where they mean nothing, or not what their author believes.
func (p Policy) CheckConditions() error {
	if p.Conditions == nil {
		return nil
	}
	if p.Effect != EffectAllow || !slices.Contains(conditionalActions, p.ActionPattern) {
		return fmt.Errorf("%w: only an allow on exactly %s takes conditions", ErrInvalidConditions, strings.Join(conditionalActions, " or "))
	}
	return p.Conditions.Check()
}
