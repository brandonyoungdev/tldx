package registry

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	bootstrapURL = "https://data.iana.org/rdap/dns.json"
	cacheMaxAge  = 7 * 24 * time.Hour
	maxBootstrap = 8 << 20
)

func cachePath() (string, error) {
	if override := os.Getenv("TLDX_CACHE"); override != "" {
		return override, nil
	}
	dir, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "tldx", "rdap.json"), nil
}

func readCache() (Servers, bool) {
	var s Servers
	path, err := cachePath()
	if err != nil {
		return s, false
	}
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, &s) != nil || len(s.RDAP) == 0 {
		return Servers{}, false
	}
	return s, true
}

func RefreshInBackground(ctx context.Context) {
	path, err := cachePath()
	if err != nil {
		return
	}
	if info, err := os.Stat(path); err == nil && time.Since(info.ModTime()) < cacheMaxAge {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		_ = refresh(ctx, http.DefaultClient, bootstrapURL, path)
	}()
}

func refresh(ctx context.Context, client *http.Client, url, path string) error {
	s, err := FetchBootstrap(ctx, client, url)
	if err != nil {
		return err
	}
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return writeFile(path, data)
}

func writeFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+"-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func FetchBootstrap(ctx context.Context, client *http.Client, url string) (Servers, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, http.NoBody)
	if err != nil {
		return Servers{}, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return Servers{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Servers{}, fmt.Errorf("registry: fetch %s: %s", url, resp.Status)
	}

	var file struct {
		Publication string       `json:"publication"`
		Services    [][][]string `json:"services"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBootstrap)).Decode(&file); err != nil {
		return Servers{}, fmt.Errorf("registry: decode %s: %w", url, err)
	}

	s := Servers{Published: file.Publication, RDAP: make(map[string][]string)}
	for _, service := range file.Services {
		if len(service) != 2 {
			continue
		}
		server := pickHTTPS(service[1])
		if server == "" {
			continue
		}
		for _, tld := range service[0] {
			s.RDAP[server] = append(s.RDAP[server], strings.ToLower(tld))
		}
	}
	if len(s.RDAP) == 0 {
		return Servers{}, fmt.Errorf("registry: %s lists no RDAP servers", url)
	}
	return s, nil
}

func pickHTTPS(urls []string) string {
	for _, u := range urls {
		if strings.HasPrefix(u, "https://") {
			return u
		}
	}
	if len(urls) > 0 {
		return urls[0]
	}
	return ""
}
