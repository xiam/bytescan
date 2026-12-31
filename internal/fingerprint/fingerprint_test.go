package fingerprint_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/xiam/bytescan"
	"github.com/xiam/bytescan/internal/fingerprint"
	"github.com/xiam/bytescan/rules/core"
)

// The bridge holds the function of rules/core once rules/core is loaded,
// which the import of this test does.
func TestOfThroughCore(t *testing.T) {
	pure := []fingerprint.Rule{{Type: "A", Start: core.Literal("a")}}
	sum, ok := fingerprint.Of(pure)
	assert.True(t, ok)
	assert.NotEqual(t, fingerprint.Sum{}, sum)

	hand := []fingerprint.Rule{{Type: "A", Start: bytescan.Rule(func(bytescan.Symbol) (bytescan.Rule, bytescan.State) {
		return nil, bytescan.StateReject
	})}}
	_, ok = fingerprint.Of(hand)
	assert.False(t, ok)

	_, ok = fingerprint.Of(nil)
	assert.False(t, ok)
}
