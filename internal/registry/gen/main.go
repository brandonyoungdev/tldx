// Command gen rebuilds servers.json from IANA and ICANN.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/brandonyoungdev/tldx/internal/registry"
)

const (
	tldListURL = "https://data.iana.org/TLD/tlds-alpha-by-domain.txt"
	ianaWHOIS  = "whois.iana.org:43"
	workers    = 5
	attempts   = 4
)

func main() {
	out := flag.String("out", "servers.json", "file to write")
	flag.Parse()

	ctx := context.Background()
	servers, err := registry.FetchBootstrap(ctx, http.DefaultClient, "https://data.iana.org/rdap/dns.json")
	if err != nil {
		log.Fatal(err)
	}
	tlds, err := fetchTLDs(ctx)
	if err != nil {
		log.Fatal(err)
	}
	whois, err := fetchWHOIS(tlds)
	if err != nil {
		log.Fatal(err)
	}

	hasRDAP := map[string]bool{}
	for _, list := range servers.RDAP {
		slices.Sort(list)
		for _, tld := range list {
			hasRDAP[tld] = true
		}
	}
	servers.WHOIS = map[string][]string{}
	servers.None = []string{}
	for _, tld := range tlds {
		switch server := whois[tld]; {
		case server != "":
			servers.WHOIS[server] = append(servers.WHOIS[server], tld)
		case !hasRDAP[tld]:
			servers.None = append(servers.None, tld)
		}
	}

	servers.Backends, err = groupBackends(ctx, servers)
	if err != nil {
		log.Fatal(err)
	}
	servers.Closed, err = fetchClosed(ctx, tlds, time.Now())
	if err != nil {
		log.Fatal(err)
	}

	data, err := json.MarshalIndent(servers, "", " ")
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(*out, append(data, '\n'), 0o644); err != nil {
		log.Fatal(err)
	}
	log.Printf("%d TLDs: %d with RDAP, %d with neither service, %d shared backends, %d closed",
		len(tlds), len(hasRDAP), len(servers.None), len(servers.Backends),
		len(servers.Closed.Brand)+len(servers.Closed.Unopened))
}

func groupBackends(ctx context.Context, servers registry.Servers) (map[string][]string, error) {
	hosts := map[string]bool{}
	for server := range servers.RDAP {
		hosts[registry.Host(server)] = true
	}
	for server := range servers.WHOIS {
		hosts[server] = true
	}

	var (
		mu     sync.Mutex
		wg     sync.WaitGroup
		slots  = make(chan struct{}, 20)
		groups = map[string][]string{}
		failed int
	)
	for host := range hosts {
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			name := resolveBackend(ctx, host)
			mu.Lock()
			defer mu.Unlock()
			if name == "" {
				failed++
				return
			}
			groups[name] = append(groups[name], host)
		})
	}
	wg.Wait()

	if failed > len(hosts)/10 {
		return nil, fmt.Errorf("%d of %d server names did not resolve", failed, len(hosts))
	}
	for name, members := range groups {
		if len(members) < 2 {
			delete(groups, name)
			continue
		}
		slices.Sort(members)
	}
	return groups, nil
}

func resolveBackend(ctx context.Context, host string) string {
	name := host
	for range 8 {
		cname, err := net.DefaultResolver.LookupCNAME(ctx, name)
		cname = strings.ToLower(strings.TrimSuffix(cname, "."))
		if err != nil || cname == "" || cname == name {
			break
		}
		name = cname
	}
	if name != host {
		return name
	}
	addrs, err := net.DefaultResolver.LookupHost(ctx, host)
	if err != nil || len(addrs) == 0 {
		return ""
	}
	return slices.Min(addrs)
}

func fetchTLDs(ctx context.Context) ([]string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, tldListURL, http.NoBody)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetch %s: %s", tldListURL, resp.Status)
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	var tlds []string
	for line := range strings.Lines(string(data)) {
		if line = strings.TrimSpace(line); line != "" && line[0] != '#' {
			tlds = append(tlds, strings.ToLower(line))
		}
	}
	slices.Sort(tlds)
	return tlds, nil
}

func fetchWHOIS(tlds []string) (map[string]string, error) {
	var (
		mu     sync.Mutex
		wg     sync.WaitGroup
		failed []string
		found  = make(map[string]string, len(tlds))
		work   = make(chan string)
	)
	for range workers {
		wg.Go(func() {
			for tld := range work {
				server, err := whoisServer(tld)
				mu.Lock()
				if err != nil {
					failed = append(failed, tld)
				}
				found[tld] = server
				mu.Unlock()
			}
		})
	}
	for _, tld := range tlds {
		work <- tld
	}
	close(work)
	wg.Wait()

	if len(failed) > 0 {
		return nil, fmt.Errorf("no answer from %s for: %s", ianaWHOIS, strings.Join(failed, " "))
	}
	return found, nil
}

// \s would run past a blank field into the next line.
var whoisField = regexp.MustCompile(`(?m)^whois:[ \t]*(\S+)`)

func whoisServer(tld string) (string, error) {
	var lastErr error
	for i := range attempts {
		time.Sleep(time.Duration(i) * time.Second)
		reply, err := query(tld)
		if err != nil {
			lastErr = err
			continue
		}
		if m := whoisField.FindStringSubmatch(reply); m != nil {
			return strings.ToLower(m[1]), nil
		}
		return "", nil
	}
	return "", lastErr
}

func query(tld string) (string, error) {
	conn, err := net.DialTimeout("tcp", ianaWHOIS, 10*time.Second)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	if _, err := fmt.Fprintf(conn, "%s\r\n", tld); err != nil {
		return "", err
	}
	data, err := io.ReadAll(conn)
	if err != nil {
		return "", err
	}
	if len(data) == 0 {
		return "", io.ErrUnexpectedEOF
	}
	return string(data), nil
}
