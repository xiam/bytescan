package core

import (
	"fmt"
	"slices"

	"github.com/xiam/bytescan"
	"github.com/xiam/bytescan/internal/tables"
)

// The combined automaton of a rule set ("The generator" in
// docs/specs/production-mode.md).
//
// buildAutomaton turns the rules of one scanner, in the order of
// registration, into one deterministic automaton over bytes. A state stands
// for what every rule of the set can still match after the bytes read since
// the start of a token. Each state records the first registered rule that
// matches exactly those bytes, which is the tie-break of the VM among
// matches of the same length, and whether any rule can read another byte,
// which is when the VM decides a token. A caller that steps the automaton
// once for each byte, remembers the last state that accepts, and stops at the
// first state where no rule can read on (or at the end of input) gives the
// tokens of the VM on a byte cursor.
//
// The generator covers a rule set only when every rule is a pure core rule:
// built by this package from matchers alone, with no lookahead and no part
// that this package did not build. Such a rule has a program that needs no
// log (program.needsLog), and the engine steps it with coreStep, which reads
// only the current symbol. So the rule is a deterministic automaton whose
// states are its merged sets of threads, as for its table (table.go). The
// generator builds that automaton for each rule from the engine's own start
// (newSnapshot) and steps (coreStep.read), over the 256 byte values, which a
// byte cursor gives as the runes U+0000 to U+00FF. The combined automaton is
// the product of the automata of the rules, minimized, with the bytes that
// behave the same in every state grouped into classes.
//
// The generator refuses any other rule set, whole, with an error that names
// the first rule it does not cover and the reason (automatonError). It never
// builds an automaton for a part of a set. It also refuses a set whose
// automaton needs more states than its budget, maxAutomatonStates, and names
// the rule that takes the set over it. A reason of one rule alone comes
// before the budget of the set: the set is refused for its first rule that
// is not covered, even when an earlier rule takes it over the budget.

// maxAutomatonStates is the budget of states of a combined automaton: the
// most states that the generator builds for one rule alone, and for the
// product of the rules of a set before minimization. A rule set over it is
// refused, and its scanner keeps the VM. A counted repetition costs one state
// for each count, so RuneRunMax(c, n) alone needs n+2 states: the start, one
// for each count, and the state where nothing can read on. The budget is that
// of a table (maxTableStates), so that the counted runs of up to 1000 of the
// reference cases fit with room.
const maxAutomatonStates = maxTableStates

// automatonBytes is the number of byte values, the alphabet of an automaton.
const automatonBytes = 256

// noRule is the rule of a state where no rule accepts.
const noRule = -1

// An automaton is the combined automaton of a rule set. State 0 is the start
// state, before the first byte of a token. It is immutable once built.
type automaton struct {
	// class is the byte class of each byte value: two bytes share a class
	// when they lead from every state to the same state.
	class [automatonBytes]uint8

	// classes is the number of byte classes.
	classes int

	// next is the state after each byte class in each state: next[st*classes
	// + c] for the state st and the class c.
	next []int32

	// accept is, for each state, the index in the rule set of the first
	// registered rule that matches the bytes read up to that state, or
	// noRule.
	accept []int32

	// alive tells, for each state, whether a rule can read another byte.
	// A state where no rule can read on decides the token.
	alive []bool

	// built is the number of states of the product before minimization.
	built int
}

// step returns the state after the byte b in the state st.
func (a *automaton) step(st int32, b byte) int32 {
	return a.next[int(st)*a.classes+int(a.class[b])]
}

// encode returns the tables of a as generated code passes them to
// matcher.Register of package exp/matcher: their encoding (package
// internal/tables) in the format codeFormatVersion.
func (a *automaton) encode() string {
	return a.encodeVersion(codeFormatVersion)
}

func (a *automaton) encodeVersion(version uint64) string {
	return tables.Encode(version, &tables.Tables{
		Class:  a.class,
		Next:   a.next,
		Accept: a.accept,
		Alive:  a.alive,
	})
}

// states returns the number of states of a.
func (a *automaton) states() int {
	return len(a.accept)
}

