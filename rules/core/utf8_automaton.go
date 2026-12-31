package core

import (
	"fmt"
	"reflect"
	"sort"
	"unicode"
	"unicode/utf8"

	"github.com/xiam/bytescan"
)

// builtinClassSets maps the function pointers of the 17 built-in package-level
// Class variables to their precomputed canonical runeSets for O(1) UTF-8
// lowering and fingerprinting.
var builtinClassSets map[uintptr]runeSet

func init() {
	builtinClassSets = map[uintptr]runeSet{
		reflect.ValueOf(ASCIIDigit).Pointer():           runeSetFromRange('0', '9'),
		reflect.ValueOf(ASCIIOctalDigit).Pointer():      runeSetFromRange('0', '7'),
		reflect.ValueOf(ASCIIBinaryDigit).Pointer():     runeSetFromRange('0', '1'),
		reflect.ValueOf(ASCIIHexDigit).Pointer():        normalizeRuneSet([]runeRange{{'0', '9'}, {'A', 'F'}, {'a', 'f'}}),
		reflect.ValueOf(ASCIILetter).Pointer():          normalizeRuneSet([]runeRange{{'A', 'Z'}, {'a', 'z'}}),
		reflect.ValueOf(ASCIILower).Pointer():           runeSetFromRange('a', 'z'),
		reflect.ValueOf(ASCIIUpper).Pointer():           runeSetFromRange('A', 'Z'),
		reflect.ValueOf(ASCIIIdentifierStart).Pointer(): normalizeRuneSet([]runeRange{{'A', 'Z'}, {'_', '_'}, {'a', 'z'}}),
		reflect.ValueOf(ASCIIWord).Pointer():            normalizeRuneSet([]runeRange{{'0', '9'}, {'A', 'Z'}, {'_', '_'}, {'a', 'z'}}),
		reflect.ValueOf(ASCIISpace).Pointer():           normalizeRuneSet([]runeRange{{'\t', '\n'}, {'\f', '\r'}, {' ', ' '}}),
		reflect.ValueOf(AnyRune).Pointer():              runeSetFromRange(0, unicode.MaxRune),
		reflect.ValueOf(UnicodeLetter).Pointer():        runeSetFromUnicodeTable(unicode.L),
		reflect.ValueOf(UnicodeMark).Pointer():          runeSetFromUnicodeTable(unicode.M),
		reflect.ValueOf(UnicodeNumber).Pointer():        runeSetFromUnicodeTable(unicode.N),
		reflect.ValueOf(UnicodePunct).Pointer():         runeSetFromUnicodeTable(unicode.P),
		reflect.ValueOf(UnicodeSymbol).Pointer():        runeSetFromUnicodeTable(unicode.S),
		reflect.ValueOf(UnicodeSeparator).Pointer():     runeSetFromUnicodeTable(unicode.Z),
	}
}

// classRuneSet returns the exact canonical runeSet of c over all valid Unicode
// scalar values ([0..0xD7FF] U [0xE000..0x10FFFF]). Built-in package-level
// classes resolve in O(1); derived and caller-supplied classes are scanned
// once and cached on the node. If c panics on a scalar, ok is false and
// panickedRune is the scalar.
func classRuneSet(c Class) (rs runeSet, panickedRune rune, ok bool) {
	if c == nil {
		return nil, -1, false
	}
	if cached, found := builtinClassSets[reflect.ValueOf(c).Pointer()]; found {
		return cached, -1, true
	}

	r := rune(-1)
	returned := false
	defer func() {
		if !returned {
			_ = recover()
			rs, panickedRune, ok = nil, r, false
		}
	}()

	var out runeSet
	scanBand := func(lo, hi rune) {
		inRun := false
		var runLo rune
		for r = lo; r <= hi; r++ {
			if c(r) {
				if !inRun {
					runLo = r
					inRun = true
				}
			} else if inRun {
				out = append(out, runeRange{lo: runLo, hi: r - 1})
				inRun = false
			}
		}
		if inRun {
			out = append(out, runeRange{lo: runLo, hi: hi})
		}
	}
	scanBand(0, surrogateLo-1)
	scanBand(surrogateHi+1, unicode.MaxRune)

	returned = true
	return out, -1, true
}

