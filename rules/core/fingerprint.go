package core

import (
	"crypto/sha256"
	"encoding/binary"
	"reflect"
	"sort"
	"unicode"

	"github.com/xiam/bytescan"
	"github.com/xiam/bytescan/internal/fingerprint"
)

// The fingerprint of a rule set identifies it for its generated code, as the
// owner decided for question 34 on 2026-12-07 (docs/specs/production-mode.md,
// "Generated code and the fingerprint"). It is a SHA-256 hash of:
//
//   - the node graph of each rule: the kind of each node, its parts in order,
//     and the bounds of a counted repetition;
//   - the parameters of each primitive. A literal that ignores case enters by
//     the runes that match each of its runes;
//   - each class, by its answer for each of the 256 runes U+0000 to U+00FF;
//   - the order of the rules and their token types;
//   - codeFormatVersion, the version of the format of the generated code.
//
// Nothing else enters. A rule set that the fingerprint cannot describe
// exactly has none: a set with a rule that this package did not build, with
// a part that is such a rule, or with a lookahead. Its scanner uses the VM.

// codeFormatVersion is the version of the format of the generated code. A
// change to the generator that changes the code for the same rule set raises
// it. The version of the generator itself does not enter the fingerprint.
const (
	codeFormatVersion     = 1
	codeFormatVersionUTF8 = 1<<16 | 1
)

// fingerprintDomain starts the hashed input of every fingerprint, so that no
// other hash of this module shares one by chance.
const (
	fingerprintDomain     = "github.com/xiam/bytescan rule set fingerprint\x00"
	fingerprintDomainUTF8 = "github.com/xiam/bytescan rule set fingerprint utf8\x00"
)

// The tags of the parts of the hashed input. They do not depend on the order
// of the nodeKind constants. A change to this list changes fingerprints, so a
// new tag goes at its end.
const (
	fpSeq byte = iota + 1
	fpAlt
	fpOpt
	fpMany
	fpMany1
	fpRepeat
	fpLiteral
	fpLiteralFold
	fpLiterals
	fpLiteralsFold
	fpClassRun
)

// The code pointers of the two kinds of function that a rule of this package
// is: the closure of answering, and the closure of a Literal of one rune.
// Only a rule with one of them is sent a probe (see isCoreRule).
var (
	answeringPC   = reflect.ValueOf(answering(nil, nil)).Pointer()
	literalRunePC = reflect.ValueOf(Literal("x")).Pointer()
)

func init() {
	fingerprint.Register(fingerprintOf)
	fingerprint.RegisterUTF8(fingerprintOfUTF8)
	fingerprint.RegisterFormat(codeFormatVersion)
	fingerprint.RegisterFormatUTF8(codeFormatVersionUTF8)
}

// isCoreRule reports whether r is a rule that this package built, by the code
// pointer of its function, without calling it. A rule of this package answers
// the probe of nodeOf with its node; any other rule would see the probe as a
// symbol that the VM never produces, which the fingerprint must not show it
// (docs/specs/table-compiler.md, "The public API"). answering is never inlined,
// so every rule that it returns shares one code pointer.
func isCoreRule(r bytescan.Rule) bool {
	if r == nil {
		return false
	}
	pc := reflect.ValueOf(r).Pointer()
	return pc == answeringPC || pc == literalRunePC
}

// fingerprintOf is the fingerprint.Func of this package: the fingerprint of
// rules, in the order of registration, or false when the set has none.
func fingerprintOf(rules []fingerprint.Rule) (fingerprint.Sum, bool) {
	return fingerprintAt(rules, codeFormatVersion, false)
}

// fingerprintOfUTF8 is the UTF-8 fingerprint.Func of this package, where
// classes enter by their full Unicode scalar runeSets.
func fingerprintOfUTF8(rules []fingerprint.Rule) (fingerprint.Sum, bool) {
	return fingerprintAt(rules, codeFormatVersion, true)
}

