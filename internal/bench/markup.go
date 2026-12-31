package bench

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"math/rand"

	"github.com/xiam/bytescan"
	"github.com/xiam/bytescan/bytesource"
	"github.com/xiam/bytescan/cursor"
	"github.com/xiam/bytescan/exp/matcher"
	"github.com/xiam/bytescan/internal/bench/markupset"
	"github.com/xiam/bytescan/streamtest"
)

// The case markup has the shape of the consumer of #188, a Markdown region
// lexer: a byte cursor, several scanners on that one cursor in turn through
// modes.Driver, many tokens of one to a few bytes, and no use of the token
// text. Its three scanners and their rules are the inline, tag and attribute
// value scanners of that lexer, copied into package markupset. The switches
// between them are a SwitchFunc, so they happen inside Next and inside the
// interval.
//
// It leaves out one part of that lexer: the look-ahead that takes a checkpoint
// and resets the cursor to it. A reset reads bytes twice, so the tokens would
// no longer cover the input exactly once, as lex checks in the wrapped and the
// instrumented lanes.
//
// It is not a reference case of docs/specs/measurement.md: a report or a
// comparison names it in -cases, and the default run of the harness does not
// run it.

// markupCases returns the cases with several scanners on one cursor.
func markupCases() []Case {
	return []Case{
		{
			name:      "markup",
			ruleSet:   "the inline, tag and attribute value scanners of the Markdown region lexer of #188, switched by a `modes.Driver` (markupScanners)",
			source:    "Markdown-like text generated in memory from seed 188 by markupRecord, 1 MiB",
			rules:     markupRules,
			newCursor: bytesource.NewCursor,
			drive:     markupDriver,
			input:     markupInput,
		},
	}
}

// The token types of the case markup.
const (
	mNL      = markupset.NL
	mSP      = markupset.SP
	mOther   = markupset.Other
	mTicks   = markupset.Ticks
	mEscape  = markupset.Escape
	mComment = markupset.Comment
	mImage   = markupset.Image
	mLinkMid = markupset.LinkMid
	mTag     = markupset.Tag
	mName    = markupset.Name
	mEq      = markupset.Eq
	mGT      = markupset.GT
	mSlashGT = markupset.SlashGT
	mDQ      = markupset.DQ
	mSQ      = markupset.SQ
	mUnq     = markupset.Unq
)

// markupScanners returns the rule sets of the three scanners of the case
// markup, in the order of registration: inline, tag and value
// (markupset.Scanners).
func markupScanners() (inline, tag, value []rule) {
	in, tg, val := markupset.Scanners()
	return fromMarkupset(in), fromMarkupset(tg), fromMarkupset(val)
}

// fromMarkupset returns rules as the rules of this package.
func fromMarkupset(rules []markupset.Rule) []rule {
	out := make([]rule, len(rules))
	for i, r := range rules {
		out[i] = rule{r.Type, r.Rule}
	}
	return out
}

// toMarkupset returns rules as the rules of package markupset.
func toMarkupset(rules []rule) []markupset.Rule {
	out := make([]markupset.Rule, len(rules))
	for i, r := range rules {
		out[i] = markupset.Rule{Type: r.typ, Rule: r.rule}
	}
	return out
}

// The scanners of markup use generated matchers: matchers_gen.go holds them,
// and matchers_gen_test.go checks them against MarkupMatcherSets.
// cmd/markupmatchers writes both files.
//go:generate go run ./cmd/markupmatchers

// MarkupMatcherSets returns the rule sets of the three scanners of markup,
// named, in the order of the generated file.
func MarkupMatcherSets() []matcher.Set {
	inline, tag, value := markupScanners()
	return []matcher.Set{
		{Name: "inline", Rules: matcherRules(inline)},
		{Name: "tag", Rules: matcherRules(tag)},
		{Name: "value", Rules: matcherRules(value)},
	}
}

// matcherRules returns rules as the rules of a matcher.Set.
func matcherRules(rules []rule) []matcher.Rule {
	out := make([]matcher.Rule, len(rules))
	for i, r := range rules {
		out[i] = matcher.Rule{Type: r.typ, Rule: r.rule}
	}
	return out
}

// markupRules returns the rules of the three scanners of markup in one list.
// The report uses it only to count the rules.
func markupRules() []rule {
	inline, tag, value := markupScanners()
	return append(append(inline, tag...), value...)
}