// buildAutomatonUTF8 returns the combined UTF-8 byte-level automaton of rules,
// in the order of registration, with at most budget states.
func buildAutomatonUTF8(rules []automatonRule, budget int) (*automaton, error) {
	dfas := make([]*ruleAutomaton, len(rules))
	for i, r := range rules {
		d, err := ruleAutomatonUTF8Of(r.rule, budget)
		if err != nil {
			return nil, &automatonError{index: i, typ: r.typ, reason: err.Error()}
		}
		dfas[i] = d
	}

	p, ok := newProduct(dfas, budget)
	if !ok {
		k := len(dfas)
		for k > 1 {
			if _, ok := newProduct(dfas[:k-1], budget); ok {
				break
			}
			k--
		}
		over := k - 1
		return nil, &automatonError{
			index:  over,
			typ:    rules[over].typ,
			reason: fmt.Sprintf("with the rules before it, the automaton needs more than %d states, the budget", budget),
		}
	}

	return p.minimize(), nil
}

type utf8NFAEdge struct {
	lo, hi byte
	to     int32
}

type utf8NFAState struct {
	eps         []int32
	edges       []utf8NFAEdge
	accept      bool
	pendingRead bool
}

type utf8NFAFrag struct {
	start, end int32
}

type utf8NFABuilder struct {
	states    []utf8NFAState
	budget    int
	maxStates int
	overLimit bool
	leafSeqs  map[*leaf][]utf8Seq
}

func (b *utf8NFABuilder) newState() int32 {
	if b.maxStates > 0 && len(b.states) >= b.maxStates {
		b.overLimit = true
		return 0
	}
	id := int32(len(b.states))
	b.states = append(b.states, utf8NFAState{})
	return id
}

func (b *utf8NFABuilder) emptyFrag() utf8NFAFrag {
	s := b.newState()
	return utf8NFAFrag{start: s, end: s}
}

func (b *utf8NFABuilder) seqFrag(frags []utf8NFAFrag) utf8NFAFrag {
	if len(frags) == 0 {
		return b.emptyFrag()
	}
	cur := frags[0]
	for _, f := range frags[1:] {
		b.states[cur.end].eps = append(b.states[cur.end].eps, f.start)
		cur.end = f.end
	}
	return cur
}

func (b *utf8NFABuilder) altFrag(frags []utf8NFAFrag) utf8NFAFrag {
	start := b.newState()
	end := b.newState()
	for _, f := range frags {
		b.states[start].eps = append(b.states[start].eps, f.start)
		b.states[f.end].eps = append(b.states[f.end].eps, end)
	}
	return utf8NFAFrag{start: start, end: end}
}

func (b *utf8NFABuilder) utf8SeqsFrag(seqs []utf8Seq) utf8NFAFrag {
	start := b.newState()
	end := b.newState()
	if b.overLimit {
		return utf8NFAFrag{}
	}
	if len(seqs) == 0 {
		// Preserve the VM's pending read for an empty class (e.g. AnyRune.Not())
		// so Alive and NextLookahead match the VM.
		b.states[start].pendingRead = true
		return utf8NFAFrag{start: start, end: end}
	}
	for _, seq := range seqs {
		cur := start
		for i, br := range seq {
			var next int32
			if i == len(seq)-1 {
				next = end
			} else {
				next = b.newState()
				if b.overLimit {
					return utf8NFAFrag{}
				}
			}
			b.states[cur].edges = append(b.states[cur].edges, utf8NFAEdge{lo: br.lo, hi: br.hi, to: next})
			cur = next
		}
	}
	return utf8NFAFrag{start: start, end: end}
}

