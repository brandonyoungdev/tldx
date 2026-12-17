package main

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/brandonyoungdev/tldx/internal/registry"
)

const (
	agreementsURL = "https://www.icann.org/en/registry-agreements/csvdownload"
	reportURL     = "https://www.icann.org/sites/default/files/mrr/%[1]s/%[1]s-transactions-%[2]s-en.csv"
	pricesURL     = "https://api.porkbun.com/api/json/v3/pricing/get"

	// ICANN rate limits faster downloads.
	reportPause = time.Second
	refusedWait = time.Minute

	// More than this can be a public TLD with one registrar, such as .ovh.
	privateNames = 50
)

var errNotFound = errors.New("not found")

func fetchClosed(ctx context.Context, tlds []string, now time.Time) (registry.Closed, error) {
	var closed registry.Closed
	brands, others, err := fetchAgreements(ctx)
	if err != nil {
		return closed, err
	}
	onSale, err := fetchOnSale(ctx)
	if err != nil {
		return closed, err
	}

	closed.Brand, closed.Unopened = []string{}, []string{}
	for _, tld := range tlds {
		switch {
		case onSale[tld]:
		case brands[tld]:
			closed.Brand = append(closed.Brand, tld)
		case others[tld]:
			month, registrars, names, err := fetchReport(ctx, tld, now)
			if errors.Is(err, errNotFound) {
				continue
			}
			if err != nil {
				return closed, err
			}
			if registrars == 0 || registrars == 1 && names <= privateNames {
				closed.Unopened = append(closed.Unopened, tld)
			}
			closed.AsOf = max(closed.AsOf, month)
		}
	}
	return closed, nil
}

func fetchAgreements(ctx context.Context) (brands, others map[string]bool, err error) {
	data, err := download(ctx, agreementsURL)
	if err != nil {
		return nil, nil, err
	}
	rows, err := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(data, []byte("\ufeff")))).ReadAll()
	if err != nil {
		return nil, nil, fmt.Errorf("read %s: %w", agreementsURL, err)
	}
	if len(rows) == 0 {
		return nil, nil, fmt.Errorf("%s is empty", agreementsURL)
	}
	name, kind := slices.Index(rows[0], "Top Level Domain"), slices.Index(rows[0], "Agreement Type")
	if name < 0 || kind < 0 {
		return nil, nil, fmt.Errorf("%s has changed its columns: %v", agreementsURL, rows[0])
	}
	brands, others = map[string]bool{}, map[string]bool{}
	for _, row := range rows[1:] {
		if strings.Contains(row[kind], "Brand (Spec 13)") {
			brands[row[name]] = true
		} else {
			others[row[name]] = true
		}
	}
	if len(brands) < 100 {
		return nil, nil, fmt.Errorf("%s lists only %d brands", agreementsURL, len(brands))
	}
	return brands, others, nil
}

func fetchOnSale(ctx context.Context) (map[string]bool, error) {
	data, err := download(ctx, pricesURL)
	if err != nil {
		return nil, err
	}
	var reply struct {
		Pricing map[string]json.RawMessage `json:"pricing"`
	}
	if err := json.Unmarshal(data, &reply); err != nil {
		return nil, fmt.Errorf("read %s: %w", pricesURL, err)
	}
	if len(reply.Pricing) < 100 {
		return nil, fmt.Errorf("%s lists only %d TLDs", pricesURL, len(reply.Pricing))
	}
	onSale := map[string]bool{}
	for tld := range reply.Pricing {
		onSale[tld] = true
	}
	return onSale, nil
}

func fetchReport(ctx context.Context, tld string, now time.Time) (month string, registrars, names int, err error) {
	first := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	for back := 4; back <= 6; back++ {
		at := first.AddDate(0, -back, 0)
		time.Sleep(reportPause)
		data, err := download(ctx, fmt.Sprintf(reportURL, tld, at.Format("200601")))
		if errors.Is(err, errNotFound) {
			continue
		}
		if err != nil {
			return "", 0, 0, err
		}
		registrars, names, err = countRegistrars(data)
		if err != nil {
			return "", 0, 0, fmt.Errorf(".%s report: %w", tld, err)
		}
		return at.Format("2006-01"), registrars, names, nil
	}
	return "", 0, 0, errNotFound
}

func countRegistrars(report []byte) (registrars, names int, err error) {
	r := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(report, []byte("\ufeff"))))
	r.FieldsPerRecord = -1
	rows, err := r.ReadAll()
	if err != nil {
		return 0, 0, err
	}
	if len(rows) == 0 {
		return 0, 0, errors.New("empty")
	}
	id, total := slices.Index(rows[0], "iana-id"), slices.Index(rows[0], "total-domains")
	if id < 0 || total < 0 {
		return 0, 0, fmt.Errorf("unexpected columns: %v", rows[0])
	}
	for _, row := range rows[1:] {
		if len(row) <= max(id, total) || strings.EqualFold(strings.TrimSpace(row[0]), "totals") {
			continue
		}
		switch strings.TrimSpace(row[id]) {
		case "", "119", "9995", "9996", "9997", "9998", "9999":
			continue
		}
		if n, _ := strconv.Atoi(strings.TrimSpace(row[total])); n > 0 {
			registrars++
			names += n
		}
	}
	return registrars, names, nil
}

func download(ctx context.Context, url string) ([]byte, error) {
	for try := 1; ; try++ {
		data, status, err := get(ctx, url)
		switch {
		case err != nil:
			return nil, err
		case status == http.StatusOK:
			return data, nil
		// ICANN answers 400 for some missing reports.
		case status == http.StatusNotFound, status == http.StatusBadRequest:
			return nil, fmt.Errorf("%s: %w", url, errNotFound)
		case status == http.StatusTooManyRequests && try < attempts:
			time.Sleep(time.Duration(try) * refusedWait)
		default:
			return nil, fmt.Errorf("fetch %s: %d %s", url, status, http.StatusText(status))
		}
	}
}

func get(ctx context.Context, url string) ([]byte, int, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, http.NoBody)
	if err != nil {
		return nil, 0, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	return data, resp.StatusCode, err
}
