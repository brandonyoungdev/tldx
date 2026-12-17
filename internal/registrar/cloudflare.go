// Package registrar checks names and prices with a registrar.
package registrar

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/brandonyoungdev/tldx/internal/resolver"
)

const (
	cloudflareAPI   = "https://api.cloudflare.com/client/v4"
	cloudflareBatch = 20

	requestTimeout = 20 * time.Second
	maxReply       = 1 << 20

	TokenEnv   = "CLOUDFLARE_API_TOKEN"
	AccountEnv = "CLOUDFLARE_ACCOUNT_ID"
)

type Cloudflare struct {
	base, account, token string
	http                 *http.Client
}

func CloudflareFromEnv() (*Cloudflare, error) {
	token, account := os.Getenv(TokenEnv), os.Getenv(AccountEnv)
	if token == "" || account == "" {
		return nil, fmt.Errorf("verifying names uses Cloudflare Registrar: set %s and %s", TokenEnv, AccountEnv)
	}
	return &Cloudflare{base: cloudflareAPI, account: account, token: token, http: http.DefaultClient}, nil
}

func (c *Cloudflare) Name() string   { return "Cloudflare" }
func (c *Cloudflare) BatchSize() int { return cloudflareBatch }

type cloudflareReply struct {
	Success bool `json:"success"`
	Errors  []struct {
		Message string `json:"message"`
	} `json:"errors"`
	Result struct {
		Domains []cloudflareDomain `json:"domains"`
	} `json:"result"`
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
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()

	body, err := json.Marshal(map[string][]string{"domains": domains})
	if err != nil {
		return nil, err
	}
	address := c.base + "/accounts/" + url.PathEscape(c.account) + "/registrar/domain-check"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, address, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		// The error's URL contains the account ID.
		if urlErr, ok := errors.AsType[*url.Error](err); ok {
			err = urlErr.Err
		}
		return nil, fmt.Errorf("Cloudflare: %w", err)
	}
	defer resp.Body.Close()

	var reply cloudflareReply
	decodeErr := json.NewDecoder(io.LimitReader(resp.Body, maxReply)).Decode(&reply)
	if resp.StatusCode != http.StatusOK || decodeErr != nil || !reply.Success {
		reason := fmt.Sprintf("answered %d %s", resp.StatusCode, http.StatusText(resp.StatusCode))
		if len(reply.Errors) > 0 {
			reason += ": " + reply.Errors[0].Message
		}
		return nil, fmt.Errorf("Cloudflare %s", reason)
	}

	offers := make(map[string]resolver.Offer, len(reply.Result.Domains))
	for _, d := range reply.Result.Domains {
		offers[strings.ToLower(d.Name)] = d.offer()
	}
	return offers, nil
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
		o.Kind = resolver.OfferPremium
	case d.Registrable:
		o.Kind = resolver.OfferStandard
	case d.Reason == "domain_unavailable", d.Reason == "extension_disallows_registration":
		o.Kind = resolver.OfferRefused
	default:
		o.Kind = resolver.OfferUnsupported
	}
	return o
}