func (b *utf8NFABuilder) compileNode(n *node) (utf8NFAFrag, error) {
	switch n.kind {
	case nodeLeaf:
		return b.compileLeaf(n.leaf)
	case nodeSeq:
		frags := make([]utf8NFAFrag, len(n.parts))
		for i, p := range n.parts {
			f, err := b.compileNode(p)
			if err != nil {
				return utf8NFAFrag{}, err
			}
			frags[i] = f
		}
		return b.seqFrag(frags), nil
	case nodeAlt:
		frags := make([]utf8NFAFrag, len(n.parts))
		for i, p := range n.parts {
			f, err := b.compileNode(p)
			if err != nil {
				return utf8NFAFrag{}, err
			}
			frags[i] = f
		}
		return b.altFrag(frags), nil
	case nodeOpt:
		sub, err := b.compileNode(n.parts[0])
		if err != nil {
			return utf8NFAFrag{}, err
		}
		start := b.newState()
		end := b.newState()
		b.states[start].eps = append(b.states[start].eps, sub.start, end)
		b.states[sub.end].eps = append(b.states[sub.end].eps, end)
		return utf8NFAFrag{start: start, end: end}, nil
	case nodeMany:
		sub, err := b.compileNode(n.parts[0])
		if err != nil {
			return utf8NFAFrag{}, err
		}
		start := b.newState()
		end := b.newState()
		b.states[start].eps = append(b.states[start].eps, sub.start, end)
		b.states[sub.end].eps = append(b.states[sub.end].eps, sub.start, end)
		return utf8NFAFrag{start: start, end: end}, nil
	case nodeMany1:
		sub, err := b.compileNode(n.parts[0])
		if err != nil {
			return utf8NFAFrag{}, err
		}
		start := b.newState()
		end := b.newState()
		b.states[start].eps = append(b.states[start].eps, sub.start)
		b.states[sub.end].eps = append(b.states[sub.end].eps, sub.start, end)
		return utf8NFAFrag{start: start, end: end}, nil
	case nodeRepeat:
		if n.min >= b.budget || n.max >= b.budget {
			return utf8NFAFrag{}, fmt.Errorf("the rule alone needs more than %d states, the budget", b.budget)
		}
		if n.max < 0 {
			var frags []utf8NFAFrag
			for i := 0; i < n.min; i++ {
				f, err := b.compileNode(n.parts[0])
				if err != nil {
					return utf8NFAFrag{}, err
				}
				frags = append(frags, f)
			}
			sub, err := b.compileNode(n.parts[0])
			if err != nil {
				return utf8NFAFrag{}, err
			}
			start := b.newState()
			end := b.newState()
			if b.overLimit {
				return utf8NFAFrag{}, fmt.Errorf("the rule alone needs more than %d states, the budget", b.budget)
			}
			b.states[start].eps = append(b.states[start].eps, sub.start, end)
			b.states[sub.end].eps = append(b.states[sub.end].eps, sub.start, end)
			frags = append(frags, utf8NFAFrag{start: start, end: end})
			return b.seqFrag(frags), nil
		}
		// Bounded repeat {min, max}: chain max copies linearly and link each
		// boundary from min..max directly to end so subset construction stays
		// O(max) rather than O(max^2).
		start := b.newState()
		end := b.newState()
		if b.overLimit {
			return utf8NFAFrag{}, fmt.Errorf("the rule alone needs more than %d states, the budget", b.budget)
		}
		cur := start
		if n.min == 0 {
			b.states[cur].eps = append(b.states[cur].eps, end)
		}
		for i := 1; i <= n.max; i++ {
			f, err := b.compileNode(n.parts[0])
			if err != nil {
				return utf8NFAFrag{}, err
			}
			b.states[cur].eps = append(b.states[cur].eps, f.start)
			cur = f.end
			if i >= n.min {
				b.states[cur].eps = append(b.states[cur].eps, end)
			}
		}
		return utf8NFAFrag{start: start, end: end}, nil
	default:
		return utf8NFAFrag{}, fmt.Errorf("unsupported node kind %d", n.kind)
	}
}

