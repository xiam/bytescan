package gen

import (
	"path/filepath"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/xiam/bytescan/exp/matcher"
	"github.com/xiam/bytescan/internal/tables"
	"github.com/xiam/bytescan/rules/core"
)

// TestSamples checks the samples of the generated test: the input of each
// state leads to that state, no shorter input does, and the bytes of the
// classes are the smallest byte of each class, in the order of the classes.
func TestSamples(t *testing.T) {
	set := matcher.Set{Name: "s", Rules: []matcher.Rule{
		{Type: "CDATA", Rule: core.Literal("<![CDATA[")},
		{Type: "TAG", Rule: core.Sequence(core.Literal("<"), core.RuneRun(core.ASCIILetter))},
		{Type: "TEXT", Rule: core.RuneRun(core.RuneSet("<").Not())},
	}}
	_, encoded, err := set.Encode()
	require.NoError(t, err)
	version, _ := tables.Version(encoded)
	tab, err := tables.Decode(encoded, version)
	require.NoError(t, err)

	from, by, classes := samples(tab)
	require.Len(t, from, len(tab.Accept))
	require.Len(t, by, len(tab.Accept))
	require.Len(t, classes, tab.Classes())

	// The input of each state, as the generated test builds it.
	var pathOf func(st int32) string
	pathOf = func(st int32) string {
		if st == 0 {
			return ""
		}
		return pathOf(from[st]) + by[st:st+1]
	}

	// The depth of each state in a breadth-first walk over the bytes.
	step := func(st int32, b byte) int32 { return tab.Next[int(st)*tab.Classes()+int(tab.Class[b])] }
	depth := map[int32]int{0: 0}
	for frontier := []int32{0}; len(frontier) > 0; {
		var next []int32
		for _, st := range frontier {
			for b := 0; b < tables.Bytes; b++ {
				if to := step(st, byte(b)); !hasKey(depth, to) {
					depth[to] = depth[st] + 1
					next = append(next, to)
				}
			}
		}
		frontier = next
	}

	for want := range from {
		path := pathOf(int32(want))
		st := int32(0)
		for i := 0; i < len(path); i++ {
			st = step(st, path[i])
		}
		assert.Equalf(t, int32(want), st, "the path %q", path)
		assert.Equalf(t, depth[int32(want)], len(path), "the path %q of state %d is not a shortest one", path, want)
	}

	for c := 0; c < len(classes); c++ {
		b := classes[c]
		assert.Equal(t, uint8(c), tab.Class[b], "the byte %#x", b)
		for smaller := 0; smaller < int(b); smaller++ {
			assert.NotEqual(t, uint8(c), tab.Class[smaller], "the byte %#x of class %d is not its smallest", b, c)
		}
	}
}

func hasKey(m map[int32]int, k int32) bool {
	_, ok := m[k]
	return ok
}

// TestQuoteBytes checks that every byte value reads back from the literal of
// quoteBytes as itself, and that quoteTables reads back as its input.
func TestQuoteBytes(t *testing.T) {
	all := make([]byte, 256)
	for b := range all {
		all[b] = byte(b)
	}

	got, err := strconv.Unquote(quoteBytes(string(all)))
	require.NoError(t, err)
	assert.Equal(t, string(all), got)

	assert.Equal(t, `"a\x00\"\\~\x7f\x80"`, quoteBytes("a\x00\"\\~\x7f\x80"))
	assert.Equal(t, "\"\" +\n\"\\x00\\x01\"", quoteTables("\x00\x01"))
}

// TestTestPath checks the name of the test of the generated file.
func TestTestPath(t *testing.T) {
	f := File{Path: filepath.Join("lexer", "matchers_gen.go")}
	assert.Equal(t, filepath.Join("lexer", "matchers_gen_test.go"), f.testPath())
}
