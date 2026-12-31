// Package lean is the lean scanning path of bytescan
// (docs/specs/production-mode.md, "The lean path") for a text in memory.
//
// This package is experimental. Its names and signatures may change or be
// removed in any release, and the compatibility promise of bytescan does not
// cover it. No package of the stable API imports this one.
//
// Byte mode is the only fast mode. A Scanner reads a byte slice directly,
// takes the rule set of each token as an argument to Next, and returns each
// token as a value with no allocation on the generated backend. A rule set
// with no generated matcher, or a build or program that forces the VM, uses
// the VM and returns the same tokens ("slower, never wrong").
//
// A Scanner is for one user and takes no lock. A RuleSet is immutable after
// construction and safe to share across goroutines.
package lean

import (
	"bytes"
	"errors"
	"fmt"
	"io"

	"github.com/xiam/bytescan"
	"github.com/xiam/bytescan/cursor"
	"github.com/xiam/bytescan/exp/matcher"
	"github.com/xiam/bytescan/internal/scanbridge"
)

// ErrInvalidOffset is returned by SetPos and LineCol when the requested byte
// offset lies outside the text [0, len(in)].
var ErrInvalidOffset = errors.New("lean: offset out of range")

// Rule is one rule of a RuleSet: a token type and its rule, as registered on
// a bytescan.Scanner.
type Rule = matcher.Rule

// Token is one token returned by Scanner.Next as a value.
type Token struct {
	// Type is the token type of the winning rule, or bytescan.TokenTypeUnknown
	// when no rule matched (a one-byte token).
	Type bytescan.TokenType

	// Off and Len are the byte offset and byte length of the token in the
	// input.
	Off int
	Len int

	// After is the number of speculative lookahead bytes examined past the
	// end of the token while deciding it, matching bytescan.Lookahead.After.
	After int
}

// RuleSet is a compiled rule set for Scanner.Next. It selects a registered
// generated matcher when available and not disabled by bytescan_vm or
// matcher.UseVM(true), and falls back to the VM otherwise.
type RuleSet struct {
	types  []bytescan.TokenType
	rules  []Rule
	tables *scanbridge.MatcherTables
}

// NewRuleSet validates rules and binds a registered generated matcher when
// one is available and the VM is not forced.
func NewRuleSet(rules []Rule) (*RuleSet, error) {
	if len(rules) == 0 {
		return nil, bytescan.ErrNoRules
	}
	seen := make(map[bytescan.TokenType]struct{}, len(rules))
	types := make([]bytescan.TokenType, len(rules))
	typeNames := make([]string, len(rules))
	rawRules := make([]any, len(rules))
	copied := make([]Rule, len(rules))

	for i, r := range rules {
		if r.Type == "" {
			return nil, bytescan.ErrEmptyRuleType
		}
		if r.Rule == nil {
			return nil, bytescan.ErrNilRule
		}
		if _, dup := seen[r.Type]; dup {
			return nil, fmt.Errorf("%w: %s", bytescan.ErrDuplicateRule, r.Type)
		}
		seen[r.Type] = struct{}{}
		types[i] = r.Type
		typeNames[i] = string(r.Type)
		rawRules[i] = r.Rule
		copied[i] = r
	}

	return &RuleSet{
		types:  types,
		rules:  copied,
		tables: scanbridge.LookupMatcher(typeNames, rawRules),
	}, nil
}

// MustRuleSet is like NewRuleSet but panics on error.
func MustRuleSet(rules []Rule) *RuleSet {
	rs, err := NewRuleSet(rules)
	if err != nil {
		panic(err)
	}
	return rs
}

// UsesMatcher reports whether rs decides tokens with a generated matcher
// rather than falling back to the VM.
func (rs *RuleSet) UsesMatcher() bool {
	return rs != nil && rs.tables != nil
}

// Option configures a Scanner.
type Option func(*options)

type options struct {
	maxTokenBytes int
}

// WithMaxTokenBytes sets a positive byte budget for each token attempt. The
// budget counts every byte examined while deciding a token, including
// speculative lookahead past the winning token, matching
// bytescan.WithMaxTokenBytes. A non-positive value leaves the budget
// unbounded.
func WithMaxTokenBytes(n int) Option {
	return func(o *options) {
		o.maxTokenBytes = n
	}
}

// Scanner scans tokens from a text in memory. It is not safe for concurrent
// use.
type Scanner struct {
	in            []byte
	pos           int
	maxTokenBytes int

	// Cached VM scanner for sequential VM-fallback calls on the same RuleSet.
	// Unused on the generated backend.
	vmSc     *bytescan.Scanner
	vmRS     *RuleSet
	vmBase   int
	vmPos    int
}

// New returns a lean scanner over the byte slice in.
func New(in []byte, opts ...Option) *Scanner {
	var o options
	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}
	return &Scanner{
		in:            in,
		maxTokenBytes: o.maxTokenBytes,
	}
}

