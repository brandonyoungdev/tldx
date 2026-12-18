package resolver

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Files are real replies, named <expected status>.<tld>.txt.
func TestReadWHOIS_RealReplies(t *testing.T) {
	files, err := filepath.Glob("testdata/whois/*.txt")
	require.NoError(t, err)
	require.NotEmpty(t, files)

	for _, file := range files {
		want, tld, _ := strings.Cut(strings.TrimSuffix(filepath.Base(file), ".txt"), ".")
		t.Run(want+" "+tld, func(t *testing.T) {
			text, err := os.ReadFile(file)
			require.NoError(t, err)

			name := "zq7tldxprobe4815." + tld
			if want == "taken" {
				name = "google." + tld
			}
			v, limited := readWHOIS(string(text), name)
			if want == "limited" {
				assert.True(t, limited)
				want = "unknown"
			} else {
				assert.False(t, limited)
			}
			assert.Equal(t, Status(want), v.Status)
		})
	}
}

func TestReadWHOIS_Wording(t *testing.T) {
	cases := []struct {
		name, text string
		want       Status
		premium    bool
		limited    bool
	}{
		{"reserved", "This name is reserved by the registry.", StatusReserved, false, false},
		{"brand protection", "Protected by the DPML Brand Protection policy.", StatusReserved, false, false},
		{"premium", "This platinum domain is available for purchase.", StatusAvailable, true, false},
		{"terms that mention no data", "No data may be used for marketing.\nNo entries in this database are guaranteed.", StatusUnknown, false, false},
		{"service problem", "Error: service not available", StatusUnknown, false, false},
		{"empty", "", StatusUnknown, false, false},
		{"limit", "Number of allowed queries exceeded.", StatusUnknown, false, true},
		{"limit described after the answer", "Domain not found.\nAnyone whose quota exceeded the fair use level is blocked.", StatusAvailable, false, false},
		{"contradiction", "Domain Name: x.io\nRegistrar: Example\nNo match for x.io", StatusUnknown, false, false},
		{"record for another name", "Domain Name: other.io\nRegistrar: Example", StatusUnknown, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v, limited := readWHOIS(tc.text, "x.io")
			assert.Equal(t, tc.want, v.Status)
			assert.Equal(t, tc.premium, v.Premium)
			assert.Equal(t, tc.limited, limited)
		})
	}
}
