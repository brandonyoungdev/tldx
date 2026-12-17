package domain_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/brandonyoungdev/tldx/internal/config"
	"github.com/brandonyoungdev/tldx/internal/domain"
	"github.com/brandonyoungdev/tldx/internal/forsale"
	"github.com/brandonyoungdev/tldx/internal/output"
	"github.com/brandonyoungdev/tldx/internal/resolver"
	"github.com/openrdap/rdap"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// mockRDAPQuerier satisfies the unexported rdapQuerier interface via the exported WithRDAPQuerier option.
type mockRDAPQuerier struct {
	resp *rdap.Response
	err  error
}

func (m *mockRDAPQuerier) Do(_ *rdap.Request) (*rdap.Response, error) {
	return m.resp, m.err
}

func captureStdout(fn func()) string {
	old := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w
	fn()
	w.Close()
	os.Stdout = old
	var buf bytes.Buffer
	io.Copy(&buf, r) //nolint:errcheck
	return buf.String()
}

func TestExec_DryRun(t *testing.T) {
	app := config.NewTldxContext()
	app.Config.DryRun = true
	app.Config.TLDs = []string{"com", "io"}

	out := captureStdout(func() {
		result := domain.Exec(context.Background(), app, []string{"test"})
		assert.False(t, result)
	})

	assert.Contains(t, out, "Would check")
	assert.Contains(t, out, "test.com")
	assert.Contains(t, out, "test.io")
}

func TestExec_DryRun_WithWarnings(t *testing.T) {
	app := config.NewTldxContext()
	app.Config.DryRun = true
	app.Config.TLDs = []string{"notavalidtld!@#"}
	app.Config.OutputFormat = "text"

	out := captureStdout(func() {
		domain.Exec(context.Background(), app, []string{"test"})
	})
	// Should produce some output even with invalid TLD warnings
	_ = out
}

func TestExec_Available(t *testing.T) {
	app := config.NewTldxContext()
	app.Config.TLDs = []string{"com"}
	app.Config.MaxRetries = 0
	app.Config.NoColor = true

	mock := &mockRDAPQuerier{
		err: &rdap.ClientError{Type: rdap.ObjectDoesNotExist, Text: "object does not exist."},
	}

	out := captureStdout(func() {
		result := domain.Exec(context.Background(), app, []string{"test"},
			resolver.WithRDAPQuerier(mock))
		assert.True(t, result)
	})

	assert.Contains(t, out, "test.com")
	assert.Contains(t, out, "available")
}

func TestExec_NotAvailable(t *testing.T) {
	app := config.NewTldxContext()
	app.Config.TLDs = []string{"com"}
	app.Config.MaxRetries = 0
	app.Config.NoColor = true

	mock := &mockRDAPQuerier{
		resp: &rdap.Response{Object: &rdap.Domain{}},
	}

	out := captureStdout(func() {
		result := domain.Exec(context.Background(), app, []string{"test"},
			resolver.WithRDAPQuerier(mock))
		assert.False(t, result)
	})

	assert.Contains(t, out, "test.com")
}

func TestExec_OnlyAvailable_FiltersNotAvailable(t *testing.T) {
	app := config.NewTldxContext()
	app.Config.TLDs = []string{"com"}
	app.Config.MaxRetries = 0
	app.Config.NoColor = true
	app.Config.OnlyAvailable = true

	mock := &mockRDAPQuerier{
		resp: &rdap.Response{Object: &rdap.Domain{}},
	}

	out := captureStdout(func() {
		result := domain.Exec(context.Background(), app, []string{"taken"},
			resolver.WithRDAPQuerier(mock))
		assert.False(t, result)
	})

	assert.NotContains(t, out, "not available")
}

