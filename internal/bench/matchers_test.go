package bench

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/xiam/bytescan"
	"github.com/xiam/bytescan/bytesource"
	"github.com/xiam/bytescan/exp/matcher"
	"github.com/xiam/bytescan/exp/matcher/gen"
	"github.com/xiam/bytescan/rules/core"
)

// The tests of the generated matchers of markup (matchers_gen.go): the
// harness lexes markup with them, the committed files are what the generator
// writes now, and a rule changed after generation is caught.

// TestMarkupUsesMatcher checks that the three scanners of markup, as
// BenchmarkCase/markup builds them, use their generated matchers, and use the
// VM when matcher.UseVM forces it.
func TestMarkupUsesMatcher(t *testing.T) {
	c, ok := findCase("markup")
	require.True(t, ok, `findCase("markup") finds nothing`)

	for _, vm := range []bool{false, true} {
		was := matcher.UseVM(vm)
		_, scanners := c.drive(c.newCursor(bytes.NewReader(nil)))
		for i, sc := range scanners {
			assert.Equalf(t, !vm, matcher.InUse(sc), "matcher.UseVM(%t): scanner %d", vm, i)
		}
		matcher.UseVM(was)
	}
}

// TestColdMatcherChoice checks the path that the scanners of the cold cases
// of the matcher path choose: those of coldmarkup use their generated
// matchers, and those of coldmiss and coldreuse, whose rule sets have no
// generated matcher, use the VM.
func TestColdMatcherChoice(t *testing.T) {
	was := matcher.UseVM(false)
	defer matcher.UseVM(was)

	for name, want := range map[string]bool{"coldmarkup": true, "coldmiss": false, "coldreuse": false} {
		c, ok := findCase(name)
		require.Truef(t, ok, "findCase(%q) finds nothing", name)
		_, scanners := c.drive(c.newCursor(bytes.NewReader(nil)))
		for i, sc := range scanners {
			assert.Equalf(t, want, matcher.InUse(sc), "%s: scanner %d", name, i)
		}
	}
}

// TestMarkupMatchersUpToDate checks that matchers_gen.go and its test are the
// files that the generator writes now from the rules of markup, so that a
// change to the rules or to the generator that is not generated again fails.
// The file is the one of cmd/markupmatchers, written in a temporary directory.
func TestMarkupMatchersUpToDate(t *testing.T) {
	committed := []string{"matchers_gen.go", "matchers_gen_test.go"}
	f := gen.File{
		Package:  "bench",
		Path:     filepath.Join(t.TempDir(), "matchers_gen.go"),
		Command:  "go generate ./internal/bench",
		SetsFunc: "MarkupMatcherSets",
		Sets:     MarkupMatcherSets(),
	}
	require.NoError(t, f.Write())

	for _, name := range committed {
		want, err := os.ReadFile(filepath.Join(filepath.Dir(f.Path), name))
		require.NoError(t, err)
		got, err := os.ReadFile(name)
		require.NoError(t, err)
		assert.Truef(t, bytes.Equal(want, got), "%s is not what the generator writes now: run %s", name, f.Command)
	}
}

// TestMarkupMatchersStale edits a rule of markup after its matchers were
// generated, as an author who does not run go generate again would. A scanner
// of the edited rules uses the VM, because their fingerprint is not that of
// the generated file, and the check of the generated test fails, so CI
// catches the stale file.
func TestMarkupMatchersStale(t *testing.T) {
	was := matcher.UseVM(false)
	defer matcher.UseVM(was)

	sets := MarkupMatcherSets()
	require.Empty(t, bytescanCheckMatchers(sets), "the generated test fails on the rules it was generated from")

	// The edit: TICKS, the third rule of the inline scanner, reads runs of
	// "~" in place of runs of "`".
	edited := MarkupMatcherSets()
	require.Equal(t, mTicks, edited[0].Rules[2].Type)
	edited[0].Rules[2].Rule = core.RuneRun(core.RuneSet("~"))

	assert.True(t, matcher.InUse(scannerOf(sets[0])), "the scanner of the generated rules uses the VM")
	assert.False(t, matcher.InUse(scannerOf(edited[0])), "the scanner of the edited rules uses the stale matcher")

	errs := bytescanCheckMatchers(edited)
	require.Len(t, errs, 1, "the generated test does not fail on one edited rule set")
	assert.ErrorContains(t, errs[0], `rule set "inline": its rules do not give the matcher "inline" of matchers_gen.go`)
	assert.ErrorContains(t, errs[0], "run go generate ./internal/bench")
}

// scannerOf returns a scanner of the rules of set on a byte cursor.
func scannerOf(set matcher.Set) *bytescan.Scanner {
	sc := bytescan.NewWithCursor(bytesource.NewCursor(bytes.NewReader(nil)))
	for _, r := range set.Rules {
		sc.MustAddRule(r.Type, r.Rule)
	}
	return sc
}
