package gen_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/xiam/bytescan/exp/matcher"
	"github.com/xiam/bytescan/exp/matcher/gen"
	"github.com/xiam/bytescan/rules/core"
)

// consumerSource is a consumer package that declares a package-level name
// matcher of its own, and imports exp/matcher under another name. The
// generated file and its test import exp/matcher as bytescanmatcher, so they
// compile beside it.
const consumerSource = `package lexer

import (
	xm "github.com/xiam/bytescan/exp/matcher"
	"github.com/xiam/bytescan/rules/core"
)

// matcher is a name of the consumer that the generated code must not hide.
type matcher struct{ name string }

var _ = matcher{name: "words"}

func matcherSets() []xm.Set {
	return []xm.Set{{Name: "words", Rules: []xm.Rule{
		{Type: "WORD", Rule: core.RuneRun(core.ASCIILetter)},
		{Type: "SPACE", Rule: core.RuneRun(core.ASCIISpace)},
	}}}
}
`

// TestFileCompilesBesideMatcher writes the generated file and its test into a
// consumer package that declares its own matcher, in a module that uses this
// one, and runs the generated test there with the go command.
func TestFileCompilesBesideMatcher(t *testing.T) {
	goTool, err := exec.LookPath("go")
	require.NoError(t, err, "the go command is needed to build the consumer")

	root := strings.TrimSpace(string(run(t, goTool, ".", "list", "-m", "-f", "{{.Dir}}")))
	dir := t.TempDir()

	goMod := "module example.com/lexer\n\ngo 1.21.1\n\n" +
		"require github.com/xiam/bytescan v0.0.0\n\n" +
		"replace github.com/xiam/bytescan => " + root + "\n"
	goSum, err := os.ReadFile(filepath.Join(root, "go.sum"))
	require.NoError(t, err)

	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte(goMod), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.sum"), goSum, 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "lexer.go"), []byte(consumerSource), 0o644))

	f := gen.File{
		Package:  "lexer",
		Path:     filepath.Join(dir, "matchers_gen.go"),
		Command:  "go generate .",
		SetsFunc: "matcherSets",
		Sets: []matcher.Set{{Name: "words", Rules: []matcher.Rule{
			{Type: "WORD", Rule: core.RuneRun(core.ASCIILetter)},
			{Type: "SPACE", Rule: core.RuneRun(core.ASCIISpace)},
		}}},
	}
	require.NoError(t, f.Write())

	run(t, goTool, dir, "test", "-count=1", ".")
}

const mixedConsumerSource = `package mixedlexer

import (
	xm "github.com/xiam/bytescan/exp/matcher"
	"github.com/xiam/bytescan/rules/core"
)

func matcherSets() []xm.Set {
	return []xm.Set{
		{
			Name: "raw_words",
			Rules: []xm.Rule{
				{Type: "WORD", Rule: core.RuneRun(core.ASCIILetter)},
				{Type: "SPACE", Rule: core.RuneRun(core.ASCIISpace)},
			},
		},
		{
			Name: "utf8_words",
			UTF8: true,
			Rules: []xm.Rule{
				{Type: "WORD", Rule: core.RuneRun(core.UnicodeLetter)},
				{Type: "SPACE", Rule: core.RuneRun(core.ASCIISpace)},
			},
		},
	}
}
`

func TestFileCompilesMixedRawAndUTF8(t *testing.T) {
	goTool, err := exec.LookPath("go")
	require.NoError(t, err, "the go command is needed to build the consumer")

	root := strings.TrimSpace(string(run(t, goTool, ".", "list", "-m", "-f", "{{.Dir}}")))
	dir := t.TempDir()

	goMod := "module example.com/mixedlexer\n\ngo 1.21.1\n\n" +
		"require github.com/xiam/bytescan v0.0.0\n\n" +
		"replace github.com/xiam/bytescan => " + root + "\n"
	goSum, err := os.ReadFile(filepath.Join(root, "go.sum"))
	require.NoError(t, err)

	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte(goMod), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.sum"), goSum, 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "lexer.go"), []byte(mixedConsumerSource), 0o644))

	f := gen.File{
		Package:  "mixedlexer",
		Path:     filepath.Join(dir, "matchers_gen.go"),
		Command:  "go generate .",
		SetsFunc: "matcherSets",
		Sets: []matcher.Set{
			{
				Name: "raw_words",
				Rules: []matcher.Rule{
					{Type: "WORD", Rule: core.RuneRun(core.ASCIILetter)},
					{Type: "SPACE", Rule: core.RuneRun(core.ASCIISpace)},
				},
			},
			{
				Name: "utf8_words",
				UTF8: true,
				Rules: []matcher.Rule{
					{Type: "WORD", Rule: core.RuneRun(core.UnicodeLetter)},
					{Type: "SPACE", Rule: core.RuneRun(core.ASCIISpace)},
				},
			},
		},
	}
	require.NoError(t, f.Write())

	run(t, goTool, dir, "test", "-count=1", ".")
}

// run runs the go command with args in dir, offline, and returns its output.
func run(t *testing.T, goTool, dir string, args ...string) []byte {
	t.Helper()
	cmd := exec.Command(goTool, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOFLAGS=-mod=mod", "GOPROXY=off", "GOWORK=off")
	out, err := cmd.CombinedOutput()
	require.NoErrorf(t, err, "go %s:\n%s", strings.Join(args, " "), out)
	return out
}