// markupDriver builds the three scanners of markup on cur and a driver over
// them that starts with the inline scanner. The switch follows a tag: a TAG
// token of the inline scanner starts the tag scanner; EQ in a tag reads one
// token with the value scanner; the end of the tag, a line ending or an
// unexpected byte goes back to the inline scanner.
func markupDriver(cur *cursor.Reader) (bytescan.Source, []*bytescan.Scanner) {
	return markupDriverOf(cur, func(rules []rule) []rule { return rules })
}

// markupDriverOf is markupDriver with the rules of each scanner passed
// through edit first.
func markupDriverOf(cur *cursor.Reader, edit func([]rule) []rule) (bytescan.Source, []*bytescan.Scanner) {
	inline, tag, value := markupScanners()
	return markupset.Driver(cur, toMarkupset(edit(inline)), toMarkupset(edit(tag)), toMarkupset(edit(value)))
}

// The text of the case markup is the output of markupRecord from seed 188
// with a budget of markupBudget bytes. It is generated in memory, not
// committed, and its size and SHA-256 pin it, so a change of the generator
// shows (TestMarkupInputPinned).
const (
	markupBudget = 1 << 20
	markupSize   = 1048661
	markupSHA256 = "a39d21dbc8dabda776c0b6b1b49e3390d482c6f9cf555b27ef6b7d071b64ff4b"
)

// markupInput returns the text of the case markup, after it checks its size
// and its SHA-256.
func markupInput() ([]byte, error) {
	doc, err := io.ReadAll(streamtest.NewGenerator(188, markupRecord, streamtest.WithBudget(markupBudget)))
	if err != nil {
		return nil, fmt.Errorf("bench: the text of markup: %w", err)
	}
	sum := sha256.Sum256(doc)
	if len(doc) != markupSize || hex.EncodeToString(sum[:]) != markupSHA256 {
		return nil, fmt.Errorf("bench: the text of markup has %d bytes and SHA-256 %x, want %d bytes and %s",
			len(doc), sum, markupSize, markupSHA256)
	}
	return doc, nil
}

// markupRecord appends one paragraph of Markdown-like text: short words
// between single spaces, with code spans, links, images, escapes, inline tags
// with attributes, and runs of "<" and "[", which the consumer of #188 found
// among its slowest inputs. It writes no quote that is left open: the rule of
// a quoted value would read on to the next quote, and make one long token. The
// paragraph ends with a line ending, and sometimes a blank line.
func markupRecord(rng *rand.Rand, _ int, dst []byte) []byte {
	b := bytes.NewBuffer(dst)
	word := func() { b.WriteString(randomWord(rng, "abcdefghijklmnopqrstuvwxyz", 1, 3)) }
	for i, n := 0, 8+rng.Intn(24); i < n; i++ {
		if i > 0 {
			b.WriteByte(' ')
		}
		switch rng.Intn(14) {
		case 0:
			b.WriteByte('`')
			word()
			b.WriteByte('`')
		case 1:
			b.WriteByte('[')
			word()
			b.WriteString("](/")
			word()
			b.WriteByte(')')
		case 2:
			b.WriteString("![")
			word()
			b.WriteString("](")
			word()
			b.WriteString(".png)")
		case 3:
			b.WriteString([]string{"\\*", "\\_", "\\[", "\\`"}[rng.Intn(4)])
			word()
		case 4:
			t := []string{"b", "em", "code", "span"}[rng.Intn(4)]
			fmt.Fprintf(b, "<%s>", t)
			word()
			fmt.Fprintf(b, "</%s>", t)
		case 5:
			b.WriteString(`<a href="/`)
			word()
			fmt.Fprintf(b, `" class='x' id=%s>`, randomWord(rng, "abcdefghij", 1, 4))
			word()
			b.WriteString("</a>")
		case 6:
			b.WriteString(`<img src="`)
			word()
			b.WriteString(`.png" alt=x />`)
		case 7:
			b.Write(bytes.Repeat([]byte("<"), 1+rng.Intn(16)))
		case 8:
			b.Write(bytes.Repeat([]byte("["), 1+rng.Intn(16)))
		case 9:
			b.WriteString(`<a b= c=`)
			word()
		case 10:
			b.WriteString("<!-- ")
			word()
			b.WriteString(" -->")
		default:
			word()
		}
	}
	b.WriteByte('\n')
	if rng.Intn(4) == 0 {
		b.WriteByte('\n')
	}
	return b.Bytes()
}
