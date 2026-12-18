// Package registrar checks names and prices with a registrar.
package registrar

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/brandonyoungdev/tldx/internal/resolver"
)

const (
	cloudflareAPI   = "https://api.cloudflare.com/client/v4"
	cloudflareBatch = 20

	requestTimeout = 20 * time.Second
	maxReply       = 1 << 20

	maxLimitedTries  = 4
	defaultLimitWait = 30 * time.Second
	maxLimitWait     = 2 * time.Minute

	TokenEnv   = "CLOUDFLARE_API_TOKEN"
	AccountEnv = "CLOUDFLARE_ACCOUNT_ID"
)

type Cloudflare struct {
	base, account, token string
	http                 *http.Client

	// One request at a time, so the account's rate limit is respected.
	mu        sync.Mutex
	waitUntil time.Time
}

func NewCloudflare(token, account string) *Cloudflare {
	return &Cloudflare{base: cloudflareAPI, account: account, token: token, http: http.DefaultClient}
}

// LoadCloudflare uses the environment when CLOUDFLARE_API_TOKEN is set, and the saved login otherwise.
func LoadCloudflare() (*Cloudflare, error) {
	if token := os.Getenv(TokenEnv); token != "" {
		account := os.Getenv(AccountEnv)
		if account == "" {
			return nil, fmt.Errorf("%s is set but %s is not", TokenEnv, AccountEnv)
		}
		return NewCloudflare(token, account), nil
	}
	l, ok, err := LoadLogin()
	switch {
	case err != nil:
		return nil, err
	case !ok:
		return nil, errors.New(`verifying names uses Cloudflare Registrar: run "tldx login cloudflare" first`)
	}
	return NewCloudflare(l.Token, l.Account), nil
}

func (c *Cloudflare) Name() string   { return "Cloudflare" }
func (c *Cloudflare) BatchSize() int { return cloudflareBatch }

type cloudflareReply struct {
	Success bool `json:"success"`
	Errors  []struct {
		Message string `json:"message"`
	} `json:"errors"`
	Result json.RawMessage `json:"result"`
}

type cloudflareDomain struct {
	Name        string `json:"name"`
	Registrable bool   `json:"registrable"`
	Reason      string `json:"reason"`
	Tier        string `json:"tier"`
	Pricing     *struct {
		Currency     string `json:"currency"`
		Registration string `json:"registration_cost"`
		Renewal      string `json:"renewal_cost"`
	} `json:"pricing"`
}

func (c *Cloudflare) Check(ctx context.Context, domains []string) (map[string]resolver.Offer, error) {
	var result struct {
		Domains []cloudflareDomain `json:"domains"`
	}
	if err := c.callLimited(ctx, http.MethodPost, "/accounts/"+url.PathEscape(c.account)+"/registrar/domain-check",
		map[string][]string{"domains": domains}, &result); err != nil {
		return nil, err
	}

	offers := make(map[string]resolver.Offer, len(result.Domains))
	for _, d := range result.Domains {
		offers[strings.ToLower(d.Name)] = d.offer()
	}
	return offers, nil
}

type Account struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Accounts lists the accounts the token can use.
func (c *Cloudflare) Accounts(ctx context.Context) ([]Account, error) {
	var accounts []Account
	err := c.callLimited(ctx, http.MethodGet, "/accounts?per_page=50", nil, &accounts)
	return accounts, err
}

var errLimited = errors.New("Cloudflare answered 429 Too Many Requests")

func (c *Cloudflare) callLimited(ctx context.Context, method, path string, in, out any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	for tries := 1; ; tries++ {
		if wait := time.Until(c.waitUntil); wait > 0 {
			select {
			case <-time.After(wait):
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		err := c.call(ctx, method, path, in, out)
		if !errors.Is(err, errLimited) || tries == maxLimitedTries {
			return err
		}
	}
}

// rateLimit reads the RateLimit and Retry-After headers into the time of the next request.
func (c *Cloudflare) rateLimit(resp *http.Response) {
	now := time.Now()
	remaining, reset := -1, 0
	item, _, _ := strings.Cut(resp.Header.Get("Ratelimit"), ",")
	for _, param := range strings.Split(item, ";")[1:] {
		key, value, _ := strings.Cut(strings.TrimSpace(param), "=")
		n, err := strconv.Atoi(value)
		switch {
		case err != nil:
		case key == "r":
			remaining = n
		case key == "t":
			reset = n
		}
	}
	if remaining == 0 {
		c.waitUntil = now.Add(time.Duration(reset) * time.Second)
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		wait := time.Duration(reset) * time.Second
		if seconds, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil {
			wait = time.Duration(seconds) * time.Second
		}
		c.waitUntil = now.Add(cmp.Or(min(wait, maxLimitWait), defaultLimitWait))
	}
}

func (c *Cloudflare) call(ctx context.Context, method, path string, in, out any) error {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()

	var body io.Reader
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.http.Do(req)
	if err != nil {
		// The error's URL contains the account ID.
		if urlErr, ok := errors.AsType[*url.Error](err); ok {
			err = urlErr.Err
		}
		return fmt.Errorf("Cloudflare: %w", err)
	}
	defer resp.Body.Close()
	c.rateLimit(resp)
	if resp.StatusCode == http.StatusTooManyRequests {
		return errLimited
	}

	var reply cloudflareReply
	decodeErr := json.NewDecoder(io.LimitReader(resp.Body, maxReply)).Decode(&reply)
	if resp.StatusCode != http.StatusOK || decodeErr != nil || !reply.Success {
		reason := fmt.Sprintf("answered %d %s", resp.StatusCode, http.StatusText(resp.StatusCode))
		if len(reply.Errors) > 0 {
			reason += ": " + reply.Errors[0].Message
		}
		return fmt.Errorf("Cloudflare %s", reason)
	}
	if err := json.Unmarshal(reply.Result, out); err != nil {
		return fmt.Errorf("Cloudflare sent an unexpected reply: %w", err)
	}
	return nil
}

func registerURL(domain string) string {
	return "https://www.cloudflare.com/domains/search?q=" + url.QueryEscape(strings.ToLower(domain))
}

func (d cloudflareDomain) offer() resolver.Offer {
	o := resolver.Offer{Reason: d.Reason}
	if d.Pricing != nil {
		o.Price = &resolver.Price{
			Currency:     d.Pricing.Currency,
			Registration: d.Pricing.Registration,
			Renewal:      d.Pricing.Renewal,
		}
	}
	switch {
	case d.Tier == "premium", d.Reason == "domain_premium":
		o.Kind, o.URL = resolver.OfferPremium, registerURL(d.Name)
	case d.Registrable:
		o.Kind, o.URL = resolver.OfferStandard, registerURL(d.Name)
	case d.Reason == "domain_unavailable", d.Reason == "extension_disallows_registration":
		o.Kind = resolver.OfferRefused
	default:
		o.Kind = resolver.OfferUnsupported
	}
	return o
}