// automatonRule is one rule of the rule set of buildAutomaton, with its token
// type, which errors name.
type automatonRule struct {
	typ  bytescan.TokenType
	rule bytescan.Rule
}

// An automatonError is the refusal of a rule set by buildAutomaton. It names
// the rule, by its position from 1 and its token type, and the reason.
type automatonError struct {
	index  int // the position of the rule in the set, from 0
	typ    bytescan.TokenType
	reason string
}

func (e *automatonError) Error() string {
	return fmt.Sprintf("core: rule %d (%s) is not covered by the generator: %s", e.index+1, e.typ, e.reason)
}

// buildAutomaton returns the combined automaton of the rule set rules, in
// the order of registration, with at most budget states. It returns an
// *automatonError, and no automaton, when it does not cover the set.
func buildAutomaton(rules []automatonRule, budget int) (*automaton, error) {
	dfas := make([]*ruleAutomaton, len(rules))
	for i, r := range rules {
		d, err := ruleAutomatonOf(r.rule, budget)
		if err != nil {
			return nil, &automatonError{index: i, typ: r.typ, reason: err.Error()}
		}
		dfas[i] = d
	}

	p, ok := newProduct(dfas, budget)
	if !ok {
		// The product of the first k rules is the projection of the product
		// of the first k+1, so its size grows with k: the first prefix over
		// the budget names the rule that takes the set over it.
		k := len(dfas)
		for k > 1 {
			if _, ok := newProduct(dfas[:k-1], budget); ok {
				break
			}
			k--
		}
		over := k - 1 // the rule that takes the set over the budget
		return nil, &automatonError{
			index:  over,
			typ:    rules[over].typ,
			reason: fmt.Sprintf("with the rules before it, the automaton needs more than %d states, the budget", budget),
		}
	}

	return p.minimize(), nil
}

// A ruleAutomaton is the automaton of one pure core rule over bytes. State 0
// is the start state.
type ruleAutomaton struct {
	// next is the state after each byte: next[st*automatonBytes + b].
	next []int32

	// accept tells whether the rule matches the bytes read up to a state.
	accept []bool

	// alive tells whether the rule can read another byte in a state: whether
	// the state has a thread.
	alive []bool
}

// ruleAutomatonOf returns the automaton of the rule r with at most budget
// states, or an error that says why it does not cover r.
func ruleAutomatonOf(r bytescan.Rule, budget int) (d *ruleAutomaton, err error) {
	if r == nil {
		return nil, fmt.Errorf("the rule is nil")
	}

	n := nodeOf("buildAutomaton", 0, r)
	if reason := notCovered(n); reason != "" {
		return nil, fmt.Errorf("%s", reason)
	}
	prog := compile("buildAutomaton", n)
	if prog.needsLog { // notCovered has found every such part already
		return nil, fmt.Errorf("its program reads symbols again")
	}

	// A class is a function of the caller, and it may panic. The VM then
	// retires the rule for the token; the generator refuses the rule. b is
	// the byte being stepped, which the refusal names.
	//
	// The completion flag, not the result of recover, detects the panic, as
	// in callRule of the VM: with GODEBUG panicnil=1, recover returns nil for
	// panic(nil), and the rule must still be refused.
	b := -1
	returned := false
	defer func() {
		if !returned {
			v := recover()
			d, err = nil, fmt.Errorf("a class panicked on the byte 0x%02X: %v", b, v)
		}
	}()

	var start []leafThread
	for _, t := range newSnapshot(prog).threads {
		start = append(start, leafThread{pc: t.pc, state: t.state})
	}

	// intern returns the state of the set of threads set with the flag
	// accept, and adds it when it is new. It reports false when a new state
	// would go over the budget.
	d = &ruleAutomaton{}
	index := map[string]int32{}
	var sets [][]leafThread
	var key []byte
	intern := func(set []leafThread, accept bool) (int32, bool) {
		set = canonical(set)
		key = append(key[:0], boolByte(accept))
		key = setKey(key, set)
		if i, ok := index[string(key)]; ok {
			return i, true
		}
		if len(sets) == budget {
			return 0, false
		}

		i := int32(len(sets))
		index[string(key)] = i
		sets = append(sets, slices.Clone(set))
		d.accept = append(d.accept, accept)
		d.alive = append(d.alive, len(set) > 0)
		d.next = append(d.next, make([]int32, automatonBytes)...)
		return i, true
	}
	intern(start, false)

	var out []thread
	for st := 0; st < len(sets); st++ {
		for b = 0; b < automatonBytes; b++ {
			// One step of snapshot.stepCore on the rune b, at position 1
			// of a fresh coreStep: the program reaches its end after b
			// when best is 1.
			c := coreStep{insts: prog.insts}
			out = out[:0]
			for _, t := range sets[st] {
				out = c.read(out, thread{pc: t.pc, state: t.state}, rune(b), 1)
			}
			accept := c.best == 1

			set := make([]leafThread, len(out))
			for j, t := range out {
				set[j] = leafThread{pc: t.pc, state: t.state}
			}
			to, ok := intern(set, accept)
			if !ok {
				returned = true
				return nil, fmt.Errorf("the rule alone needs more than %d states, the budget", budget)
			}
			d.next[st*automatonBytes+b] = to
		}
	}
	returned = true
	return d, nil
}

