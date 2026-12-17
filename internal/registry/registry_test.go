package registry

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "tldx-registry-test")
	if err != nil {
		panic(err)
	}
	os.Setenv("TLDX_CACHE", filepath.Join(dir, "rdap.json"))
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

func TestEmbeddedTable(t *testing.T) {
	table := Default()

	com := table.Lookup("example.com")
	assert.Equal(t, "rdap.verisign.com", Host(com.RDAP))
	assert.NotEmpty(t, com.WHOIS)
	assert.True(t, com.Exists)

	io := table.Lookup("example.io")
	assert.Empty(t, io.RDAP)
	assert.NotEmpty(t, io.WHOIS)

	gr := table.Lookup("example.gr")
	assert.Equal(t, Route{TLD: "gr", Exists: true}, gr)

	assert.False(t, table.Lookup("example.notarealtld").Exists)
	assert.Equal(t, "uk", table.Lookup("EXAMPLE.co.uk.").TLD)

	assert.Equal(t, table.Backend(table.Lookup("a.design").RDAP), table.Backend(table.Lookup("a.club").RDAP))
}

func TestWhoMayRegister(t *testing.T) {
	table := Default()
	closed := Servers{}.Closed
	require.NoError(t, json.Unmarshal(embedded, &struct {
		Closed *Closed `json:"closed"`
	}{&closed}))

	month, err := time.Parse("2006-01", closed.AsOf)
	require.NoError(t, err)

	for tld, want := range map[string]string{
		"google": ".google is closed to the public",
		"goog":   ".goog is closed to the public",
		"author": ".author had not opened to the public as of " + month.Format("January 2006"),
	} {
		assert.Equal(t, want, table.Lookup("x."+tld).Closed)
	}
	for _, tld := range []string{"com", "dev", "io", "monster", "sbs", "ovh", "box", "bank", "gov"} {
		assert.Empty(t, table.Lookup("x."+tld).Closed, tld)
	}

	for tld := range eligibility {
		r := table.Lookup("x." + tld)
		assert.True(t, r.Exists, tld)
		assert.Empty(t, r.Closed, "%s cannot be both closed and restricted", tld)
	}
	for _, tld := range private {
		assert.True(t, table.Lookup("x."+tld).Exists, tld)
		assert.NotContains(t, slices.Concat(closed.Brand, closed.Unopened), tld, "the generator finds this one now")
	}
}

func TestOverrides(t *testing.T) {
	table := Default()
	for _, tld := range Overridden() {
		r := table.Lookup("example." + tld)
		assert.True(t, r.Exists, tld)
		assert.NotEmpty(t, r.RDAP, tld)
	}
	assert.Empty(t, table.Lookup("example.ch").WHOIS)

	listed := NewTable(Servers{RDAP: map[string][]string{"https://official.example/": {"de"}}})
	assert.Equal(t, "https://official.example/", listed.Lookup("a.de").RDAP, "IANA's entry wins")
}

func TestLimits(t *testing.T) {
	assert.Equal(t, defaultRDAP, RDAPLimits("rdap.nic.fr"))
	assert.Equal(t, defaultWHOIS, WHOISLimits("whois.nic.it"))
	assert.Equal(t, 4, RDAPLimits(Default().Backend("https://rdap.nic.design/")).Concurrency)

	backends := map[string]bool{}
	table := Default()
	for _, server := range table.rdap {
		backends[table.Backend(server)] = true
	}
	for _, server := range table.whois {
		backends[table.Backend(server)] = true
	}
	for _, rule := range slices.Concat(rdapLimits, whoisLimits) {
		used := false
		for b := range backends {
			used = used || findLimits([]limitRule{rule}, b, Limits{}) == rule.Limits
		}
		assert.True(t, used, "no server matches %q", rule.suffix)
	}
}

func TestRefresh(t *testing.T) {
	reply := `{"publication":"2030-01-01T00:00:00Z","services":[[["COM","net"],["http://a.example/","https://a.example/"]],[["bad"]]]}`
	code := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(code)
		_, _ = w.Write([]byte(reply))
	}))
	defer srv.Close()

	path := filepath.Join(t.TempDir(), "sub", "rdap.json")
	t.Setenv("TLDX_CACHE", path)
	require.NoError(t, refresh(context.Background(), srv.Client(), srv.URL, path))
	cached, ok := readCache()
	require.True(t, ok)
	assert.Equal(t, []string{"com", "net"}, cached.RDAP["https://a.example/"])

	for _, bad := range []string{`{}`, `<html>`} {
		reply = bad
		assert.Error(t, refresh(context.Background(), srv.Client(), srv.URL, path))
	}
	code = http.StatusInternalServerError
	assert.Error(t, refresh(context.Background(), srv.Client(), srv.URL, path))
	_, ok = readCache()
	assert.True(t, ok)

	require.NoError(t, os.WriteFile(path, []byte("{half a fi"), 0o600))
	_, ok = readCache()
	assert.False(t, ok)
}

func TestCooldowns(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cooldowns.json")
	c := loadCooldowns(path)
	c.Save("rdap a", Block{time.Now().Add(time.Hour), true})
	c.Save("rdap b", Block{time.Now().Add(1000 * time.Hour), true})
	c.Save("rdap c", Block{time.Now().Add(-time.Hour), true})

	again := loadCooldowns(path)
	a, ok := again.Get("rdap a")
	assert.True(t, ok)
	assert.True(t, a.Stated)
	assert.WithinDuration(t, time.Now().Add(time.Hour), a.Until, 2*time.Second)
	b, _ := again.Get("rdap b")
	assert.WithinDuration(t, time.Now().Add(maxCooldown), b.Until, 2*time.Second)
	assert.False(t, b.Stated, "our cap is not what the server said")
	_, ok = again.Get("rdap c")
	assert.False(t, ok)

	require.NoError(t, os.WriteFile(path, []byte("null"), 0o600))
	loadCooldowns(path).Save("rdap d", Block{time.Now().Add(time.Hour), true})

	require.NoError(t, loadCooldowns(path).Clear())
	require.NoError(t, loadCooldowns(path).Clear(), "clearing twice is fine")
	assert.Empty(t, loadCooldowns(path).Active(Default()))
}