// fingerprintAt is fingerprintOf for the version version of the format of
// the generated code.
func fingerprintAt(rules []fingerprint.Rule, version uint64, utf8Mode bool) (fingerprint.Sum, bool) {
	if len(rules) == 0 {
		return fingerprint.Sum{}, false
	}

	// The header: the domain, the format version and the number of rules.
	in := make([]byte, 0, 512)
	if utf8Mode {
		in = append(in, fingerprintDomainUTF8...)
	} else {
		in = append(in, fingerprintDomain...)
	}
	in = binary.AppendUvarint(in, version)
	in = binary.AppendUvarint(in, uint64(len(rules)))

	// Each rule in the order of registration: its token type, then the hash
	// of its node graph. A rule that is not a core rule is never called.
	for _, rule := range rules {
		r, ok := rule.Start.(bytescan.Rule)
		if !ok || !isCoreRule(r) {
			return fingerprint.Sum{}, false
		}

		var part *nodePart
		if utf8Mode {
			part = partOfUTF8(nodeOf("fingerprint", 0, r))
		} else {
			part = partOf(nodeOf("fingerprint", 0, r))
		}
		if !part.ok {
			return fingerprint.Sum{}, false
		}

		in = appendString(in, rule.Type)
		in = append(in, part.sum[:]...)
	}

	return sha256.Sum256(in), true
}

// nodePart is the part of one node in the fingerprint: the hash of the node
// and of its sub-nodes, and whether the fingerprint can describe the node
// exactly. It does not depend on the rule set, on the format version or on
// the token types, so one part serves every set that holds the node.
type nodePart struct {
	sum [sha256.Size]byte
	ok  bool
}

// partOf returns the part of n. It computes the part once, at the first
// fingerprint of a set that holds n, and keeps it in the node itself: a later
// fingerprint, of any scanner, reuses it. A node that several rules share is
// also hashed once. The part lives as long as the node and holds no reference
// to it, so the fingerprint keeps no rule alive.
//
// Two scanners that compute the part of one node at the same time compute the
// same part, and the first one stored is kept.
func partOf(n *node) *nodePart {
	if p := n.part.Load(); p != nil {
		return p
	}

	p := &nodePart{}
	in, ok := appendNode(make([]byte, 0, 128), n, false)
	if ok {
		p.sum, p.ok = sha256.Sum256(in), true
	}

	if n.part.CompareAndSwap(nil, p) {
		return p
	}
	return n.part.Load()
}

func partOfUTF8(n *node) *nodePart {
	if p := n.utf8Part.Load(); p != nil {
		return p
	}

	p := &nodePart{}
	in, ok := appendNode(make([]byte, 0, 128), n, true)
	if ok {
		p.sum, p.ok = sha256.Sum256(in), true
	}

	if n.utf8Part.CompareAndSwap(nil, p) {
		return p
	}
	return n.utf8Part.Load()
}

// appendNode appends the hashed input of the part of n to in, and returns
// false when the fingerprint cannot describe n exactly.
func appendNode(in []byte, n *node, utf8Mode bool) ([]byte, bool) {
	var tag byte
	switch n.kind {
	case nodeLeaf:
		return appendLeaf(in, n.leaf, utf8Mode)
	case nodeSeq:
		tag = fpSeq
	case nodeAlt:
		tag = fpAlt
	case nodeOpt:
		tag = fpOpt
	case nodeMany:
		tag = fpMany
	case nodeMany1:
		tag = fpMany1
	case nodeRepeat:
		tag = fpRepeat
	default:
		// A lookahead, or a kind that the fingerprint does not know.
		return in, false
	}

	// The tag, the bounds of a counted repetition, then the hash of each
	// part in order.
	in = append(in, tag)
	if n.kind == nodeRepeat {
		in = binary.AppendVarint(in, int64(n.min))
		in = binary.AppendVarint(in, int64(n.max))
	}
	in = binary.AppendUvarint(in, uint64(len(n.parts)))
	for _, sub := range n.parts {
		var part *nodePart
		if utf8Mode {
			part = partOfUTF8(sub)
		} else {
			part = partOf(sub)
		}
		if !part.ok {
			return in, false
		}
		in = append(in, part.sum[:]...)
	}
	return in, true
}

