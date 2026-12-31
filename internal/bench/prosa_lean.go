package bench

import (
	"fmt"
	"io"

	"github.com/xiam/bytescan"
	"github.com/xiam/bytescan/cursor"
	"github.com/xiam/bytescan/exp/lean"
	"github.com/xiam/bytescan/exp/matcher"
)

func init() {
	// Register the generated matcher for the Prosa rule set so prosa-byte
	// (on a byte cursor) and prosa-lean select the generated matcher while
	// prosa (on a text cursor) remains on the VM baseline.
	rules := prosaLeanRules()
	fp, tables, err := (matcher.Set{Name: "prosa", Rules: rules}).Encode()
	if err != nil {
		panic(fmt.Sprintf("bench: encode prosa matcher: %v", err))
	}
	matcher.Register(fp, tables)
}

func prosaLeanRules() []lean.Rule {
	rr := prosaRules()
	out := make([]lean.Rule, len(rr))
	for i, r := range rr {
		out[i] = lean.Rule{Type: r.typ, Rule: r.rule}
	}
	return out
}

func byteCursor(r io.Reader) *cursor.Reader { return cursor.NewByteReader(r) }

// prosaByteCase runs the Prosa rule set and input on a byte cursor with
// bytescan.Scanner, so it can be compared against both the text-cursor
// baseline (prosa) and the forced VM (-tags bytescan_vm) on the same byte
// cursor.
func prosaByteCase() Case {
	return Case{
		name:      "prosa-byte",
		ruleSet:   "the Prosa lexical rules (prosaRules) on a byte cursor",
		source:    "Prosa's config input recipe, generated from seed 78 by prosaRecord, 4 MiB",
		rules:     prosaRules,
		newCursor: byteCursor,
		input:     prosaInput,
	}
}

// leanSink keeps the compiler from dropping lean tokens in benchmarks.
var leanSink lean.Token

// prosaLeanCase runs the Prosa rule set and input on the in-memory lean path
// (exp/lean), selecting the registered generated matcher unless the VM is
// forced.
func prosaLeanCase() Case {
	return Case{
		name:    "prosa-lean",
		ruleSet: "the Prosa lexical rules (prosaRules) on the in-memory lean path (exp/lean)",
		source:  "Prosa's config input recipe, generated from seed 78 by prosaRecord, 4 MiB",
		rules:   prosaRules,
		input:   prosaInput,
		leanRun: func(in []byte, start, stop func()) (result, error) {
			rs := lean.MustRuleSet(prosaLeanRules())
			sc := lean.New(in)
			var res result
			var err error
			start()
			for {
				var tok lean.Token
				tok, err = sc.Next(rs)
				if err != nil {
					break
				}
				if tok.Type == bytescan.TokenTypeUnknown {
					err = fmt.Errorf("bench: case prosa-lean: an unknown token at byte %d", tok.Off)
					break
				}
				res.Tokens++
				leanSink = tok
			}
			stop()
			if err != io.EOF {
				return result{}, fmt.Errorf("bench: case prosa-lean: %w", err)
			}
			return res, nil
		},
	}
}
