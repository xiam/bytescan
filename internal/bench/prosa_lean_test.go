package bench

import (
	"bytes"
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xiam/bytescan"
	"github.com/xiam/bytescan/cursor"
	"github.com/xiam/bytescan/exp/lean"
	"github.com/xiam/bytescan/exp/matcher"
)

// TestProsaLeanUsesMatcher verifies that prosa-lean selects the generated
// matcher by default and falls back to the VM when UseVM(true) is set.
func TestProsaLeanUsesMatcher(t *testing.T) {
	prev := matcher.UseVM(false)
	defer matcher.UseVM(prev)

	rsGen := lean.MustRuleSet(prosaLeanRules())
	require.True(t, rsGen.UsesMatcher(), "prosa-lean must select the generated matcher")

	matcher.UseVM(true)
	rsVM := lean.MustRuleSet(prosaLeanRules())
	require.False(t, rsVM.UsesMatcher(), "prosa-lean must use the VM when UseVM(true) is set")
}

// TestProsaLeanControlOnly verifies that prosa-lean explicitly rejects
// non-control lanes instead of returning zero wrapper/instrumented counts.
func TestProsaLeanControlOnly(t *testing.T) {
	c, ok := findCase("prosa-lean")
	require.True(t, ok)
	in := []byte("[a]\n")
	for _, l := range []Lane{Wrapped, Instrumented} {
		_, err := lex(c, l, in, nop, nop)
		require.ErrorIs(t, err, errLaneBuild, "lane %s must be rejected for prosa-lean", l)
	}
}

// TestProsaLeanRunnerParseAndSlots verifies that the report runner schedules
// only the control lane for prosa-lean and that parseRun accepts hyphenated
// case names (prosa-byte and prosa-lean) with a GOMAXPROCS suffix.
func TestProsaLeanRunnerParseAndSlots(t *testing.T) {
	cLean, ok := findCase("prosa-lean")
	require.True(t, ok)
	assert.Equal(t, []slot{{lane: Control}}, slotsOf(cLean))

	leanOut := []byte("lane: control\nBenchmarkCase/prosa-lean-12\t1\t40208303 ns/op\t0 B/op\t0 allocs/op\n")
	_, procs, err := parseRun(leanOut, cLean, Control)
	require.NoError(t, err)
	assert.Equal(t, 12, procs)

	cByte, ok := findCase("prosa-byte")
	require.True(t, ok)
	byteOut := []byte("lane: control\nBenchmarkCase/prosa-byte-12\t1\t327698484 ns/op\t175238672 B/op\t1527655 allocs/op\n")
	_, procs, err = parseRun(byteOut, cByte, Control)
	require.NoError(t, err)
	assert.Equal(t, 12, procs)

	// Verify decide and caseReport.write succeed for a control-only lean case.
	lanes := map[Lane]map[string]stat{
		Control: {
			unitTime:   {Median: 0.040, Spread: 0.01, Bounded: true},
			unitAllocs: {Median: 0},
			unitBytes:  {Median: 0},
		},
	}
	status, ok := decide(lanes, nil, false)
	require.True(t, ok)
	assert.Equal(t, conclusive, status)

	cr := caseReport{
		c:      cLean,
		bytes:  4194316,
		status: status,
		lanes:  lanes,
	}
	var buf bytes.Buffer
	p := &printer{w: &buf}
	cr.write(p)
	require.NoError(t, p.err)
	assert.Contains(t, buf.String(), "## Case prosa-lean")
	assert.Contains(t, buf.String(), "Status: **conclusive**")
}

// TestProsaByteUsesMatcher verifies that prosa-byte selects the generated
// matcher on a byte cursor and falls back to the VM when UseVM(true) is set.
func TestProsaByteUsesMatcher(t *testing.T) {
	prev := matcher.UseVM(false)
	defer matcher.UseVM(prev)

	c, ok := findCase("prosa-byte")
	require.True(t, ok)

	scGen := bytescan.NewWithCursor(c.newCursor(bytes.NewReader([]byte("[a]\n"))))
	for _, r := range c.rules() {
		scGen.MustAddRule(r.typ, r.rule)
	}
	require.True(t, matcher.InUse(scGen), "prosa-byte must select the generated matcher")

	matcher.UseVM(true)
	scVM := bytescan.NewWithCursor(c.newCursor(bytes.NewReader([]byte("[a]\n"))))
	for _, r := range c.rules() {
		scVM.MustAddRule(r.typ, r.rule)
	}
	require.False(t, matcher.InUse(scVM), "prosa-byte must use the VM when UseVM(true) is set")
}

// TestLeanEqualTokensByteMode proves equal tokens (type, byte offset, byte
// length) between exp/lean.Scanner and bytescan.Scanner.Next on a byte cursor
// for the reference cases in byte mode (slip) and for prosa.
func TestLeanEqualTokensByteMode(t *testing.T) {
	prev := matcher.UseVM(false)
	defer matcher.UseVM(prev)

	tests := []struct {
		name         string
		caseName     string
		expectGen    bool
		compareForce bool
	}{
		{name: "slip", caseName: "slip", expectGen: false, compareForce: false},
		{name: "prosa", caseName: "prosa", expectGen: true, compareForce: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c, ok := findCase(tc.caseName)
			require.True(t, ok)
			in := input(t, c)

			rr := c.rules()
			lrules := make([]lean.Rule, len(rr))
			for i, r := range rr {
				lrules[i] = lean.Rule{Type: r.typ, Rule: r.rule}
			}

			rs := lean.MustRuleSet(lrules)
			assert.Equal(t, tc.expectGen, rs.UsesMatcher(), "%s: unexpected matcher selection", tc.name)

			// Reference: bytescan.Scanner.Next on a byte cursor with VM forced.
			matcher.UseVM(true)
			refSc := bytescan.NewWithCursor(cursor.NewByteReader(bytes.NewReader(in)))
			for _, r := range rr {
				refSc.MustAddRule(r.typ, r.rule)
			}
			require.False(t, matcher.InUse(refSc), "%s: reference scanner must use forced VM", tc.name)
			matcher.UseVM(false)

			lsc := lean.New(in)
			var count int
			for {
				refTok, refErr := refSc.Next()
				ltok, lerr := lsc.Next(rs)
				if refErr == io.EOF {
					require.Equal(t, io.EOF, lerr, "%s: lean did not reach EOF at token %d", tc.name, count)
					break
				}
				require.NoError(t, refErr)
				require.NoError(t, lerr)
				refOff := refTok.Span().Start().ByteOffset()
				refLen := refTok.Span().End().ByteOffset() - refOff
				if ltok.Type != refTok.Type() || ltok.Off != refOff || ltok.Len != refLen {
					t.Fatalf("%s: token %d mismatch: lean=(%s, %d, %d) ref=(%s, %d, %d)",
						tc.name, count, ltok.Type, ltok.Off, ltok.Len, refTok.Type(), refOff, refLen)
				}
				count++
			}
			require.Greater(t, count, 0)
		})
	}
}
