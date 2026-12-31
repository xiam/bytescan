package core

import (
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/xiam/bytescan"
	"github.com/xiam/bytescan/internal/fingerprint"
)

func TestFingerprintFormatVersion(t *testing.T) {
	rules := []fingerprint.Rule{{Type: "A", Start: Literal("ab")}}
	now, ok := fingerprintAt(rules, codeFormatVersion, false)
	require.True(t, ok)
	next, ok := fingerprintAt(rules, codeFormatVersion+1, false)
	require.True(t, ok)
	assert.NotEqual(t, now, next, "the version of the format does not enter the fingerprint")

	viaBridge, ok := fingerprint.Of(rules)
	require.True(t, ok)
	assert.Equal(t, now, viaBridge, "the bridge does not use the version of the format")
}

// otherMatcher is a matcher that the fingerprint does not know.
type otherMatcher struct{}

func (otherMatcher) step(int, rune) (int, bool, bool) { return 0, false, false }

func TestFingerprintUnknownParts(t *testing.T) {
	nodes := map[string]*node{
		"an unknown matcher": leafNode(otherMatcher{}),
		"an opaque leaf": opaqueNode(func(bytescan.Symbol) (bytescan.Rule, bytescan.State) {
			return nil, bytescan.StateReject
		}),
		"a lookahead": {kind: nodeFollowedBy, parts: []*node{
			leafNode(literalMatcher{lit: []rune("a")}),
			leafNode(literalMatcher{lit: []rune("b")}),
		}},
		"an unknown kind": {kind: nodeNotFollowedBy + 1},
		"a sequence with an unknown part": {kind: nodeSeq, parts: []*node{
			leafNode(literalMatcher{lit: []rune("a")}),
			leafNode(otherMatcher{}),
		}},
	}
	for name, n := range nodes {
		t.Run(name, func(t *testing.T) {
			assert.False(t, partOf(n).ok)
		})
	}
}

func TestIsCoreRule(t *testing.T) {
	assert.True(t, isCoreRule(Literal("a")))
	assert.True(t, isCoreRule(Literal("ab")))
	assert.True(t, isCoreRule(Sequence(Literal("a"), Literal("b"))))
	assert.True(t, isCoreRule(Keyword("if", ASCIIWord)))
	assert.False(t, isCoreRule(nil))
	assert.False(t, isCoreRule(AtLineStart(Literal("a"))))
	assert.False(t, isCoreRule(func(bytescan.Symbol) (bytescan.Rule, bytescan.State) {
		return nil, bytescan.StateReject
	}))
}

// TestFingerprintKeepsNoRule checks that the part of a node lives in the node
// and that nothing else keeps it: once the rule is gone, its node is freed, so
// a program that builds many rules over time keeps the parts of the rules that
// it still holds, and no others.
func TestFingerprintKeepsNoRule(t *testing.T) {
	freed := make(chan struct{})
	func() {
		rule := Sequence(Literal("ab"), RuneRun(ASCIIDigit))
		n := nodeOf("test", 0, rule)
		runtime.SetFinalizer(n, func(*node) { close(freed) })

		_, ok := fingerprintOf([]fingerprint.Rule{{Type: "A", Start: rule}})
		require.True(t, ok)
		require.NotNil(t, n.part.Load(), "the fingerprint kept no part in the node")
	}()

	deadline := time.After(10 * time.Second)
	for {
		runtime.GC()
		select {
		case <-freed:
			return
		case <-deadline:
			t.Fatal("the node of a rule that is gone was not freed")
		case <-time.After(10 * time.Millisecond):
		}
	}
}
