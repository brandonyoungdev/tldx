package resolver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/openrdap/rdap"
)

// rdapQuerier abstracts the RDAP client, allowing injection in tests.
type rdapQuerier interface {
	Do(req *rdap.Request) (*rdap.Response, error)
}

// openrdap's client is not safe for concurrent use.
type liveRDAP struct {
	http *http.Client
}

func (q liveRDAP) Do(req *rdap.Request) (*rdap.Response, error) {
	return (&rdap.Client{HTTP: q.http, UserAgent: "tldx"}).Do(req)
}

func (s *ResolverService) queryRDAP(ctx context.Context, domain, server string) (Verdict, reply) {
	ctx, cancel := context.WithTimeout(ctx, s.app.Config.ContextTimeout)
	defer cancel()

	// openrdap modifies the URL it is given.
	u, err := url.Parse(server)
	if err != nil {
		return Verdict{}, reply{kind: replyRefused, err: fmt.Errorf("RDAP server address: %w", err)}
	}
	req := (&rdap.Request{Type: rdap.DomainRequest, Query: domain, Server: u}).WithContext(ctx)

	resp, err := s.rdapQuerier.Do(req)
	if err != nil {
		return readRDAPError(resp, err)
	}
	return readRDAPDomain(resp, domain)
}

func readRDAPDomain(resp *rdap.Response, domain string) (Verdict, reply) {
	refuse := func(format string, args ...any) (Verdict, reply) {
		return Verdict{}, reply{kind: replyRefused, err: fmt.Errorf("RDAP: "+format, args...)}
	}

	d, ok := resp.Object.(*rdap.Domain)
	if !ok || d == nil {
		return refuse("unexpected object in response")
	}
	if name := strings.TrimSuffix(d.LDHName, "."); name != "" && !strings.EqualFold(name, domain) {
		return refuse("asked about %s but the answer is for %s", domain, name)
	}

	v := Verdict{Status: StatusTaken, Source: SourceRDAP, Details: "RDAP: registered"}
	if len(d.Status) > 0 {
		v.Details = "RDAP: " + strings.Join(d.Status, ", ")
	}
	if slices.ContainsFunc(d.Status, func(st string) bool { return strings.EqualFold(st, "reserved") }) {
		v.Status = StatusReserved
	}
	return v, reply{kind: replyAnswered}
}

var retryableError = regexp.MustCompile(`(?i)timeout|deadline exceeded|connection.*refused|connection reset|temporary|EOF`)

func readRDAPError(resp *rdap.Response, err error) (Verdict, reply) {
	wrapped := fmt.Errorf("RDAP: %w", err)

	var last *rdap.HTTPResponse
	if resp != nil && len(resp.HTTP) > 0 {
		last = resp.HTTP[len(resp.HTTP)-1]
	}

	clientErr, _ := errors.AsType[*rdap.ClientError](err)
	if clientErr != nil && clientErr.Type == rdap.ObjectDoesNotExist {
		if last != nil && !isRegistry404(last.Body) {
			return Verdict{}, reply{kind: replyRefused, err: errors.New("RDAP: the 404 did not come from the registry")}
		}
		return Verdict{Status: StatusAvailable, Source: SourceRDAP, Details: "RDAP: not registered"},
			reply{kind: replyAnswered}
	}

	if last != nil && last.Error != nil {
		if last.Response != nil && last.Response.StatusCode == http.StatusOK && len(last.Body) > 0 {
			return Verdict{}, reply{kind: replyRefused, err: fmt.Errorf("RDAP: unreadable reply: %w", last.Error)}
		}
		return Verdict{}, reply{kind: replyFailed, err: fmt.Errorf("RDAP: %w", last.Error)}
	}
	if last != nil && last.Response != nil {
		code := last.Response.StatusCode
		retryAfter := parseRetryAfter(last.Response.Header.Get("Retry-After"))
		wrapped = fmt.Errorf("RDAP: server answered %d %s", code, http.StatusText(code))
		switch {
		case code == http.StatusTooManyRequests,
			code == http.StatusServiceUnavailable && retryAfter > 0,
			code == http.StatusForbidden && limitNotice.Match(last.Body):
			return Verdict{}, reply{kind: replyLimited, err: wrapped, retryAfter: retryAfter}
		case code >= 500:
			return Verdict{}, reply{kind: replyFailed, err: wrapped}
		default:
			return Verdict{}, reply{kind: replyRefused, err: wrapped}
		}
	}

	if retryableError.MatchString(err.Error()) {
		return Verdict{}, reply{kind: replyFailed, err: wrapped}
	}
	return Verdict{}, reply{kind: replyRefused, err: wrapped}
}

// isRegistry404 rejects 404s from a proxy in front of the registry.
func isRegistry404(body []byte) bool {
	body = bytes.TrimSpace(body)
	if len(body) == 0 {
		return true
	}
	if body[0] == '<' {
		return false
	}
	var doc struct {
		ErrorCode int    `json:"errorCode"`
		LDHName   string `json:"ldhName"`
		Status    []string
	}
	if json.Unmarshal(body, &doc) != nil {
		return true
	}
	if doc.LDHName != "" {
		// SIDN describes the name in its 404.
		return slices.Contains(doc.Status, "free")
	}
	return doc.ErrorCode == 0 || doc.ErrorCode == http.StatusNotFound
}

func parseRetryAfter(value string) time.Duration {
	if value == "" {
		return 0
	}
	if seconds, err := strconv.Atoi(value); err == nil {
		return max(time.Duration(seconds)*time.Second, 0)
	}
	if at, err := http.ParseTime(value); err == nil {
		return max(time.Until(at), 0)
	}
	return 0
}