func (b *utf8NFABuilder) compileLeaf(l *leaf) (utf8NFAFrag, error) {
	switch m := l.m.(type) {
	case literalMatcher:
		start := b.newState()
		cur := start
		var buf [utf8.UTFMax]byte
		for _, r := range m.lit {
			if !utf8.ValidRune(r) {
				// Unmatchable rune in UTF-8 mode.
				dead := b.newState()
				return utf8NFAFrag{start: start, end: dead}, nil
			}
			n := utf8.EncodeRune(buf[:], r)
			for i := 0; i < n; i++ {
				next := b.newState()
				b.states[cur].edges = append(b.states[cur].edges, utf8NFAEdge{lo: buf[i], hi: buf[i], to: next})
				cur = next
			}
		}
		return utf8NFAFrag{start: start, end: cur}, nil

	case literalFoldMatcher:
		frags := make([]utf8NFAFrag, len(m.lit))
		for i, r := range m.lit {
			rs := runeSetFromRunes(foldSet(r))
			frags[i] = b.utf8SeqsFrag(utf8Sequences(rs))
		}
		return b.seqFrag(frags), nil

	case literalsMatcher:
		return b.compileTrie(m, 0), nil

	case classMatcher:
		if m.min >= b.budget || m.max >= b.budget {
			return utf8NFAFrag{}, fmt.Errorf("the rule alone needs more than %d states, the budget", b.budget)
		}
		seqs, cached := b.leafSeqs[l]
		if !cached {
			rs, badR, ok := classRuneSet(m.c)
			if !ok {
				return utf8NFAFrag{}, fmt.Errorf("a class panicked on rune U+%04X", badR)
			}
			seqs = utf8Sequences(rs)
			if b.leafSeqs == nil {
				b.leafSeqs = map[*leaf][]utf8Seq{}
			}
			b.leafSeqs[l] = seqs
		}
		if m.max < 0 {
			var frags []utf8NFAFrag
			for i := 0; i < m.min; i++ {
				frags = append(frags, b.utf8SeqsFrag(seqs))
				if b.overLimit {
					return utf8NFAFrag{}, fmt.Errorf("the rule alone needs more than %d states, the budget", b.budget)
				}
			}
			sub := b.utf8SeqsFrag(seqs)
			start := b.newState()
			end := b.newState()
			if b.overLimit {
				return utf8NFAFrag{}, fmt.Errorf("the rule alone needs more than %d states, the budget", b.budget)
			}
			b.states[start].eps = append(b.states[start].eps, sub.start, end)
			b.states[sub.end].eps = append(b.states[sub.end].eps, sub.start, end)
			frags = append(frags, utf8NFAFrag{start: start, end: end})
			return b.seqFrag(frags), nil
		}
		start := b.newState()
		end := b.newState()
		if b.overLimit {
			return utf8NFAFrag{}, fmt.Errorf("the rule alone needs more than %d states, the budget", b.budget)
		}
		cur := start
		if m.min == 0 {
			b.states[cur].eps = append(b.states[cur].eps, end)
		}
		for i := 1; i <= m.max; i++ {
			f := b.utf8SeqsFrag(seqs)
			if b.overLimit {
				return utf8NFAFrag{}, fmt.Errorf("the rule alone needs more than %d states, the budget", b.budget)
			}
			b.states[cur].eps = append(b.states[cur].eps, f.start)
			cur = f.end
			if i >= m.min {
				b.states[cur].eps = append(b.states[cur].eps, end)
			}
		}
		return utf8NFAFrag{start: start, end: end}, nil
	}
	return utf8NFAFrag{}, fmt.Errorf("unsupported leaf matcher")
}

func (b *utf8NFABuilder) compileTrie(m literalsMatcher, at int) utf8NFAFrag {
	t := m.trie[at]
	var alts []utf8NFAFrag
	if t.end {
		alts = append(alts, b.emptyFrag())
	}
	runes := make([]rune, 0, len(t.next))
	for r := range t.next {
		runes = append(runes, r)
	}
	sort.Slice(runes, func(i, j int) bool { return runes[i] < runes[j] })
	for _, r := range runes {
		var rs runeSet
		if m.fold {
			rs = runeSetFromRunes(foldSet(r))
		} else {
			rs = runeSetFromSingle(r)
		}
		edgeFrag := b.utf8SeqsFrag(utf8Sequences(rs))
		childFrag := b.compileTrie(m, t.next[r])
		alts = append(alts, b.seqFrag([]utf8NFAFrag{edgeFrag, childFrag}))
	}
	return b.altFrag(alts)
}

