package resolver

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/likexian/whois"
)

const whoisTimeout = 8 * time.Second

type whoisFunc func(domain string, servers ...string) (string, error)

func liveWHOIS(domain string, servers ...string) (string, error) {
	// Referrals lead to registrars, not the registry.
	return whois.NewClient().SetTimeout(whoisTimeout).SetDisableReferral(true).SetDisableStats(true).
		Whois(domain, servers...)
}

func (s *ResolverService) queryWHOIS(ctx context.Context, domain, server string) (Verdict, reply) {
	ctx, cancel := context.WithTimeout(ctx, whoisTimeout)
	defer cancel()

	type answer struct {
		text string
		err  error
	}
	ch := make(chan answer, 1)
	go func() {
		text, err := s.whoisFn(domain, server)
		ch <- answer{text, err}
	}()

	var a answer
	select {
	case <-ctx.Done():
		return Verdict{}, reply{kind: replyFailed, err: fmt.Errorf("WHOIS: %w", ctx.Err())}
	case a = <-ch:
	}

	v, limited := readWHOIS(a.text, domain)
	switch {
	case limited:
		return Verdict{}, reply{kind: replyLimited, err: errors.New("WHOIS: server is rate limiting")}
	case a.err != nil:
		return Verdict{}, reply{kind: replyFailed, err: fmt.Errorf("WHOIS: %w", a.err)}
	case v.Status == StatusUnknown:
		return Verdict{}, reply{kind: replyRefused, err: errors.New("WHOIS: reply not understood")}
	}
	return v, reply{kind: replyAnswered}
}

// Anchored to the start of a line to skip terms of use.
var (
	whoisReserved = regexp.MustCompile(`(?im)^[\s%>*]*(?:` +
		`this name is not available for registration` +
		`|(?:domain )?status:\s*(?:reserved|prohibited|blocked)` +
		`|.*\breserved by the registry\b` +
		`|.*\breserved domain name\b` +
		`|.*\bdomain cannot be registered\b` +
		`|.*\bcan ?not be registered online\b` +
		`|.*\bdpml brand protection\b` +
		`|.*\bsubscribes to the (?:uni eps|adultblock)\b)`)

	whoisPremium = regexp.MustCompile(`(?im)^.*\b(?:premium|platinum) domain is available for purchase\b`)

	whoisFree = regexp.MustCompile(`(?im)^[\s%>*\[\]]*(?:` +
		`(?:the )?(?:queried )?(?:domain|object)(?: name)? (?:is |was )?(?:not found|not registered|does not exist)\b` +
		`|(?:error:\s*(?:10\d:\s*)?)?no (?:match|data|entries|object|record|matching record)s?(?:(?: was| were)? found\b| for\b|[.!]*\s*$)` +
		`|(?:not|no|nothing) found\b` +
		`|[\w-]+(?:\.[\w-]+)+ is free[ \t\r]*$` +
		`|nincs talalat` +
		`|no_se_encontro_el_objeto` +
		`|(?:registration |domain )?status:\s*(?:free|available|not registered|no object found)\b` +
		`|domain "?\S+"? (?:is available for (?:purchase|registration)|(?:was )?not found)\b` +
		`|the domain (?:name )?(?:\S+ )?(?:has not been registered|was not found)\b` +
		`|the domain name you requested was not found\b` +
		`|error:\s*10\d:\s*domain is not registered\b` +
		`)`)

	limitNotice = regexp.MustCompile(`(?i)\b(?:(?:rate ?limit|quota|limit|(?:allowed )?queries) exceeded` +
		`|exceeded (?:the maximum allowable|your (?:query|allotted))` +
		`|(?:query rate|connection limit) reached` +
		`|server too busy|too many (?:requests|queries|connections)` +
		`|excessive quer|query limit controls)`)

	whoisRecord = regexp.MustCompile(`(?im)^\s*\[?\s*(?:registrar|registrar name|registrant|holder|titular|owner name` +
		`|creation date|created(?: on)?|registered(?: on)?|record created|record created on|expir\w*(?: date)?|paid-till` +
		`|nserver|name ?servers?(?: information)?|ns 1|domain name servers|state|登録年月日)\b`)

	whoisActive = regexp.MustCompile(`(?im)^\s*(?:registration |domain )?status\s*:\s*(?:connect|active|ok|registered|busy|client|server)`)
)

func readWHOIS(text, domain string) (v Verdict, limited bool) {
	v = Verdict{Status: StatusUnknown, Source: SourceWHOIS}

	named := strings.Contains(strings.ToLower(text), strings.ToLower(domain))
	taken := named && (whoisRecord.MatchString(text) || whoisActive.MatchString(text))

	switch free := whoisFree.MatchString(text); {
	case taken && free:
	case taken:
		v.Status = StatusTaken
		v.Details = "WHOIS: registered"
	case whoisReserved.MatchString(text):
		v.Status = StatusReserved
		v.Details = "WHOIS: the registry does not allow this name"
	case whoisPremium.MatchString(text):
		v.Status = StatusAvailable
		v.Premium = true
		v.Details = "WHOIS: available at a premium price"
	case isLimitNotice(text):
		return v, true
	case free:
		v.Status = StatusAvailable
		v.Details = "WHOIS: not registered"
	}
	return v, false
}

func isLimitNotice(text string) bool {
	limit := limitNotice.FindStringIndex(text)
	if limit == nil {
		return false
	}
	free := whoisFree.FindStringIndex(text)
	return free == nil || limit[0] < free[0]
}
