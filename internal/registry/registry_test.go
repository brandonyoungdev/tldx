package registry

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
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
	reply := `{"publication":"2030-01-01T00:00:00Z","services":[[["COM","net"],["http://a.example/","https://a.example/"]],[["bad"]],[["org"],[]]]}`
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

func TestCachePath(t *testing.T) {
	t.Setenv("TLDX_CACHE", "/somewhere/rdap.json")
	path, err := cachePath()
	require.NoError(t, err)
	assert.Equal(t, "/somewhere/rdap.json", path)

	t.Setenv("TLDX_CACHE", "")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", "")
	path, err = cachePath()
	require.NoError(t, err)
	assert.Equal(t, filepath.Join("tldx", "rdap.json"), filepath.Join(filepath.Base(filepath.Dir(path)), filepath.Base(path)))
}

func TestNoCacheDir(t *testing.T) {
	t.Setenv("TLDX_CACHE", "")
	for _, name := range []string{"HOME", "XDG_CACHE_HOME", "LocalAppData"} {
		t.Setenv(name, "")
	}
	_, ok := readCache()
	assert.False(t, ok)
	RefreshInBackground(context.Background())

	c := LoadCooldowns()
	c.Save("rdap a", Block{Until: time.Now().Add(time.Hour)})
	_, ok = c.Get("rdap a")
	assert.True(t, ok, "blocks still count for this run")
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestRefreshInBackground(t *testing.T) {
	var requests atomic.Int32
	http.DefaultClient.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		requests.Add(1)
		assert.Equal(t, bootstrapURL, r.URL.String())
		body := `{"publication":"2030-01-01T00:00:00Z","services":[[["com"],["https://a.example/"]]]}`
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	t.Cleanup(func() { http.DefaultClient.Transport = nil })

	path := filepath.Join(t.TempDir(), "rdap.json")
	t.Setenv("TLDX_CACHE", path)
	require.NoError(t, os.WriteFile(path, []byte("{}"), 0o600))
	RefreshInBackground(context.Background())

	old := time.Now().Add(-2 * cacheMaxAge)
	require.NoError(t, os.Chtimes(path, old, old))
	RefreshInBackground(context.Background())
	require.Eventually(t, func() bool { _, ok := readCache(); return ok }, 5*time.Second, 5*time.Millisecond)
	assert.EqualValues(t, 1, requests.Load(), "only the old file is refreshed")
}

func TestFetchBootstrap_Errors(t *testing.T) {
	_, err := FetchBootstrap(context.Background(), http.DefaultClient, "://bad")
	assert.Error(t, err)
	_, err = FetchBootstrap(context.Background(), http.DefaultClient, "http://127.0.0.1:1")
	assert.Error(t, err)
}

func TestWriteFile_Errors(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "file")
	require.NoError(t, os.WriteFile(file, nil, 0o600))
	assert.Error(t, writeFile(filepath.Join(file, "rdap.json"), nil), "the parent is a file")
	assert.Error(t, writeFile(dir, nil), "the target is a directory")

	locked := filepath.Join(dir, "locked")
	require.NoError(t, os.Mkdir(locked, 0o500))
	if os.Geteuid() != 0 {
		assert.Error(t, writeFile(filepath.Join(locked, "rdap.json"), nil), "the folder is read-only")
	}
}

func TestLoad(t *testing.T) {
	assert.Panics(t, func() { load([]byte("{half")) })

	path := filepath.Join(t.TempDir(), "rdap.json")
	t.Setenv("TLDX_CACHE", path)
	newer := Servers{Published: "2999-01-01T00:00:00Z", RDAP: map[string][]string{"https://rdap.example/": {"zz"}}}
	data, err := json.Marshal(newer)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, data, 0o600))
	assert.Equal(t, "https://rdap.example/", load(embedded).Lookup("x.zz").RDAP, "a newer cache replaces the embedded RDAP list")
}

func TestPickHTTPS(t *testing.T) {
	assert.Equal(t, "https://b", pickHTTPS([]string{"http://a", "https://b"}))
	assert.Equal(t, "http://a", pickHTTPS([]string{"http://a"}))
	assert.Empty(t, pickHTTPS(nil))
}

func TestOperator(t *testing.T) {
	table := Default()
	rdap := func(tld string) string { return table.Backend(table.Lookup("x." + tld).RDAP) }
	assert.Equal(t, "Identity Digital", table.Operator("rdap", rdap("digital")))
	assert.Equal(t, "rdap.denic.de", table.Operator("rdap", rdap("de")))
	assert.Equal(t, "whois.nic.it", table.Operator("whois", table.Backend("whois.nic.it")))
	assert.Equal(t, "unknown.example", table.Operator("rdap", "unknown.example"))
}

func TestActiveCooldowns(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rdap.json")
	t.Setenv("TLDX_CACHE", path)
	table := Default()
	key := CooldownKey("rdap", table.Backend(table.Lookup("x.de").RDAP))
	LoadCooldowns().Save(key, Block{Until: time.Now().Add(time.Hour), Stated: true})

	active := LoadCooldowns().Active(table)
	require.Len(t, active, 1)
	assert.Equal(t, "rdap.denic.de", active[0].Registry)
	assert.Equal(t, []string{"de"}, active[0].TLDs)

	bad := filepath.Join(filepath.Dir(path), "cooldowns.json")
	require.NoError(t, os.WriteFile(bad, []byte("{half"), 0o600))
	assert.Empty(t, LoadCooldowns().Active(table))

	stale := map[string]Block{"no-space": {Until: time.Now().Add(time.Hour)}, key: {Until: time.Now().Add(-time.Hour)}}
	data, err := json.Marshal(stale)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(bad, data, 0o600))
	assert.Empty(t, LoadCooldowns().Active(table), "expired and malformed entries are skipped")

	blocked := loadCooldowns(filepath.Dir(path))
	assert.Error(t, blocked.Clear(), "the path is a directory with files in it")
}

func TestTLDs(t *testing.T) {
	tlds := Default().TLDs()
	assert.True(t, slices.IsSorted(tlds))
	assert.Contains(t, tlds, "com")
	assert.Contains(t, tlds, "gr")
}