func runeSetFromRunes(runes []rune) runeSet {
	if len(runes) == 0 {
		return nil
	}
	ranges := make([]runeRange, len(runes))
	for i, r := range runes {
		ranges[i] = runeRange{lo: r, hi: r}
	}
	return normalizeRuneSet(ranges)
}

// ruleAutomatonUTF8Of builds the deterministic byte-level automaton of r in
// UTF-8 mode with at most budget states.
func ruleAutomatonUTF8Of(r bytescan.Rule, budget int) (*ruleAutomaton, error) {
	if r == nil {
		return nil, fmt.Errorf("the rule is nil")
	}
	n := nodeOf("buildAutomatonUTF8", 0, r)
	if reason := notCovered(n); reason != "" {
		return nil, fmt.Errorf("%s", reason)
	}

	b := &utf8NFABuilder{
		budget:    budget,
		maxStates: budget * 16,
	}
	frag, err := b.compileNode(n)
	if err != nil {
		return nil, err
	}
	if b.overLimit {
		return nil, fmt.Errorf("the rule alone needs more than %d states, the budget", budget)
	}
	b.states[frag.end].accept = true

	return determinizeUTF8NFA(b.states, frag.start, budget)
}

func determinizeUTF8NFA(states []utf8NFAState, start int32, budget int) (*ruleAutomaton, error) {
	seenStamp := make([]uint32, len(states))
	var stamp uint32
	var stack []int32
	epsClosure := func(seeds []int32) []int32 {
		stamp++
		stack = stack[:0]
		out := make([]int32, 0, len(seeds))
		for _, s := range seeds {
			if seenStamp[s] != stamp {
				seenStamp[s] = stamp
				stack = append(stack, s)
				out = append(out, s)
			}
		}
		for len(stack) > 0 {
			cur := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			for _, nxt := range states[cur].eps {
				if seenStamp[nxt] != stamp {
					seenStamp[nxt] = stamp
					stack = append(stack, nxt)
					out = append(out, nxt)
				}
			}
		}
		sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
		return out
	}

	setToKey := func(set []int32) string {
		buf := make([]byte, len(set)*4)
		for i, s := range set {
			buf[i*4] = byte(s)
			buf[i*4+1] = byte(s >> 8)
			buf[i*4+2] = byte(s >> 16)
			buf[i*4+3] = byte(s >> 24)
		}
		return string(buf)
	}

	d := &ruleAutomaton{}
	index := map[string]int32{}
	var dfaSets [][]int32

	intern := func(set []int32) (int32, bool) {
		k := setToKey(set)
		if id, ok := index[k]; ok {
			return id, true
		}
		if len(dfaSets) >= budget {
			return 0, false
		}
		id := int32(len(dfaSets))
		index[k] = id
		dfaSets = append(dfaSets, set)

		accept := false
		alive := false
		for _, s := range set {
			if states[s].accept {
				accept = true
			}
			if len(states[s].edges) > 0 || states[s].pendingRead {
				alive = true
			}
		}
		d.accept = append(d.accept, accept)
		d.alive = append(d.alive, alive)
		d.next = append(d.next, make([]int32, automatonBytes)...)
		return id, true
	}

	startSet := epsClosure([]int32{start})
	// Start state does not accept empty input before any byte is read.
	id0, ok := intern(startSet)
	if !ok {
		return nil, fmt.Errorf("its automaton needs more than %d states, the budget", budget)
	}
	d.accept[id0] = false

	var buckets [automatonBytes][]int32
	for st := 0; st < len(dfaSets); st++ {
		for i := range buckets {
			buckets[i] = buckets[i][:0]
		}
		for _, ns := range dfaSets[st] {
			for _, e := range states[ns].edges {
				for c := int(e.lo); c <= int(e.hi); c++ {
					buckets[c] = append(buckets[c], e.to)
				}
			}
		}
		base := st * automatonBytes
		for c := 0; c < automatonBytes; c++ {
			var nextSet []int32
			if len(buckets[c]) > 0 {
				nextSet = epsClosure(buckets[c])
			}
			nxt, ok := intern(nextSet)
			if !ok {
				return nil, fmt.Errorf("its automaton needs more than %d states, the budget", budget)
			}
			d.next[base+c] = nxt
		}
	}

	return d, nil
}
