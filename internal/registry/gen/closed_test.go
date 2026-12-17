package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCountRegistrars(t *testing.T) {
	registrars, names, err := countRegistrars([]byte("\ufeffregistrar-name,iana-id,total-domains\n" +
		"One,292,20\n\"Two, Inc.\",146,3\nIdle,48,0\nThe registry,9999,40\nTotals,,63\n"))
	require.NoError(t, err)
	assert.Equal(t, []int{2, 23}, []int{registrars, names})

	for _, bad := range []string{"", "<html>\n"} {
		_, _, err := countRegistrars([]byte(bad))
		assert.Error(t, err)
	}
}
