package matcher_test

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The packages of the stable API never depend on the generated path, so a
// change to it or its removal breaks no user of that API (owner decision,
// 2026-12-08). They reach the generated path only through the internal
// bridges, which exp/matcher imports, and not the other way round.

// expPrefix starts the import path of every experimental package.
const expPrefix = "github.com/xiam/bytescan/exp/"

// buildTags are the tags that change which files a package compiles.
var buildTags = []string{"bench", "coreengine", "bytescan_vm"}

// TestStableImports checks, for every combination of buildTags, that the
// production dependency closure of each public package outside exp/ has no
// experimental package. Test files are not part of that closure.
func TestStableImports(t *testing.T) {
	goTool, err := exec.LookPath("go")
	require.NoError(t, err, "the go command is needed to list the dependencies")

	stable := stablePackages(t, goTool)
	require.Contains(t, stable, "github.com/xiam/bytescan")
	require.Contains(t, stable, "github.com/xiam/bytescan/rules/core")

	for mask := 0; mask < 1<<len(buildTags); mask++ {
		tags := tagSet(mask)
		args := append([]string{"list", "-deps", "-tags", tags, "-f", "{{.ImportPath}}"}, stable...)
		for _, dep := range goList(t, goTool, args...) {
			assert.Falsef(t, strings.HasPrefix(dep, expPrefix),
				"with tags %q, a stable package depends on %s", tags, dep)
		}
	}
}

// stablePackages returns the public packages of the module outside exp/.
func stablePackages(t *testing.T, goTool string) []string {
	t.Helper()
	var stable []string
	for _, pkg := range goList(t, goTool, "list", "github.com/xiam/bytescan/...") {
		if !strings.HasPrefix(pkg, expPrefix) && !strings.Contains(pkg+"/", "/internal/") {
			stable = append(stable, pkg)
		}
	}
	return stable
}

// tagSet returns the tags of buildTags whose bit is set in mask, joined with
// commas.
func tagSet(mask int) string {
	var tags []string
	for i, tag := range buildTags {
		if mask&(1<<i) != 0 {
			tags = append(tags, tag)
		}
	}
	return strings.Join(tags, ",")
}

// goList runs the go command with args and returns the lines of its output.
func goList(t *testing.T, goTool string, args ...string) []string {
	t.Helper()
	out, err := exec.Command(goTool, args...).Output()
	var stderr []byte
	if exit, ok := err.(*exec.ExitError); ok {
		stderr = exit.Stderr
	}
	require.NoErrorf(t, err, "go %s: %s", strings.Join(args, " "), stderr)
	return strings.Fields(string(out))
}