// boolByte returns 1 for true and 0 for false.
func boolByte(v bool) byte {
	if v {
		return 1
	}
	return 0
}

// notCovered returns why the generator does not cover the rule whose node
// graph is n, or "" when it does: the rule is not a core rule, it has a part
// that this package did not build, or it has a lookahead.
func notCovered(n *node) string {
	if n.kind == nodeLeaf && n.leaf.m == nil {
		return "it is not a rule that rules/core built"
	}

	opaque := false // a part that rules/core did not build
	look := false   // a lookahead
	seen := map[*node]bool{}
	var walk func(n *node)
	walk = func(n *node) {
		if seen[n] {
			return
		}
		seen[n] = true
		switch n.kind {
		case nodeLeaf:
			opaque = opaque || n.leaf.m == nil
		case nodeFollowedBy, nodeNotFollowedBy:
			look = true
		}
		for _, part := range n.parts {
			walk(part)
		}
	}
	walk(n)

	switch {
	case opaque:
		return "it has a part that rules/core did not build"
	case look:
		return "it has a lookahead (FollowedBy, NotFollowedBy, Keyword or Keywords)"
	}
	return ""
}

// A product is the product of the automata of the rules of a set, before
// minimization. A state holds one state of each rule.
type product struct {
	// class and classes are the byte classes of the rules: two bytes share a
	// class when they lead to the same state in every state of every rule.
	class   [automatonBytes]uint8
	classes int

	next   []int32 // next[st*classes + c]
	accept []int32
	alive  []bool
}

// newProduct returns the product of the automata dfas, in the order of
// registration, from the start state of each. It reports false when the
// product needs more than budget states.
func newProduct(dfas []*ruleAutomaton, budget int) (*product, bool) {
	p := &product{}
	p.classes = byteClasses(dfas, &p.class)
	reps := make([]int, p.classes) // the smallest byte of each class
	for b := automatonBytes - 1; b >= 0; b-- {
		reps[p.class[b]] = b
	}

	// intern returns the state of the tuple of rule states tuple, and adds
	// a copy when it is new. It reports false when a new state would go
	// over the budget.
	index := map[string]int32{}
	var tuples [][]int32
	var key []byte
	intern := func(tuple []int32) (int32, bool) {
		key = key[:0]
		for _, s := range tuple {
			key = appendVarint(key, int(s))
		}
		if i, ok := index[string(key)]; ok {
			return i, true
		}
		if len(tuples) == budget {
			return 0, false
		}

		i := int32(len(tuples))
		index[string(key)] = i
		tuples = append(tuples, slices.Clone(tuple))

		// The first registered rule that accepts, and whether any rule
		// can read on.
		accept := int32(noRule)
		alive := false
		for r, d := range dfas {
			if accept == noRule && d.accept[tuple[r]] {
				accept = int32(r)
			}
			alive = alive || d.alive[tuple[r]]
		}
		p.accept = append(p.accept, accept)
		p.alive = append(p.alive, alive)
		p.next = append(p.next, make([]int32, p.classes)...)
		return i, true
	}

	// tuple is scratch: intern keeps a copy of it.
	tuple := make([]int32, len(dfas))
	intern(tuple)
	for st := 0; st < len(tuples); st++ {
		for c, b := range reps {
			current := tuples[st]
			for r, d := range dfas {
				tuple[r] = d.next[int(current[r])*automatonBytes+b]
			}
			to, ok := intern(tuple)
			if !ok {
				return nil, false
			}
			p.next[st*p.classes+c] = to
		}
	}
	return p, true
}

