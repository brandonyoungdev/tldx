package resolver

import (
	"fmt"

	"github.com/brandonyoungdev/tldx/internal/forsale"
)

// Only a registry's "not found" may produce StatusAvailable.
type Status string

const (
	StatusUnknown   Status = "unknown"
	StatusAvailable Status = "available"
	StatusTaken     Status = "taken"
	StatusReserved  Status = "reserved"
)

type Source string

const (
	SourceDNS       Source = "dns"
	SourceRDAP      Source = "rdap"
	SourceWHOIS     Source = "whois"
	SourceRegistrar Source = "registrar"
	SourceTLD       Source = "tld"
)

type NoLookupError struct{ TLD string }

func (e *NoLookupError) Error() string {
	return fmt.Sprintf(".%s has no public lookup service", e.TLD)
}

type Price struct {
	Currency     string `json:"currency"`
	Registration string `json:"registration"`
	Renewal      string `json:"renewal,omitempty"`
}

func (p Price) String() string {
	return p.Currency + " " + p.Registration
}

type Verdict struct {
	Status      Status
	Premium     bool
	Price       *Price
	Source      Source
	Details     string
	ForSale     *forsale.Info
	Eligibility string
}

type DomainSpec struct {
	Domain  string
	Keyword string
	Prefix  string
	Suffix  string
	TLD     string
}

type DomainResult struct {
	Domain    string
	Available bool
	Status    Status
	Premium   bool
	Price     *Price
	Source    Source
	Details   string
	Error     error
	Keyword   string
	Prefix    string
	Suffix    string
	TLD       string
	ForSale   *forsale.Info

	Eligibility string
	RegisterURL string
}

type EncodableDomainResult struct {
	Domain    string        `json:"domain"`
	Available bool          `json:"available"`
	Status    Status        `json:"status"`
	Premium   bool          `json:"premium,omitempty"`
	Price     *Price        `json:"price,omitempty"`
	Source    Source        `json:"source,omitempty"`
	Details   string        `json:"details,omitempty"`
	Error     string        `json:"error,omitempty"`
	Keyword   string        `json:"keyword,omitempty"`
	Prefix    string        `json:"prefix,omitempty"`
	Suffix    string        `json:"suffix,omitempty"`
	TLD       string        `json:"tld,omitempty"`
	ForSale   *forsale.Info `json:"for_sale,omitempty"`

	Eligibility string `json:"eligibility,omitempty"`
	RegisterURL string `json:"register_url,omitempty"`
}

func newResult(spec DomainSpec, v Verdict, err error) DomainResult {
	if err != nil {
		v.Status = StatusUnknown
	}
	return DomainResult{
		Domain:    spec.Domain,
		Available: v.Status == StatusAvailable,
		Status:    v.Status,
		Premium:   v.Premium,
		Price:     v.Price,
		Source:    v.Source,
		Details:   v.Details,
		Error:     err,
		Keyword:   spec.Keyword,
		Prefix:    spec.Prefix,
		Suffix:    spec.Suffix,
		TLD:       spec.TLD,
		ForSale:   v.ForSale,

		Eligibility: v.Eligibility,
	}
}

func (result DomainResult) EffectiveStatus() Status {
	switch {
	case result.Error != nil:
		return StatusUnknown
	case result.Status != "":
		return result.Status
	case result.Available:
		return StatusAvailable
	default:
		return StatusTaken
	}
}

func (result DomainResult) AsEncodable() EncodableDomainResult {
	errMsg := ""
	if result.Error != nil {
		errMsg = result.Error.Error()
	}
	status := result.EffectiveStatus()
	return EncodableDomainResult{
		Domain:    result.Domain,
		Available: status == StatusAvailable,
		Status:    status,
		Premium:   result.Premium,
		Price:     result.Price,
		Source:    result.Source,
		Details:   result.Details,
		Error:     errMsg,
		Keyword:   result.Keyword,
		Prefix:    result.Prefix,
		Suffix:    result.Suffix,
		TLD:       result.TLD,
		ForSale:   result.ForSale,

		Eligibility: result.Eligibility,
		RegisterURL: result.RegisterURL,
	}
}
