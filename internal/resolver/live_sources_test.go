package resolver

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/brandonyoungdev/tldx/internal/config"
	"github.com/openrdap/rdap"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewResolverService_LiveSources(t *testing.T) {
	t.Setenv("TLDX_CACHE", filepath.Join(t.TempDir(), "rdap.json"))
	app := config.NewTldxContext()
	app.Config.ConcurrencyLimit = 7
	s := NewResolverService(app)

	live, ok := s.rdapQuerier.(liveRDAP)
	require.True(t, ok)
	assert.Equal(t, 7, live.http.Transport.(*http.Transport).MaxIdleConnsPerHost)
	assert.NotNil(t, s.whoisFn)
	assert.NotNil(t, s.nsLookupFn)
	assert.NotNil(t, s.txtLookupFn)
	assert.NotNil(t, s.cooldowns)
}

func TestLiveWHOIS(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer l.Close()
	go func() {
		conn, err := l.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		query, _ := bufio.NewReader(conn).ReadString('\n')
		fmt.Fprintf(conn, "No match for %s", query)
	}()

	text, err := liveWHOIS("example.com", l.Addr().String())
	require.NoError(t, err)
	assert.Contains(t, text, "No match for example.com")
}

func TestLookupNS_Cancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	hosts, err := lookupNS(ctx, "example.com.")
	assert.Error(t, err)
	assert.Empty(t, hosts)
}

func TestQueryRDAP_BadReplies(t *testing.T) {
	s := NewResolverService(config.NewTldxContext(), WithRDAPQuerier(rdapFunc(func(*rdap.Request) (*rdap.Response, error) {
		return &rdap.Response{Object: &rdap.Nameserver{}}, nil
	})))
	_, r := s.queryRDAP(context.Background(), "example.com", "https://rdap.example/")
	assert.Equal(t, replyRefused, r.kind)
	assert.ErrorContains(t, r.err, "unexpected object")

	_, r = s.queryRDAP(context.Background(), "example.com", "://bad")
	assert.Equal(t, replyRefused, r.kind)
	assert.ErrorContains(t, r.err, "server address")
}

func TestIsRegistry404_PlainText(t *testing.T) {
	assert.True(t, isRegistry404([]byte("Not Found")))
}

func TestQueryWHOIS_Cancelled(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	s := NewResolverService(config.NewTldxContext(), WithWhoisFetcher(func(string, ...string) (string, error) {
		<-release
		return "", nil
	}))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, r := s.queryWHOIS(ctx, "example.com", "whois.example")
	assert.Equal(t, replyFailed, r.kind)
	assert.ErrorIs(t, r.err, context.Canceled)
}

func TestMultiError(t *testing.T) {
	err := multiError{context.Canceled, context.DeadlineExceeded}
	assert.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Equal(t, "context canceled; context deadline exceeded", err.Error())
}

func TestOutage_String(t *testing.T) {
	until := time.Now().Add(time.Hour)
	tlds := []string{"a", "b", "c", "d", "e", "f", "g"}
	for _, c := range []struct {
		o    Outage
		want string
	}{
		{Outage{Registry: "Verisign", Service: SourceRDAP, TLDs: []string{"com"}, Names: 3},
			"Verisign is not responding to RDAP lookups. Affects .com: 3 name(s) were answered another way."},
		{Outage{Registry: "Verisign", Service: SourceWHOIS, Blocked: true, Estimated: true, Until: &until, TLDs: []string{"com"}, Names: 2, Unknown: 2},
			"It did not say for how long; tldx will try again after " + clock(until) + ". Affects .com: 2 name(s) could not be checked."},
		{Outage{Registry: "Verisign", Service: SourceRDAP, Blocked: true, Until: &until, TLDs: tlds, Names: 10, Unknown: 4},
			"Affects .a, .b, .c, .d, .e and 2 more: 4 name(s) could not be checked, 6 were answered another way."},
	} {
		assert.Contains(t, c.o.String(), c.want)
	}
}

func TestOutages_Order(t *testing.T) {
	s := NewResolverService(config.NewTldxContext())
	s.outages.all = map[string]*Outage{
		"1": {Registry: "B", Service: SourceRDAP, Unknown: 1},
		"2": {Registry: "A", Service: SourceRDAP, Unknown: 1},
		"3": {Registry: "C", Service: SourceRDAP, Unknown: 5},
	}
	var order []string
	for _, o := range s.Outages() {
		order = append(order, o.Registry)
	}
	assert.Equal(t, []string{"C", "A", "B"}, order, "most unknown names first, then by name")
}
