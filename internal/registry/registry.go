// Package registry maps each TLD to its lookup servers.
package registry

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
)

//go:generate go run ./gen -out servers.json

//go:embed servers.json
var embedded []byte

type Servers struct {
	Published string              `json:"published"`
	RDAP      map[string][]string `json:"rdap"`
	WHOIS     map[string][]string `json:"whois"`
	None      []string            `json:"none"`
	Backends  map[string][]string `json:"backends"`
	Closed    Closed              `json:"closed"`
}

type Closed struct {
	Brand    []string `json:"brand"`
	Unopened []string `json:"unopened"`
	AsOf     string   `json:"as_of"`
}

type Route struct {
	TLD          string
	RDAP         string
	WHOIS        string
	Exists       bool
	ConfirmWHOIS bool
	Closed       string
	Eligibility  string
}

type Table struct {
	rdap    map[string]string
	whois   map[string]string
	exists  map[string]bool
	backend map[string]string
	closed  map[string]string
}

var Default = sync.OnceValue(func() *Table { return load(embedded) })

func load(data []byte) *Table {
	var s Servers
	if err := json.Unmarshal(data, &s); err != nil {
		panic("registry: embedded servers.json is invalid: " + err.Error())
	}
	if cached, ok := readCache(); ok && cached.Published > s.Published {
		s.Published, s.RDAP = cached.Published, cached.RDAP
	}
	return NewTable(s)
}

func NewTable(s Servers) *Table {
	t := &Table{
		rdap:   make(map[string]string),
		whois:  make(map[string]string),
		exists: make(map[string]bool),

		backend: make(map[string]string),
		closed:  make(map[string]string),
	}
	asOf := s.Closed.AsOf
	if month, err := time.Parse("2006-01", asOf); err == nil {
		asOf = month.Format("January 2006")
	}
	for _, tld := range s.Closed.Unopened {
		t.closed[tld] = fmt.Sprintf(".%s had not opened to the public as of %s", tld, asOf)
	}
	for _, tld := range slices.Concat(s.Closed.Brand, private) {
		t.closed[tld] = fmt.Sprintf(".%s is closed to the public", tld)
	}
	for server, tlds := range s.RDAP {
		for _, tld := range tlds {
			t.rdap[tld] = server
			t.exists[tld] = true
		}
	}
	for server, tlds := range s.WHOIS {
		for _, tld := range tlds {
			t.whois[tld] = server
			t.exists[tld] = true
		}
	}
	for _, tld := range s.None {
		t.exists[tld] = true
	}
	for name, hosts := range s.Backends {
		for _, host := range hosts {
			t.backend[host] = name
		}
	}
	return t
}

func (t *Table) Lookup(domain string) Route {
	tld := TLD(domain)
	o := overrides[tld]

	r := Route{
		TLD:          tld,
		RDAP:         t.rdap[tld],
		WHOIS:        t.whois[tld],
		Exists:       t.exists[tld],
		ConfirmWHOIS: o.ConfirmWHOIS,
		Closed:       t.closed[tld],
		Eligibility:  eligibility[tld],
	}
	if r.RDAP == "" {
		r.RDAP = o.RDAP
	}
	if o.BrokenWHOIS {
		r.WHOIS = ""
	}
	return r
}

func Overridden() []string {
	out := make([]string, 0, len(overrides))
	for tld := range overrides {
		out = append(out, tld)
	}
	return out
}

func TLD(domain string) string {
	domain = strings.TrimSuffix(strings.ToLower(domain), ".")
	return domain[strings.LastIndexByte(domain, '.')+1:]
}

func Host(server string) string {
	if u, err := url.Parse(server); err == nil && u.Host != "" {
		return u.Host
	}
	return server
}

func (t *Table) Backend(server string) string {
	host := Host(server)
	if name, ok := t.backend[host]; ok {
		return name
	}
	return host
}

func (t *Table) TLDs() []string {
	return slices.Sorted(maps.Keys(t.exists))
}

func (t *Table) servedBy(service, backend string) []string {
	servers := t.whois
	if service == "rdap" {
		servers = t.rdap
	}
	var tlds []string
	for tld, server := range servers {
		if t.Backend(server) == backend {
			tlds = append(tlds, tld)
		}
	}
	for tld, o := range overrides {
		if service == "rdap" && t.rdap[tld] == "" && o.RDAP != "" && t.Backend(o.RDAP) == backend {
			tlds = append(tlds, tld)
		}
	}
	slices.Sort(tlds)
	return tlds
}

var operators = []struct{ part, name string }{
	{"identitydigital", "Identity Digital"},
	{".dnrs.godaddy", "GoDaddy Registry"},
	{"registry.google", "Google Registry"},
	{"verisign", "Verisign"},
	{"centralnic", "CentralNic"},
}

func (t *Table) Operator(service, backend string) string {
	for _, o := range operators {
		if strings.Contains(backend, o.part) {
			return o.name
		}
	}
	name := ""
	for _, tld := range t.servedBy(service, backend) {
		r := t.Lookup(tld)
		server := r.WHOIS
		if service == "rdap" {
			server = r.RDAP
		}
		if host := Host(server); name == "" || host < name {
			name = host
		}
	}
	return cmp.Or(name, backend)
}