// byteClasses sets class to the coarsest grouping of the bytes in which two
// bytes of a group lead to the same state from every state of every
// automaton of dfas, and returns the number of groups.
func byteClasses(dfas []*ruleAutomaton, class *[automatonBytes]uint8) int {
	*class = [automatonBytes]uint8{}
	n := 1
	ids := map[[2]int32]uint8{}
	for _, d := range dfas {
		for st := 0; st < len(d.accept); st++ {
			row := d.next[st*automatonBytes : (st+1)*automatonBytes]
			clear(ids)
			for b := 0; b < automatonBytes; b++ {
				// The class of b so far, and its state after st.
				k := [2]int32{int32(class[b]), row[b]}
				id, ok := ids[k]
				if !ok {
					id = uint8(len(ids))
					ids[k] = id
				}
				class[b] = id
			}
			n = len(ids)
		}
	}
	return n
}

// minimize returns the minimal automaton of p: the states of p that no input
// tells apart by the rule that accepts and by whether a rule can read on are
// one state. Its states are numbered in the order in which a breadth-first
// walk from the start state reaches them, and its byte classes are those of
// p, with the classes that lead to the same state from every state merged.
func (p *product) minimize() *automaton {
	n := len(p.accept)
	block := p.refine()

	// Number the blocks from the start state, breadth first.
	number := make([]int32, n) // the new state of each block, plus one
	var reps []int             // a state of p for each new state
	number[block[0]] = 1
	reps = append(reps, 0)
	for i := 0; i < len(reps); i++ {
		for c := 0; c < p.classes; c++ {
			next := p.next[reps[i]*p.classes+c]
			toBlock := block[next]
			if number[toBlock] == 0 {
				reps = append(reps, int(next))
				number[toBlock] = int32(len(reps))
			}
		}
	}

	// Merge the classes whose columns are the same.
	merged := map[string]uint8{}
	classOf := make([]uint8, p.classes)
	firstOf := []int{} // a class of p for each merged class
	var key []byte
	for c := 0; c < p.classes; c++ {
		key = key[:0]
		for _, s := range reps {
			to := number[block[p.next[s*p.classes+c]]] - 1 // the new state after c
			key = appendVarint(key, int(to))
		}
		id, ok := merged[string(key)]
		if !ok {
			id = uint8(len(merged))
			merged[string(key)] = id
			firstOf = append(firstOf, c)
		}
		classOf[c] = id
	}

	a := &automaton{classes: len(merged), built: n}
	for b := 0; b < automatonBytes; b++ {
		a.class[b] = classOf[p.class[b]]
	}

	a.next = make([]int32, len(reps)*a.classes)
	a.accept = make([]int32, len(reps))
	a.alive = make([]bool, len(reps))
	for st, s := range reps {
		a.accept[st] = p.accept[s]
		a.alive[st] = p.alive[s]
		for c, pc := range firstOf {
			to := number[block[p.next[s*p.classes+pc]]] - 1 // the new state after pc
			a.next[st*a.classes+c] = to
		}
	}
	return a
}

