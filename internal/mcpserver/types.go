package mcpserver

import (
	"github.com/brandonyoungdev/tldx/internal/forsale"
	"github.com/brandonyoungdev/tldx/internal/resolver"
)

// StatusUnknown means the lookup failed; never report it as available.
const (
	StatusAvailable = "available"
	StatusTaken     = "taken"
	StatusReserved  = "reserved"
	StatusUnknown   = "unknown"
)

// DomainCheck is separate from resolver.EncodableDomainResult, which backs the
// CLI's output formats.
type DomainCheck struct {
	Domain string `json:"domain" jsonschema_description:"The domain name this verdict is for."`
	Status string `json:"status" jsonschema_description:"One of \"available\", \"taken\", \"reserved\", or \"unknown\". \"reserved\" means the public cannot register it. \"unknown\" means there was no answer and says nothing about availability."`
	// Omitted when Status is "unknown", so a failed lookup is not read as free.
	Available   *bool           `json:"available,omitempty" jsonschema_description:"Omitted when status is \"unknown\"."`
	Premium     bool            `json:"premium,omitempty" jsonschema_description:"The domain is available, but at a premium price."`
	Price       *resolver.Price `json:"price,omitempty" jsonschema_description:"Yearly price at the registrar, when verification is configured."`
	Details     string          `json:"details,omitempty"`
	Eligibility string          `json:"eligibility,omitempty" jsonschema_description:"The domain is available, but only to these registrants."`
	RegisterURL string          `json:"register_url,omitempty" jsonschema_description:"Page where the domain can be bought at the price given, when verification is configured."`
	Error       string          `json:"error,omitempty"`
	Keyword     string          `json:"keyword,omitempty"`
	Prefix      string          `json:"prefix,omitempty"`
	Suffix      string          `json:"suffix,omitempty"`
	TLD         string          `json:"tld,omitempty"`
	ForSale     *forsale.Info   `json:"for_sale,omitempty"`
}

type CheckResponse struct {
	Results []DomainCheck `json:"results"`
	// Every domain resolved, including ones filtered out of Results.
	Checked   int  `json:"checked"`
	Available int  `json:"available_count"`
	Taken     int  `json:"taken_count"`
	Reserved  int  `json:"reserved_count,omitempty"`
	Errored   int  `json:"errored_count,omitempty"`
	ForSale   int  `json:"for_sale_count,omitempty"`
	Truncated bool `json:"truncated,omitempty"`
	// Not set when a limit was reached on purpose.
	Unchecked []string `json:"unchecked,omitempty" jsonschema_description:"Domains not checked because the call stopped early. Send them in another call."`

	DryRun  bool     `json:"dry_run,omitempty"`
	Planned int      `json:"planned,omitempty"`
	Domains []string `json:"domains,omitempty"`

	Outages []resolver.Outage `json:"outages,omitempty" jsonschema_description:"Registry servers that blocked this network or did not respond during the call. For a block, do not retry the affected tlds before until."`

	// Why results were cut short, and what to change on the next call.
	Note string `json:"note,omitempty"`
}

func fromResult(r resolver.DomainResult) DomainCheck {
	out := DomainCheck{
		Domain:  r.Domain,
		Details: r.Details,
		Keyword: r.Keyword,
		Prefix:  r.Prefix,
		Suffix:  r.Suffix,
		TLD:     r.TLD,
		ForSale: r.ForSale,
		Premium: r.Premium,
		Price:   r.Price,
		Status:  string(r.EffectiveStatus()),

		Eligibility: r.Eligibility,
		RegisterURL: r.RegisterURL,
	}

	if r.Error != nil {
		out.Error = r.Error.Error()
	}
	if out.Status != StatusUnknown {
		available := out.Status == StatusAvailable
		out.Available = &available
	}
	return out
}
