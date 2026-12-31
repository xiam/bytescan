package bench

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestColdCases lexes each cold case in the lane of the build (control in
// the normal build, instrumented with the tag bench): every input has 64
// bytes and lexes without an unknown token, and findCase finds the case. A
// case of another package is lexed by the tests of that package.
func TestColdCases(t *testing.T) {
	l := Control
	if tagged() {
		l = Instrumented
	}
	for _, c := range coldCases() {
		_, ok := findCase(c.name)
		assert.Truef(t, ok, "findCase(%q) finds nothing", c.name)
		if c.pkg != "" {
			continue
		}
		in := input(t, c)
		assert.Truef(t, len(in) == 64, "%s: %d bytes, want 64", c.name, len(in))
		res, err := lex(c, l, in, func() {}, func() {})
		require.NoErrorf(t, err, "%s: %v", c.name, err)
		assert.Falsef(t, res.Tokens == 0, "%s: no token", c.name)
	}
}

// TestCaseOfAnotherPackage checks that the case coldempty runs in the test
// binary of its own package: a comparison selects it, the report of one
// commit refuses it, and its package exists.
func TestCaseOfAnotherPackage(t *testing.T) {
	cs, _, err := selectCompare("coldempty")
	require.NoError(t, err)
	require.Len(t, cs, 1)
	assert.Equal(t, "internal/bench/markupset", cs[0].pkg)

	_, err = selectCases("coldempty")
	assert.ErrorContains(t, err, "only -kind compare builds")

	_, err = os.Stat(filepath.Join("..", "..", filepath.FromSlash(cs[0].pkg), "markupset_test.go"))
	assert.NoError(t, err, "the package of the case has no BenchmarkCase")
}