// Reset sets the scanner to a new text in memory and resets its byte offset
// to 0. Reset allocates nothing.
func (s *Scanner) Reset(in []byte) {
	s.in = in
	s.pos = 0
	s.vmSc = nil
	s.vmRS = nil
}

// Pos returns the current byte offset in the text.
func (s *Scanner) Pos() int {
	return s.pos
}

// SetPos sets the current byte offset to off. An offset outside [0, len(in)]
// returns ErrInvalidOffset and leaves the position unchanged.
func (s *Scanner) SetPos(off int) error {
	if off < 0 || off > len(s.in) {
		return fmt.Errorf("%w: %d not in [0, %d]", ErrInvalidOffset, off, len(s.in))
	}
	s.pos = off
	s.vmSc = nil
	s.vmRS = nil
	return nil
}

// LineCol returns the 1-based line number and 0-based byte column of byte
// offset off in byte mode (only 0x0A ends a line, matching
// cursor.NewByteReader). A consumer that never calls LineCol pays nothing for
// line tracking. An offset outside [0, len(in)] returns ErrInvalidOffset.
func (s *Scanner) LineCol(off int) (line, col int, err error) {
	if off < 0 || off > len(s.in) {
		return 0, 0, fmt.Errorf("%w: %d not in [0, %d]", ErrInvalidOffset, off, len(s.in))
	}
	prefix := s.in[:off]
	line = 1 + bytes.Count(prefix, []byte{'\n'})
	col = off - (bytes.LastIndexByte(prefix, '\n') + 1)
	return line, col, nil
}

// Next returns the next token under rs and advances the scanner position to
// the end of the token. At the end of input it returns io.EOF.
//
// When the per-token byte budget (WithMaxTokenBytes) is exceeded, Next leaves
// the position unchanged and returns an error satisfying both
// errors.Is(err, bytescan.ErrTokenTooLarge) and
// errors.Is(err, cursor.ErrRetentionExceeded).
func (s *Scanner) Next(rs *RuleSet) (Token, error) {
	if rs == nil || len(rs.rules) == 0 {
		return Token{}, bytescan.ErrNoRules
	}
	in, start := s.in, s.pos
	if start >= len(in) {
		return Token{}, io.EOF
	}
	if rs.tables != nil {
		return s.nextGenerated(rs, in, start)
	}
	return s.nextVM(rs, in, start)
}

func (s *Scanner) nextGenerated(rs *RuleSet, in []byte, start int) (Token, error) {
	m := rs.tables
	next, classes, accept, alive, nc := m.Next, &m.Class, m.Accept, m.Alive, m.Classes
	limit := s.maxTokenBytes

	st := 0
	best, bestEnd := int32(-1), start+1
	i := start
	for i < len(in) {
		if limit > 0 && i-start+1 > limit {
			return Token{}, fmt.Errorf("%w: token at byte offset %d exceeds %d bytes: %w",
				bytescan.ErrTokenTooLarge, start, limit, cursor.ErrRetentionExceeded)
		}
		st = int(next[st*nc+int(classes[in[i]])])
		i++
		if a := accept[st]; a >= 0 {
			best, bestEnd = a, i
		}
		if !alive[st] {
			break
		}
	}

	typ := bytescan.TokenTypeUnknown
	if best >= 0 {
		typ = rs.types[best]
		if typ == bytescan.TokenTypeUnknown {
			bestEnd = start + 1
		}
	}
	s.pos = bestEnd
	return Token{
		Type:  typ,
		Off:   start,
		Len:   bestEnd - start,
		After: i - bestEnd,
	}, nil
}

func (s *Scanner) nextVM(rs *RuleSet, in []byte, start int) (Token, error) {
	if s.vmSc == nil || s.vmRS != rs || s.vmPos != start {
		var opts []bytescan.Option
		if s.maxTokenBytes > 0 {
			opts = append(opts, bytescan.WithMaxTokenBytes(s.maxTokenBytes))
		}
		cur := cursor.NewByteReader(bytes.NewReader(in[start:]))
		if start > 0 {
			if err := cur.ResetStart(bytes.NewReader(in[start:]), cursor.Start{
				InText:    true,
				LineStart: in[start-1] == '\n',
			}); err != nil {
				return Token{}, err
			}
		}
		sc := bytescan.NewWithCursorOptions(cur, opts...)
		scanbridge.ForceVM(sc)
		for _, r := range rs.rules {
			if err := sc.AddRule(r.Type, r.Rule); err != nil {
				return Token{}, err
			}
		}
		s.vmSc = sc
		s.vmRS = rs
		s.vmBase = start
		s.vmPos = start
	}
	tok, la, err := s.vmSc.NextLookahead()
	if err != nil {
		return Token{}, err
	}
	tokLen := tok.Span().End().ByteOffset() - tok.Span().Start().ByteOffset()
	s.pos = start + tokLen
	s.vmPos = s.pos
	return Token{
		Type:  tok.Type(),
		Off:   start,
		Len:   tokLen,
		After: la.After,
	}, nil
}
