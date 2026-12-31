//go:build bench

package core_test

import (
	"bytes"
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/xiam/bytescan/internal/counters"
)

// TestMatcherCounters checks the engine counters of the matcher path
// (docs/specs/production-mode.md, "The counters"): a matcher step for each
// symbol but the synthetic end-of-input symbol, every token decided by the
// matcher, and no rule call. On the VM the counters of the matcher stay zero.
func TestMatcherCounters(t *testing.T) {
	set := autoSets()[0] // json
	register(t, set.rules)
	in := []byte(`{"a": [1, -2.5e3, true, null, "x"], "b": {}}`)
	vm, gen := pair(t, set.rules, func() io.Reader { return bytes.NewReader(in) })
	requireSame(t, "json", lexAll(vm.NextLookahead), lexAll(gen.NextLookahead))

	g, ok := counters.OfScanner(gen)
	require.True(t, ok)
	assert.Zero(t, g.RuleCalls, "rule calls on the matcher path")
	assert.Zero(t, g.Pushbacks)
	assert.Zero(t, g.MaxLive)
	assert.Equal(t, g.Tokens, g.MatcherTokens, "tokens decided by the matcher")
	assert.Positive(t, g.MatcherSteps)

	v, ok := counters.OfScanner(vm)
	require.True(t, ok)
	assert.Zero(t, v.MatcherSteps, "matcher steps on the VM")
	assert.Zero(t, v.MatcherTokens)
	assert.Positive(t, v.RuleCalls)

	// Both paths read the same symbols and commit the same tokens. The
	// matcher steps every symbol but the end-of-input symbol. The last token,
	// "}", is decided at its own byte, so the only end-of-input symbol is
	// the one of the last call, which returns io.EOF.
	assert.Equal(t, v.Symbols, g.Symbols)
	assert.Equal(t, v.Tokens, g.Tokens)
	assert.Equal(t, v.Abandons, g.Abandons)
	assert.Equal(t, v.StepBacks, g.StepBacks)
	assert.Equal(t, uint64(1), g.Abandons.EndOfInput)
	assert.Equal(t, g.Symbols-1, g.MatcherSteps)
}