// appendLeaf appends the hashed input of the part of the leaf l to in, and
// returns false when the fingerprint cannot describe l exactly: an opaque
// rule, or a matcher that it does not know.
func appendLeaf(in []byte, l *leaf, utf8Mode bool) ([]byte, bool) {
	switch m := l.m.(type) {
	case literalMatcher:
		in = append(in, fpLiteral)
		return appendRunes(in, m.lit), true

	case literalFoldMatcher:
		in = append(in, fpLiteralFold)
		in = binary.AppendUvarint(in, uint64(len(m.lit)))
		for _, r := range m.lit {
			in = appendRunes(in, foldSet(r))
		}
		return in, true

	case literalsMatcher:
		if m.fold {
			in = append(in, fpLiteralsFold)
		} else {
			in = append(in, fpLiterals)
		}
		return appendTrie(in, m, 0), true

	case classMatcher:
		in = append(in, fpClassRun)
		in = binary.AppendVarint(in, int64(m.min))
		in = binary.AppendVarint(in, int64(m.max))
		if utf8Mode {
			rs, _, ok := classRuneSet(m.c)
			if !ok {
				return in, false
			}
			in = binary.AppendUvarint(in, uint64(len(rs)))
			for _, rr := range rs {
				in = binary.AppendUvarint(in, uint64(rr.lo))
				in = binary.AppendUvarint(in, uint64(rr.hi))
			}
			return in, true
		}
		answers, ok := classAnswers(m.c)
		if !ok {
			return in, false
		}
		return append(in, answers[:]...), true
	}
	// An opaque rule (l.m is nil), or a matcher that the fingerprint does not
	// know.
	return in, false
}

// appendTrie appends the hashed input of the trie of m, from its node at, to
// in, with the children of each node in the order of their runes, so that the
// order in which the literals were given does not enter. With m.fold set,
// each edge enters by the runes that match it: the runes whose fold key is the
// rune of the edge.
func appendTrie(in []byte, m literalsMatcher, at int) []byte {
	t := m.trie[at]
	if t.end {
		in = append(in, 1)
	} else {
		in = append(in, 0)
	}

	// A map has no order, so the edges are sorted by rune.
	edges := make([]rune, 0, len(t.next))
	for r := range t.next {
		edges = append(edges, r)
	}
	sort.Slice(edges, func(i, j int) bool { return edges[i] < edges[j] })

	in = binary.AppendUvarint(in, uint64(len(edges)))
	for _, r := range edges {
		if m.fold {
			in = appendRunes(in, foldSet(r))
		} else {
			in = binary.AppendVarint(in, int64(r))
		}
		in = appendTrie(in, m, t.next[r])
	}
	return in
}

// foldSet returns the runes that match r under Unicode simple case folding,
// as isFoldOf decides, in increasing order: r and its orbit.
func foldSet(r rune) []rune {
	set := []rune{r}
	for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
		set = append(set, f)
	}
	sort.Slice(set, func(i, j int) bool { return set[i] < set[j] })
	return set
}

// classAnswers returns the answers of c for the 256 runes U+0000 to U+00FF,
// one bit for each rune. It returns false when c panics.
func classAnswers(c Class) (answers [32]byte, ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	for r := rune(0); r < 256; r++ {
		if c(r) {
			answers[r/8] |= 1 << (r % 8)
		}
	}
	return answers, true
}

// appendRunes appends the number of runes of rs, then each rune, to in.
func appendRunes(in []byte, rs []rune) []byte {
	in = binary.AppendUvarint(in, uint64(len(rs)))
	for _, r := range rs {
		in = binary.AppendVarint(in, int64(r))
	}
	return in
}

// appendString appends the length of s, then its bytes, to in.
func appendString(in []byte, s string) []byte {
	in = binary.AppendUvarint(in, uint64(len(s)))
	return append(in, s...)
}
