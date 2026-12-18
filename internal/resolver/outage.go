package resolver

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/brandonyoungdev/tldx/internal/registry"
)

type serverError struct {
	block *registry.Block
}

func (e *serverError) Error() string {
	switch {
	case e.block == nil:
		return "server is not responding"
	case e.block.Stated:
		return "server is rate limiting, and asked not to be queried again before " + clock(e.block.Until)
	default:
		return "server is rate limiting; trying again after " + clock(e.block.Until)
	}
}

func clock(t time.Time) string {
	t = t.Local().Add(time.Minute - 1).Truncate(time.Minute)
	if now := time.Now(); t.YearDay() == now.YearDay() && t.Year() == now.Year() {
		return t.Format("15:04")
	}
	return t.Format("15:04 on 2 Jan")
}

type Outage struct {
	Registry  string     `json:"registry"`
	Service   Source     `json:"service"`
	Blocked   bool       `json:"blocked"`
	Until     *time.Time `json:"until,omitempty"`
	Estimated bool       `json:"estimated,omitempty"`
	TLDs      []string   `json:"tlds"`
	Names     int        `json:"names"`
	Unknown   int        `json:"unknown"`
}

func (o Outage) String() string {
	var b strings.Builder
	service := strings.ToUpper(string(o.Service))
	switch {
	case !o.Blocked:
		fmt.Fprintf(&b, "%s is not responding to %s lookups.", o.Registry, service)
	case o.Estimated:
		fmt.Fprintf(&b, "%s is refusing %s lookups from your network after too many requests. It did not say for how long; tldx will try again after %s.",
			o.Registry, service, clock(*o.Until))
	default:
		fmt.Fprintf(&b, "%s is refusing %s lookups from your network after too many requests, until %s.",
			o.Registry, service, clock(*o.Until))
	}

	fmt.Fprintf(&b, " Affects %s: ", listTLDs(o.TLDs))
	switch answered := o.Names - o.Unknown; {
	case o.Unknown == 0:
		fmt.Fprintf(&b, "%d name(s) were answered another way.", answered)
	case answered == 0:
		fmt.Fprintf(&b, "%d name(s) could not be checked.", o.Unknown)
	default:
		fmt.Fprintf(&b, "%d name(s) could not be checked, %d were answered another way.", o.Unknown, answered)
	}
	return b.String()
}

func listTLDs(tlds []string) string {
	const most = 5
	shown := tlds[:min(len(tlds), most)]
	text := "." + strings.Join(shown, ", .")
	if more := len(tlds) - len(shown); more > 0 {
		text += fmt.Sprintf(" and %d more", more)
	}
	return text
}

type outages struct {
	mu  sync.Mutex
	all map[string]*Outage
}

func (o *outages) hit(l *lookup, table *registry.Table, service Source, backend string, err error) {
	problem, ok := errors.AsType[*serverError](err)
	if !ok {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()

	key := string(service) + " " + backend
	out := o.all[key]
	if out == nil {
		out = &Outage{Registry: table.Operator(string(service), backend), Service: service}
		if b := problem.block; b != nil {
			until := b.Until
			out.Blocked, out.Until, out.Estimated = true, &until, !b.Stated
		}
		if o.all == nil {
			o.all = make(map[string]*Outage)
		}
		o.all[key] = out
	}
	out.Names++
	if !slices.Contains(out.TLDs, l.route.TLD) {
		out.TLDs = append(out.TLDs, l.route.TLD)
	}
	l.outages = append(l.outages, out)
}

func (o *outages) unanswered(l *lookup) {
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, out := range l.outages {
		out.Unknown++
	}
}

func (s *ResolverService) Outages() []Outage {
	s.outages.mu.Lock()
	defer s.outages.mu.Unlock()

	list := make([]Outage, 0, len(s.outages.all))
	for _, out := range s.outages.all {
		c := *out
		c.TLDs = slices.Sorted(slices.Values(out.TLDs))
		list = append(list, c)
	}
	slices.SortFunc(list, func(a, b Outage) int {
		if a.Unknown != b.Unknown {
			return b.Unknown - a.Unknown
		}
		return strings.Compare(a.Registry+string(a.Service), b.Registry+string(b.Service))
	})
	return list
}
