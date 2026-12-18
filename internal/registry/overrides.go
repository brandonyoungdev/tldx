package registry

import (
	"strings"
	"time"
)

type override struct {
	RDAP         string
	ConfirmWHOIS bool
	BrokenWHOIS  bool
}

// Check a registered and a random name before adding a server.
var overrides = map[string]override{
	"af": {RDAP: "https://rdap.nic.af"},
	"ch": {RDAP: "https://rdap.nic.ch", BrokenWHOIS: true},
	"ci": {RDAP: "https://rdap.nic.ci"},
	"co": {RDAP: "https://rdap.registry.co/co"},
	"de": {RDAP: "https://rdap.denic.de"},
	"ga": {RDAP: "https://rdap.nic.ga"},
	"gl": {RDAP: "https://rdap.centralnic.com/gl"},
	"ki": {RDAP: "https://rdap.nic.ki"},
	"kn": {RDAP: "https://rdap.nic.kn"},
	"kz": {RDAP: "https://rdap.nic.kz"},
	"li": {RDAP: "https://rdap.nic.li", BrokenWHOIS: true},
	"mr": {RDAP: "https://rdap.nic.mr"},
	"my": {RDAP: "https://rdap.centralnic.com/my"},
	"mz": {RDAP: "https://rdap.nic.mz"},
	"sb": {RDAP: "https://rdap.nic.sb"},
	"so": {RDAP: "https://rdap.nic.so"},
	"sy": {RDAP: "https://rdap.nic.sy"},
	"td": {RDAP: "https://rdap.nic.td"},
	"us": {RDAP: "https://rdap.nic.us"},
}

type Limits struct {
	Concurrency int
	Burst       int
	Interval    time.Duration
}

type limitRule struct {
	suffix string
	Limits
}

var (
	defaultRDAP  = Limits{Concurrency: 10, Burst: 30, Interval: 100 * time.Millisecond}
	defaultWHOIS = Limits{Concurrency: 3, Burst: 10, Interval: 200 * time.Millisecond}

	rdapLimits = []limitRule{
		{"rdap.verisign.com", Limits{Concurrency: 15}},
		{"pubapi.registry.google", Limits{Concurrency: 5, Burst: 3, Interval: 700 * time.Millisecond}},
		// Blocks for 24 hours.
		{"rdap.identitydigital.services", Limits{Concurrency: 4, Burst: 20, Interval: 500 * time.Millisecond}},
		{".dnrs.godaddy", Limits{Concurrency: 4, Burst: 20, Interval: 500 * time.Millisecond}},
	}
	whoisLimits = []limitRule{
		{"whois.identitydigital.gtm.iddg.io", Limits{Concurrency: 5, Burst: 10, Interval: 125 * time.Millisecond}},
	}
)

func RDAPLimits(backend string) Limits  { return findLimits(rdapLimits, backend, defaultRDAP) }
func WHOISLimits(backend string) Limits { return findLimits(whoisLimits, backend, defaultWHOIS) }

func findLimits(rules []limitRule, backend string, fallback Limits) Limits {
	for _, r := range rules {
		if strings.HasSuffix(backend, r.suffix) {
			return r.Limits
		}
	}
	return fallback
}

var private = []string{
	"allfinanz",
	"crs",
	"globo",
	"gmo",
	"goog",
	"mma",
	"stockholm",

	"arpa",
}

// eligibility completes "<name> is available (... only)".
var eligibility = map[string]string{
	"edu": "accredited US colleges and universities",
	"gov": "US government bodies",
	"int": "treaty-based international organizations",
	"mil": "US military",

	"abogado":     "qualified lawyers and law firms",
	"aero":        "the aviation community",
	"bank":        "banks",
	"coop":        "cooperatives",
	"cpa":         "licensed CPAs and CPA firms",
	"creditunion": "credit unions",
	"law":         "qualified lawyers and legal institutions",
	"music":       "members of the music community",
	"ngo":         "non-governmental organizations",
	"ong":         "non-governmental organizations",
	"pharmacy":    "verified pharmacies",
	"post":        "the postal sector",
	"radio":       "the radio sector",
	"realtor":     "members of the US and Canadian realtor associations",

	"berlin": "registrants with a contact in Berlin",
	"bzh":    "registrants with a link to Brittany or its language and culture",
	"cat":    "the Catalan language and culture community",
	"eus":    "the Basque language and culture community",
	"nyc":    "New York City residents and organizations",
	"paris":  "registrants with a link to the Paris region",
	"quebec": "registrants with a link to Quebec",
	"scot":   "registrants with a link to Scotland",
	"swiss":  "Swiss organizations, residents and citizens",
	"wien":   "registrants with a link to Vienna",

	"au": "people and organizations with an Australian presence",
	"ca": "Canadian citizens, residents and organizations",
	"eu": "EEA residents and organizations, and EU citizens",
	"fr": "residents and organizations in the EU, EEA or Switzerland",
	"ie": "registrants with a link to Ireland",
	"it": "EEA, Swiss and UK residents, citizens and organizations",
	"jp": "people and organizations in Japan",
	"no": "Norwegian residents and organizations",
	"re": "residents and organizations in the EU, EEA or Switzerland",
	"sg": "registrants with a local contact in Singapore",
	"us": "people and organizations with a link to the US",
}