func TestExec_Limit_StopsEarly(t *testing.T) {
	app := config.NewTldxContext()
	app.Config.TLDs = []string{"com", "io", "net", "dev"}
	app.Config.MaxRetries = 0
	app.Config.NoColor = true
	app.Config.Limit = 1

	mock := &mockRDAPQuerier{
		err: &rdap.ClientError{Type: rdap.ObjectDoesNotExist, Text: "object does not exist."},
	}

	captureStdout(func() {
		result := domain.Exec(context.Background(), app, []string{"test"},
			resolver.WithRDAPQuerier(mock))
		assert.True(t, result)
	})
}

func TestExec_ShowStats_Text(t *testing.T) {
	app := config.NewTldxContext()
	app.Config.TLDs = []string{"com"}
	app.Config.MaxRetries = 0
	app.Config.NoColor = true
	app.Config.ShowStats = true
	app.Config.OutputFormat = "text"

	mock := &mockRDAPQuerier{
		resp: &rdap.Response{Object: &rdap.Domain{}},
	}

	out := captureStdout(func() {
		domain.Exec(context.Background(), app, []string{"test"},
			resolver.WithRDAPQuerier(mock))
	})

	assert.Contains(t, out, "searched")
}

func TestExec_CancelledContext(t *testing.T) {
	app := config.NewTldxContext()
	app.Config.TLDs = []string{"com", "io", "net"}
	app.Config.MaxRetries = 0
	app.Config.NoColor = true
	app.Config.Verbose = true

	mock := &mockRDAPQuerier{
		resp: &rdap.Response{Object: &rdap.Domain{}},
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	captureStdout(func() {
		domain.Exec(ctx, app, []string{"test"},
			resolver.WithRDAPQuerier(mock))
	})
}

func TestExec_ErroredDomain(t *testing.T) {
	app := config.NewTldxContext()
	app.Config.TLDs = []string{"com"}
	app.Config.MaxRetries = 0
	app.Config.NoColor = true

	mock := &mockRDAPQuerier{
		err: fmt.Errorf("unexpected server error"),
	}

	captureStdout(func() {
		domain.Exec(context.Background(), app, []string{"test"},
			resolver.WithRDAPQuerier(mock))
	})
}

func TestExec_JSONOutput(t *testing.T) {
	app := config.NewTldxContext()
	app.Config.TLDs = []string{"com"}
	app.Config.MaxRetries = 0
	app.Config.OutputFormat = "json-stream"

	mock := &mockRDAPQuerier{
		err: &rdap.ClientError{Type: rdap.ObjectDoesNotExist, Text: "object does not exist."},
	}

	out := captureStdout(func() {
		domain.Exec(context.Background(), app, []string{"test"},
			resolver.WithRDAPQuerier(mock))
	})

	require.NotEmpty(t, out)
	assert.Contains(t, out, "test.com")
}

func TestExec_CSVOutput(t *testing.T) {
	app := config.NewTldxContext()
	app.Config.TLDs = []string{"com"}
	app.Config.MaxRetries = 0
	app.Config.OutputFormat = "csv"

	mock := &mockRDAPQuerier{
		err: &rdap.ClientError{Type: rdap.ObjectDoesNotExist, Text: "object does not exist."},
	}

	out := captureStdout(func() {
		domain.Exec(context.Background(), app, []string{"test"},
			resolver.WithRDAPQuerier(mock))
	})

	assert.Contains(t, out, "domain")
	assert.Contains(t, out, "test.com")
}

func TestExec_GroupedOutput(t *testing.T) {
	app := config.NewTldxContext()
	app.Config.TLDs = []string{"com", "io"}
	app.Config.MaxRetries = 0
	app.Config.NoColor = true
	app.Config.OutputFormat = "grouped"

	mock := &mockRDAPQuerier{
		err: &rdap.ClientError{Type: rdap.ObjectDoesNotExist, Text: "object does not exist."},
	}

	out := captureStdout(func() {
		domain.Exec(context.Background(), app, []string{"stripe"},
			resolver.WithRDAPQuerier(mock))
	})

	assert.Contains(t, out, "stripe")
}

func TestExec_GroupedByTLDOutput(t *testing.T) {
	app := config.NewTldxContext()
	app.Config.TLDs = []string{"com", "io"}
	app.Config.MaxRetries = 0
	app.Config.NoColor = true
	app.Config.OutputFormat = "grouped-tld"

	mock := &mockRDAPQuerier{
		err: &rdap.ClientError{Type: rdap.ObjectDoesNotExist, Text: "object does not exist."},
	}

	out := captureStdout(func() {
		domain.Exec(context.Background(), app, []string{"stripe"},
			resolver.WithRDAPQuerier(mock))
	})

	assert.Contains(t, out, "stripe")
}

func TestExec_JSONArrayOutput(t *testing.T) {
	app := config.NewTldxContext()
	app.Config.TLDs = []string{"com"}
	app.Config.MaxRetries = 0
	app.Config.OutputFormat = "json-array"

	mock := &mockRDAPQuerier{
		err: &rdap.ClientError{Type: rdap.ObjectDoesNotExist, Text: "object does not exist."},
	}

	out := captureStdout(func() {
		domain.Exec(context.Background(), app, []string{"test"},
			resolver.WithRDAPQuerier(mock))
	})

	assert.Contains(t, out, "test.com")
}

func TestExec_OnlyAvailable_WarningsSuppressed(t *testing.T) {
	app := config.NewTldxContext()
	app.Config.TLDs = []string{"com"}
	app.Config.MaxRetries = 0
	app.Config.NoColor = true
	app.Config.OnlyAvailable = true
	app.Config.OutputFormat = "text"

	mock := &mockRDAPQuerier{
		err: fmt.Errorf("unexpected error"),
	}

	out := captureStdout(func() {
		domain.Exec(context.Background(), app, []string{"test"},
			resolver.WithRDAPQuerier(mock))
	})

	// error output should be suppressed when only-available is set
	assert.NotContains(t, strings.ToLower(out), "errored")
}

func takenRDAP() *mockRDAPQuerier {
	return &mockRDAPQuerier{resp: &rdap.Response{Object: &rdap.Domain{}}}
}

func forSaleTXT(txts ...string) func(context.Context, string) ([]string, error) {
	return func(_ context.Context, _ string) ([]string, error) {
		return txts, nil
	}
}

func TestExec_ForSale_AnnotatesTakenDomain(t *testing.T) {
	app := config.NewTldxContext()
	app.Config.TLDs = []string{"com"}
	app.Config.MaxRetries = 0
	app.Config.NoColor = true
	app.Config.CheckForSale = true

	out := captureStdout(func() {
		result := domain.Exec(context.Background(), app, []string{"taken"},
			resolver.WithRDAPQuerier(takenRDAP()),
			resolver.WithTXTLookup(forSaleTXT("v=FORSALE1;fval=USD750")))
		assert.False(t, result)
	})

	assert.Contains(t, out, "taken.com is taken but for sale")
	assert.Contains(t, out, "USD 750")
	assert.NotContains(t, out, "is not available")
}

func TestExec_ForSale_Disabled_LeavesOutputUnchanged(t *testing.T) {
	app := config.NewTldxContext()
	app.Config.TLDs = []string{"com"}
	app.Config.MaxRetries = 0
	app.Config.NoColor = true

	out := captureStdout(func() {
		domain.Exec(context.Background(), app, []string{"taken"},
			resolver.WithRDAPQuerier(takenRDAP()),
			resolver.WithTXTLookup(forSaleTXT("v=FORSALE1;fval=USD750")))
	})

	assert.Contains(t, out, "taken.com is not available")
	assert.NotContains(t, out, "for sale")
}

func TestExec_OnlyForSale_FiltersAndSucceeds(t *testing.T) {
	app := config.NewTldxContext()
	app.Config.TLDs = []string{"com", "io"}
	app.Config.MaxRetries = 0
	app.Config.NoColor = true
	app.Config.CheckForSale = true
	app.Config.OnlyForSale = true

	// Only the .com publishes a for-sale record.
	txt := func(_ context.Context, name string) ([]string, error) {
		if name == "_for-sale.taken.com" {
			return []string{"v=FORSALE1;fval=EUR500"}, nil
		}
		return nil, fmt.Errorf("no such host")
	}

	out := captureStdout(func() {
		result := domain.Exec(context.Background(), app, []string{"taken"},
			resolver.WithRDAPQuerier(takenRDAP()),
			resolver.WithTXTLookup(txt))
		assert.True(t, result)
	})

	assert.Contains(t, out, "taken.com is taken but for sale")
	assert.NotContains(t, out, "taken.io")
}

func TestExec_OnlyForSale_NoHitsIsAFailure(t *testing.T) {
	app := config.NewTldxContext()
	app.Config.TLDs = []string{"com"}
	app.Config.MaxRetries = 0
	app.Config.NoColor = true
	app.Config.OutputFormat = "text"
	app.Config.CheckForSale = true
	app.Config.OnlyForSale = true

	out := captureStdout(func() {
		result := domain.Exec(context.Background(), app, []string{"taken"},
			resolver.WithRDAPQuerier(takenRDAP()),
			resolver.WithTXTLookup(forSaleTXT("v=spf1 -all")))
		assert.False(t, result)
	})

	assert.Empty(t, strings.TrimSpace(out))
}

func TestExec_OnlyForSale_AvailableDomainIsNotAMatch(t *testing.T) {
	app := config.NewTldxContext()
	app.Config.MaxRetries = 0
	app.Config.OutputFormat = "text"
	app.Config.CheckForSale = true
	app.Config.OnlyForSale = true
	mock := &mockRDAPQuerier{err: &rdap.ClientError{Type: rdap.ObjectDoesNotExist, Text: "object does not exist."}}

	var found bool
	out := captureStdout(func() {
		found = domain.Exec(context.Background(), app, []string{"available.com"},
			resolver.WithRDAPQuerier(mock))
	})

	assert.Empty(t, out)
	assert.False(t, found, "--only-for-sale must report no match for an unregistered domain")
}

func TestExec_OnlyAvailableWithForSale_KeepsAvailableSemantics(t *testing.T) {
	app := config.NewTldxContext()
	app.Config.TLDs = []string{"com"}
	app.Config.MaxRetries = 0
	app.Config.NoColor = true
	app.Config.OutputFormat = "text"
	app.Config.CheckForSale = true
	app.Config.OnlyAvailable = true

	out := captureStdout(func() {
		result := domain.Exec(context.Background(), app, []string{"taken"},
			resolver.WithRDAPQuerier(takenRDAP()),
			resolver.WithTXTLookup(forSaleTXT("v=FORSALE1;fval=USD750")))
		assert.False(t, result)
	})

	assert.Empty(t, strings.TrimSpace(out))
}

func TestExec_ForSale_StatsRow(t *testing.T) {
	app := config.NewTldxContext()
	app.Config.TLDs = []string{"com"}
	app.Config.MaxRetries = 0
	app.Config.NoColor = true
	app.Config.CheckForSale = true
	app.Config.ShowStats = true

	out := captureStdout(func() {
		domain.Exec(context.Background(), app, []string{"taken"},
			resolver.WithRDAPQuerier(takenRDAP()),
			resolver.WithTXTLookup(forSaleTXT("v=FORSALE1;fval=USD750")))
	})

	assert.Contains(t, out, "for sale")
}

// cancellingRDAP cancels the run once enough lookups have started, leaving the
// remaining in-flight results to arrive after cancellation.
type cancellingRDAP struct {
	after  int32
	calls  atomic.Int32
	cancel context.CancelFunc
}

func (m *cancellingRDAP) Do(_ *rdap.Request) (*rdap.Response, error) {
	switch n := m.calls.Add(1); {
	case n == m.after:
		m.cancel()
	case n > m.after:
		// Hold these back so they finish well after the cancellation.
		time.Sleep(5 * time.Millisecond)
	}
	return &rdap.Response{Object: &rdap.Domain{}}, nil
}

func TestExec_CancelledMidRun(t *testing.T) {
	app := config.NewTldxContext()
	app.Config.TLDs = []string{"com"}
	app.Config.MaxRetries = 0
	app.Config.NoColor = true
	app.Config.Verbose = true
	app.Config.ShowStats = true
	app.Config.OutputFormat = "text"
	app.Config.ConcurrencyLimit = 64

	keywords := make([]string, 200)
	for i := range keywords {
		keywords[i] = fmt.Sprintf("keyword%d", i)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	mock := &cancellingRDAP{after: 32, cancel: cancel}

	out := captureStdout(func() {
		assert.False(t, domain.Exec(ctx, app, keywords, resolver.WithRDAPQuerier(mock)))
	})

	assert.Contains(t, out, "Operation cancelled")
	assert.Less(t, int(mock.calls.Load()), len(keywords), "the run should stop short")
}

type perDomainRDAP struct {
	available map[string]bool
}

func (m *perDomainRDAP) Do(req *rdap.Request) (*rdap.Response, error) {
	if m.available[req.Query] {
		return nil, &rdap.ClientError{Type: rdap.ObjectDoesNotExist, Text: "object does not exist."}
	}
	return &rdap.Response{Object: &rdap.Domain{}}, nil
}

func onlyForSaleLimitApp(limit int) *config.TldxContext {
	app := config.NewTldxContext()
	app.Config.MaxRetries = 0
	app.Config.NoColor = true
	app.Config.OutputFormat = "text"
	app.Config.CheckForSale = true
	app.Config.OnlyForSale = true
	app.Config.ConcurrencyLimit = 1
	app.Config.DNSConcurrency = 1
	app.Config.Limit = limit
	return app
}

func TestExec_OnlyForSale_LimitIgnoresAvailableDomains(t *testing.T) {
	app := onlyForSaleLimitApp(2)
	mock := &perDomainRDAP{available: map[string]bool{"avail1.com": true, "avail2.com": true}}

	var found bool
	out := captureStdout(func() {
		found = domain.Exec(context.Background(), app,
			[]string{"avail1.com", "avail2.com", "sale1.com", "sale2.com"},
			resolver.WithRDAPQuerier(mock),
			resolver.WithTXTLookup(func(ctx context.Context, name string) ([]string, error) {
				if strings.Contains(name, "avail") {
					return nil, nil
				}
				return forSaleTXT("v=FORSALE1;fval=USD100")(ctx, name)
			}))
	})

	assert.True(t, found)
	assert.Contains(t, out, "sale1.com is taken but for sale")
	assert.Contains(t, out, "sale2.com is taken but for sale")
}

func TestExec_OnlyForSale_LimitStopsAtForSaleHits(t *testing.T) {
	app := onlyForSaleLimitApp(1)

	var found bool
	out := captureStdout(func() {
		found = domain.Exec(context.Background(), app,
			[]string{"sale1.com", "sale2.com", "sale3.com"},
			resolver.WithRDAPQuerier(takenRDAP()),
			resolver.WithTXTLookup(forSaleTXT("v=FORSALE1;fval=USD100")))
	})

	assert.True(t, found)
	assert.Contains(t, out, "sale1.com is taken but for sale")
	assert.NotContains(t, out, "sale2.com")
	assert.NotContains(t, out, "sale3.com")
}

func TestCountsTowardLimit(t *testing.T) {
	forSale := &forsale.Info{}
	cases := []struct {
		name          string
		onlyAvailable bool
		onlyForSale   bool
		result        resolver.DomainResult
		want          bool
	}{
		{"no filter, available", false, false, resolver.DomainResult{Available: true}, true},
		{"no filter, taken", false, false, resolver.DomainResult{}, false},
		{"no filter, errored", false, false, resolver.DomainResult{Available: true, Error: fmt.Errorf("timeout")}, false},
		{"only available, available", true, false, resolver.DomainResult{Available: true}, true},
		{"only available, errored", true, false, resolver.DomainResult{Available: true, Error: fmt.Errorf("timeout")}, false},
		{"only for sale, available", false, true, resolver.DomainResult{Available: true}, false},
		{"only for sale, taken", false, true, resolver.DomainResult{}, false},
		{"only for sale, for sale", false, true, resolver.DomainResult{ForSale: forSale}, true},
		{"both, available", true, true, resolver.DomainResult{Available: true}, true},
		{"both, for sale", true, true, resolver.DomainResult{ForSale: forSale}, true},
		{"both, taken", true, true, resolver.DomainResult{}, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &config.TldxConfigOptions{OnlyAvailable: tc.onlyAvailable, OnlyForSale: tc.onlyForSale}
			assert.Equal(t, tc.want, domain.CountsTowardLimit(cfg, tc.result))
		})
	}
}

func TestExec_OnlyAvailable_HidesErroredFromStructuredOutput(t *testing.T) {
	for _, format := range []string{"csv", "json", "json-array"} {
		t.Run(format, func(t *testing.T) {
			app := config.NewTldxContext()
			app.Config.MaxRetries = 0
			app.Config.OutputFormat = format
			app.Config.OnlyAvailable = true
			mock := &mockRDAPQuerier{err: fmt.Errorf("unexpected server error")}

			var found bool
			out := captureStdout(func() {
				found = domain.Exec(context.Background(), app, []string{"broken.com"},
					resolver.WithRDAPQuerier(mock))
			})

			assert.False(t, found)
			assert.NotContains(t, out, "broken.com")
		})
	}
}

func TestExec_OnlyAvailable_VerboseShowsErrored(t *testing.T) {
	app := config.NewTldxContext()
	app.Config.MaxRetries = 0
	app.Config.OutputFormat = "csv"
	app.Config.OnlyAvailable = true
	app.Config.Verbose = true
	mock := &mockRDAPQuerier{err: fmt.Errorf("unexpected server error")}

	out := captureStdout(func() {
		domain.Exec(context.Background(), app, []string{"broken.com"},
			resolver.WithRDAPQuerier(mock))
	})

	assert.Contains(t, out, "broken.com")
	assert.Contains(t, out, "unexpected server error")
}

func TestExec_SaysWhenFailuresAreHidden(t *testing.T) {
	old := os.Stderr
	r, w, err := os.Pipe()
	require.NoError(t, err)
	os.Stderr = w
	defer func() { os.Stderr = old }()

	app := config.NewTldxContext()
	app.Config.MaxRetries = 0
	app.Config.OutputFormat = "text"
	app.Config.OnlyAvailable = true
	out := captureStdout(func() {
		domain.Exec(context.Background(), app, []string{"broken.com"},
			resolver.WithRDAPQuerier(&mockRDAPQuerier{err: fmt.Errorf("unexpected server error")}))
	})
	w.Close()
	stderr, err := io.ReadAll(r)
	require.NoError(t, err)

	assert.Empty(t, out, "stdout stays clean for pipes")
	assert.Contains(t, string(stderr), "1 name(s) could not be checked")
}

func TestExec_CountsReservedAndReportsOutages(t *testing.T) {
	old := os.Stderr
	r, w, err := os.Pipe()
	require.NoError(t, err)
	os.Stderr = w
	defer func() { os.Stderr, output.Stat = old, output.Stats{} }()

	app := config.NewTldxContext()
	app.Config.MaxRetries = 0
	app.Config.OutputFormat = "text"
	names := []string{"example.google"}
	for i := range 40 {
		names = append(names, fmt.Sprintf("example%d.com", i))
	}
	output.Stat = output.Stats{}
	out := captureStdout(func() {
		domain.Exec(context.Background(), app, names,
			resolver.WithRDAPQuerier(&mockRDAPQuerier{err: errors.New("connection refused")}))
	})
	w.Close()
	stderr, err := io.ReadAll(r)
	require.NoError(t, err)

	assert.Contains(t, out, "example.google cannot be registered")
	assert.Equal(t, 1, output.Stat.Reserved)
	assert.Contains(t, string(stderr), "Verisign is not responding to RDAP lookups")
}
