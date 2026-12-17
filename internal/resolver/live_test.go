//go:build live

package resolver

import (
	"context"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/brandonyoungdev/tldx/internal/config"
	"github.com/brandonyoungdev/tldx/internal/presets"
	"github.com/brandonyoungdev/tldx/internal/registry"
)

const perBackend = 4

// TLDX_LIVE_TLDS=com,de go test -tags live -run TestLiveRegistries ./internal/resolver
func TestLiveRegistries(t *testing.T) {
	table := registry.Default()
	var tlds []string
	if only := os.Getenv("TLDX_LIVE_TLDS"); only != "" {
		tlds = strings.Split(only, ",")
	} else {
		tlds = sampleTLDs(table, time.Now())
	}

	s := NewResolverService(config.NewTldxContext())
	s.dns = newDNSStage(nil)

	var specs []DomainSpec
	random := randomLabel()
	for _, tld := range tlds {
		specs = append(specs, DomainSpec{Domain: random + "." + tld, TLD: tld, Keyword: "free"})
		if name := delegatedName(tld); name != "" {
			specs = append(specs, DomainSpec{Domain: name, TLD: tld, Keyword: "taken"})
		}
	}

	overridden := registry.Overridden()
	var wrong, unknown []string
	for r := range s.CheckDomainsStreaming(context.Background(), specs) {
		line := fmt.Sprintf("| %s | %s | %s | %s |", r.Domain, r.Keyword, r.Status, r.Details)
		switch {
		case r.Error != nil:
			line = fmt.Sprintf("| %s | %s | unknown | %v |", r.Domain, r.Keyword, r.Error)
			unknown = append(unknown, line)
			if slices.Contains(overridden, r.TLD) {
				wrong = append(wrong, line)
			}
		case r.Keyword == "taken" && r.Available, r.Keyword == "free" && r.Status == StatusTaken:
			wrong = append(wrong, line)
		}
	}

	var b strings.Builder
	fmt.Fprintf(&b, "Asked %d TLDs about %d names: %d wrong, %d unknown.\n", len(tlds), len(specs), len(wrong), len(unknown))
	for title, lines := range map[string][]string{"Wrong, or a broken override": wrong, "Unknown": unknown} {
		if len(lines) > 0 {
			slices.Sort(lines)
			fmt.Fprintf(&b, "\n### %s\n\n| Name | Expected | Answer | Details |\n|---|---|---|---|\n%s\n", title, strings.Join(lines, "\n"))
		}
	}
	t.Log("\n" + b.String())
	if path := os.Getenv("TLDX_LIVE_REPORT"); path != "" {
		if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
			t.Error(err)
		}
	}

	if len(wrong) > 0 {
		t.Errorf("%d wrong answers", len(wrong))
	}
	if len(unknown) > len(specs)/2 {
		t.Errorf("%d of %d names unknown", len(unknown), len(specs))
	}
}

func sampleTLDs(table *registry.Table, now time.Time) []string {
	byBackend := map[string][]string{}
	for _, tld := range table.TLDs() {
		r := table.Lookup("x." + tld)
		if r.Closed != "" {
			continue
		}
		server := r.RDAP
		if server == "" {
			server = r.WHOIS
		}
		if server != "" {
			b := table.Backend(server)
			byBackend[b] = append(byBackend[b], tld)
		}
	}

	picked := map[string]bool{}
	_, week := now.ISOWeek()
	for _, tlds := range byBackend {
		for i := range min(perBackend, len(tlds)) {
			picked[tlds[(week*perBackend+i)%len(tlds)]] = true
		}
	}
	for _, tld := range registry.Overridden() {
		picked[tld] = true
	}
	if popular, ok := presets.TLDs.Get("popular"); ok {
		for _, tld := range popular {
			picked[tld] = true
		}
	}
	return slices.Sorted(maps.Keys(picked))
}

func delegatedName(tld string) string {
	for _, label := range []string{"google", "nic", "amazon"} {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		ns, err := lookupNS(ctx, label+"."+tld+".")
		cancel()
		if err == nil && len(ns) > 0 {
			return label + "." + tld
		}
	}
	return ""
}
