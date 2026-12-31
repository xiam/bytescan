package core_test

import (
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/xiam/bytescan"
	"github.com/xiam/bytescan/bytesource"
	"github.com/xiam/bytescan/exp/matcher"
	"github.com/xiam/bytescan/rules/core"
)

// The tests of the parts of a rule (docs/specs/production-mode.md,
// "Generated code and the fingerprint"): a part is computed once for every
// scanner that holds the rule value.

// countingClass returns a class of the vowels that counts its calls in calls.
// The fingerprint asks a class for its 256 answers each time it computes the
// part of the class, so the calls show whether it did.
func countingClass(calls *atomic.Int64) core.Class {
	return func(r rune) bool {
		calls.Add(1)
		return strings.ContainsRune("aeiou", r)
	}
}

// reuseRules returns a rule set with the class c.
func reuseRules(c core.Class) []core.AutomatonRule {
	return []core.AutomatonRule{
		{Type: "V", Rule: core.RuneRun(c)},
		{Type: "W", Rule: core.Sequence(core.Literal("w"), core.Optional(core.Rune(c)))},
	}
}

// registerOther registers the matcher of a set that no test of this file
// builds, so that the registry is not empty and every scanner on a byte cursor
// computes the fingerprint of its rules.
func registerOther(t *testing.T) {
	t.Helper()
	register(t, []core.AutomatonRule{{Type: "OTHER", Rule: core.Literal("reuse-other")}})
}

// TestFingerprintPartsReused checks that a scanner computes the parts of
// the rule values that an earlier scanner already used once, and only
// combines them; that rule values built again are computed again; and that
// both give the same fingerprint.
func TestFingerprintPartsReused(t *testing.T) {
	registerOther(t)
	var calls atomic.Int64
	rules := reuseRules(countingClass(&calls))

	first := newScanner(t, bytesource.NewCursor(strings.NewReader("ae")), rules, false)
	require.False(t, matcher.InUse(first), "a matcher fits a set with no generated code")
	computed := calls.Load()
	require.NotZero(t, computed, "the first scanner computed no part of the class")

	for i := 0; i < 3; i++ {
		newScanner(t, bytesource.NewCursor(strings.NewReader("ae")), rules, false)
	}
	assert.Equal(t, computed, calls.Load(), "a scanner computed again the parts of rule values that it shares")

	fresh := reuseRules(countingClass(&calls))
	newScanner(t, bytesource.NewCursor(strings.NewReader("ae")), fresh, false)
	assert.Greater(t, calls.Load(), computed, "rule values built again reuse the parts of others")

	assert.Equal(t, mustSum(t, asFpRules(rules)...), mustSum(t, asFpRules(fresh)...))
}

// TestFingerprintConcurrentBuilds builds scanners of one set of rule values
// at the same time, before any of them computed a part, and checks that every
// fingerprint is the one of the same rules built anew. Run it with -race.
func TestFingerprintConcurrentBuilds(t *testing.T) {
	registerOther(t)
	was := matcher.UseVM(false)
	defer matcher.UseVM(was)

	var calls atomic.Int64
	rules := reuseRules(countingClass(&calls))
	want := mustSum(t, asFpRules(reuseRules(countingClass(&calls)))...)

	const builders = 16
	same := make([]bool, builders)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < builders; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			sc := bytescan.NewWithCursor(bytesource.NewCursor(strings.NewReader("ae")))
			for _, r := range rules {
				sc.MustAddRule(r.Type, r.Rule)
			}
			matcher.InUse(sc)
			sum, ok := sumOf(asFpRules(rules)...)
			same[i] = ok && sum == want
		}(i)
	}
	close(start)
	wg.Wait()

	for i, ok := range same {
		assert.Truef(t, ok, "builder %d: another fingerprint", i)
	}
}

// asFpRules returns rules as the rules of sumOf.
func asFpRules(rules []core.AutomatonRule) []fpRule {
	out := make([]fpRule, len(rules))
	for i, r := range rules {
		out[i] = fpRule{typ: string(r.Type), rule: r.Rule}
	}
	return out
}