// refine returns the block of each state of p in the coarsest partition of
// its states that separates the states by their rule and their alive flag,
// and in which the states of a block lead, on each class, to states of one
// block. It is Hopcroft's algorithm.
func (p *product) refine() []int32 {
	n := len(p.accept) // the states
	k := p.classes     // the classes

	// The states that lead to each state on each class: from[(t*k+c)].
	start := make([]int32, n*k+1)
	for s := 0; s < n; s++ {
		for c := 0; c < k; c++ {
			start[int(p.next[s*k+c])*k+c+1]++
		}
	}
	for i := 1; i < len(start); i++ {
		start[i] += start[i-1]
	}
	from := make([]int32, n*k)
	fill := slices.Clone(start[:n*k])
	for s := 0; s < n; s++ {
		for c := 0; c < k; c++ {
			at := int(p.next[s*k+c])*k + c
			from[fill[at]] = int32(s)
			fill[at]++
		}
	}

	// The partition: elems holds the states, each block a range of it.
	block := make([]int32, n) // the block of each state
	where := make([]int32, n) // the position of each state in elems
	elems := make([]int32, n)
	var first, end []int32 // the range of each block in elems
	{
		ids := map[[2]int32]int32{}
		count := []int32{}
		for s := 0; s < n; s++ {
			key := [2]int32{p.accept[s], int32(boolByte(p.alive[s]))}
			id, ok := ids[key]
			if !ok {
				id = int32(len(ids))
				ids[key] = id
				count = append(count, 0)
			}
			block[s] = id
			count[id]++
		}
		at := int32(0)
		for _, c := range count {
			first = append(first, at)
			at += c
			end = append(end, at)
		}
		fill := slices.Clone(first)
		for s := 0; s < n; s++ {
			b := block[s]
			elems[fill[b]] = int32(s)
			where[s] = fill[b]
			fill[b]++
		}
	}

	// The splitters waiting: a block and a class. Every initial block is
	// one, on every class.
	type splitter struct{ block, class int32 }
	var work []splitter
	waiting := map[splitter]bool{}
	for b := range first {
		for c := 0; c < k; c++ {
			sp := splitter{int32(b), int32(c)}
			work = append(work, sp)
			waiting[sp] = true
		}
	}

	marked := make([]int32, 0, n) // the blocks with marked states
	nmarked := make([]int32, n)   // the marked states of each block, at its start
	var targets []int32
	for len(work) > 0 {
		sp := work[len(work)-1]
		work = work[:len(work)-1]
		delete(waiting, sp)

		// Mark every state that leads into the block on the class: move
		// it to the front of its own block. The marks move states inside
		// elems, so the states of the splitter are read from a copy.
		marked = marked[:0]
		targets = append(targets[:0], elems[first[sp.block]:end[sp.block]]...)
		for _, t := range targets {
			at := int(t)*k + int(sp.class)
			for _, s := range from[start[at]:start[at+1]] {
				b := block[s]
				if where[s] < first[b]+nmarked[b] {
					continue // marked already
				}
				if nmarked[b] == 0 {
					marked = append(marked, b)
				}
				// Swap s with the first unmarked state of b. Each tuple
				// assignment reads its right side before it writes.
				j := first[b] + nmarked[b]
				other := elems[j]
				elems[j], elems[where[s]] = s, other
				where[other], where[s] = where[s], j
				nmarked[b]++
			}
		}

		// Split every block that is only partly marked.
		for _, b := range marked {
			m := nmarked[b]
			nmarked[b] = 0
			if first[b]+m == end[b] {
				continue // the whole block is marked
			}
			// The marked part becomes a new block.
			nb := int32(len(first))
			first = append(first, first[b])
			end = append(end, first[b]+m)
			first[b] += m
			for i := first[nb]; i < end[nb]; i++ {
				block[elems[i]] = nb
			}

			// Hopcroft's rule: when (b, c) still waits, both halves must
			// wait, and b does already; otherwise the smaller half is
			// enough.
			for c := 0; c < k; c++ {
				old := splitter{b, int32(c)}
				small := nb
				if end[b]-first[b] < end[nb]-first[nb] {
					small = b
				}
				if waiting[old] {
					small = nb
				}
				sp := splitter{small, int32(c)}
				if !waiting[sp] {
					work = append(work, sp)
					waiting[sp] = true
				}
			}
		}
	}
	return block
}
