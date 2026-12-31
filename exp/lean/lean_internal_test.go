package lean

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xiam/bytescan/exp/matcher"
	"github.com/xiam/bytescan/rules/core"
)

// TestVMFallbackSticksAfterRestore verifies that a registered RuleSet built
// under UseVM(true) stays on the VM even after UseVM(false) is restored,
// including across SetPos rebuilds.
func TestVMFallbackSticksAfterRestore(t *testing.T) {
	rules := []Rule{
		{Type: "A", Rule: core.Literal("a")},
		{Type: "B", Rule: core.Literal("b")},
	}
	fp, tables, err := (matcher.Set{Name: "lean_vm_sticks", Rules: rules}).Encode()
	require.NoError(t, err)
	matcher.Register(fp, tables)

	prev := matcher.UseVM(true)
	rsVM := MustRuleSet(rules)
	matcher.UseVM(false)
	defer matcher.UseVM(prev)

	require.False(t, rsVM.UsesMatcher())

	sc := New([]byte("ab"))
	tok, err := sc.Next(rsVM)
	require.NoError(t, err)
	assert.Equal(t, Token{Type: "A", Off: 0, Len: 1, After: 0}, tok)
	require.NotNil(t, sc.vmSc)
	assert.False(t, matcher.InUse(sc.vmSc), "cached fallback scanner must stay on VM after UseVM(false)")

	// Rebuild after SetPos must also stay on VM.
	require.NoError(t, sc.SetPos(1))
	tok2, err := sc.Next(rsVM)
	require.NoError(t, err)
	assert.Equal(t, Token{Type: "B", Off: 1, Len: 1, After: 0}, tok2)
	require.NotNil(t, sc.vmSc)
	assert.False(t, matcher.InUse(sc.vmSc), "rebuilt fallback scanner must stay on VM after UseVM(false)")
}
