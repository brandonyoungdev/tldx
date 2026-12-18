package resolver

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/brandonyoungdev/tldx/internal/config"
	"github.com/stretchr/testify/assert"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestQueryRDAP(t *testing.T) {
	const domainJSON = `{"objectClassName":"domain","ldhName":"EXAMPLE.com","status":["%s"]}`
	cases := []struct {
		name       string
		code       int
		body       string
		retryAfter string
		status     Status
		kind       replyKind
	}{
		{"registered", 200, strings.Replace(domainJSON, "%s", "active", 1), "", StatusTaken, replyAnswered},
		{"reserved by the registry", 200, strings.Replace(domainJSON, "%s", "reserved", 1), "", StatusReserved, replyAnswered},
		{"a record for another name", 200, `{"objectClassName":"domain","ldhName":"other.com"}`, "", "", replyRefused},
		{"not JSON", 200, `<html>Welcome</html>`, "", "", replyRefused},
		{"404 with an RDAP error", 404, `{"errorCode":404}`, "", StatusAvailable, replyAnswered},
		{"404 without an error code, as Verisign sends", 404, `{"notices":[]}`, "", StatusAvailable, replyAnswered},
		{"404 with no body", 404, ``, "", StatusAvailable, replyAnswered},
		{"404 describing a free name, as SIDN sends", 404, `{"objectClassName":"domain","ldhName":"example.com","status":["free"]}`, "", StatusAvailable, replyAnswered},
		{"404 describing a registered name", 404, `{"objectClassName":"domain","ldhName":"example.com","status":["active"]}`, "", "", replyRefused},
		{"404 page from a proxy", 404, `<!doctype html><html></html>`, "", "", replyRefused},
		{"404 carrying another error", 404, `{"errorCode":500}`, "", "", replyRefused},
		{"429", 429, ``, "7", "", replyLimited},
		{"503 with a wait", 503, ``, "7", "", replyLimited},
		{"503", 503, ``, "", "", replyFailed},
		{"403 that means rate limited", 403, `<TITLE>Number of allowed queries exceeded. </TITLE>`, "", "", replyLimited},
		{"403", 403, `{"errorCode":403}`, "", "", replyRefused},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
				assert.Equal(t, "/v1/domain/example.com", r.URL.Path)
				h := http.Header{}
				if tc.retryAfter != "" {
					h.Set("Retry-After", tc.retryAfter)
				}
				return &http.Response{StatusCode: tc.code, Header: h, Request: r, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
			})}
			s := NewResolverService(config.NewTldxContext(), WithRDAPQuerier(liveRDAP{http: client}))

			v, r := s.queryRDAP(context.Background(), "example.com", "https://rdap.example/v1/")
			assert.Equal(t, tc.kind, r.kind, "%v", r.err)
			assert.Equal(t, tc.status, v.Status)
			if tc.retryAfter != "" {
				assert.Equal(t, 7*time.Second, r.retryAfter)
			}
			if tc.kind != replyAnswered {
				assert.Error(t, r.err)
			}
		})
	}
}

func TestParseRetryAfter(t *testing.T) {
	assert.Zero(t, parseRetryAfter(""))
	assert.Zero(t, parseRetryAfter("soon"))
	assert.Zero(t, parseRetryAfter("-5"))
	assert.Equal(t, 85171*time.Second, parseRetryAfter("85171"))
	at := time.Now().Add(time.Hour).UTC().Format(http.TimeFormat)
	assert.InDelta(t, time.Hour, parseRetryAfter(at), float64(2*time.Second))
}
