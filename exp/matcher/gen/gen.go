// Package gen writes the generated matchers of the rule sets of a package as
// Go source, which the package commits (docs/specs/production-mode.md,
// "Generated code and the fingerprint", "The proof of equal tokens").
//
// A package that defines its rules with package rules/core names its rule sets
// (matcher.Set) and runs a small program with go generate. The program fills a
// File with those rule sets and calls Write. Write writes one file that
// registers the matcher of each rule set with matcher.Register, and a test
// beside it that checks the file against the rules of the package. A scanner
// of those rules on a byte cursor then uses the matcher, and gives the tokens
// of the VM.
//
// Only the program that go generate runs imports this package. The package
// that commits the generated file imports package exp/matcher, which is
// optional and experimental: see its comment.
package gen

import (
	"errors"
	"fmt"
	"go/format"
	"go/token"
	"os"
	"strconv"
	"strings"

	"github.com/xiam/bytescan/exp/matcher"
	"github.com/xiam/bytescan/internal/tables"
)

// A File is the generated file of a package: the matchers of its named
// rule sets.
type File struct {
	// Package is the name of the package of the file.
	Package string

	// Path is the path of the file. It ends in ".go", and not in "_test.go".
	// Write puts the test of the file beside it, with "_test.go" in place of
	// ".go".
	Path string

	// Command is the command that writes the file again, such as "go
	// generate ./lexer". The header of the file gives it, and the test of the
	// file names it when the file is stale.
	Command string

	// SetsFunc is the name of a function of the package that returns Sets,
	// with the type func() []matcher.Set. The test of the file calls it to
	// build each matcher again from the rules.
	SetsFunc string

	// Sets are the rule sets of the file, in the order of the file.
	Sets []matcher.Set
}

// Write writes the file f.Path and its test. The file holds, for each rule set
// of f.Sets, its fingerprint and the encoded tables of its combined automaton
// (matcher.Set.Encode), and registers them with matcher.Register from an init
// function. Its header says what the tables are and how to write them again.
// The test checks three things for each rule set:
//
//   - the rules of the package give the fingerprint and the tables of the
//     file, byte for byte;
//   - a scanner of the rules on a byte cursor uses the matcher;
//   - the matcher gives the tokens of the VM, on inputs that reach every state
//     of the automaton and leave it on every byte class.
//
// The output depends only on f, and gofmt leaves it as it is. Write writes
// nothing when f is not valid or when the generator does not cover a rule set.
func (f File) Write() error {
	code, test, err := f.generate()
	if err != nil {
		return err
	}
	if err := os.WriteFile(f.Path, code, 0o644); err != nil {
		return fmt.Errorf("gen: %w", err)
	}
	if err := os.WriteFile(f.testPath(), test, 0o644); err != nil {
		return fmt.Errorf("gen: %w", err)
	}
	return nil
}

// testPath returns the path of the test of the file.
func (f File) testPath() string {
	return strings.TrimSuffix(f.Path, ".go") + "_test.go"
}

// emittedSet is one rule set of a generated file, with what the file holds
// for it, and its tables decoded.
type emittedSet struct {
	matcher.Set
	fingerprint string
	encoded     string
	version     uint64
	tables      *tables.Tables
}

// generate returns the source of the file and of its test, formatted as gofmt
// formats them.
func (f File) generate() (code, test []byte, err error) {
	if err := f.check(); err != nil {
		return nil, nil, err
	}

	sets := make([]emittedSet, len(f.Sets))
	for i, s := range f.Sets {
		fingerprint, encoded, err := s.Encode()
		if err != nil {
			return nil, nil, err
		}

		// The header gives the format version and the sizes of the tables,
		// and the test walks them, so they are read back here.
		version, _ := tables.Version(encoded)
		t, err := tables.Decode(encoded, version)
		if err != nil {
			return nil, nil, fmt.Errorf("gen: rule set %q: %w", s.Name, err)
		}

		sets[i] = emittedSet{
			Set:         s,
			fingerprint: fingerprint,
			encoded:     encoded,
			version:     version,
			tables:      t,
		}
	}

	code, err = format.Source(f.code(sets))
	if err != nil {
		return nil, nil, fmt.Errorf("gen: the generated file does not parse: %w", err)
	}
	test, err = format.Source(f.test(sets))
	if err != nil {
		return nil, nil, fmt.Errorf("gen: the generated test does not parse: %w", err)
	}
	return code, test, nil
}

// check returns an error when a field of f cannot be written into the file.
func (f File) check() error {
	switch {
	case !token.IsIdentifier(f.Package):
		return fmt.Errorf("gen: the package name %q is not a Go identifier", f.Package)
	case !strings.HasSuffix(f.Path, ".go") || strings.HasSuffix(f.Path, "_test.go"):
		return fmt.Errorf("gen: the path %q does not end in .go, or ends in _test.go", f.Path)
	case f.Command == "" || !printable(f.Command):
		return fmt.Errorf("gen: the command %q is empty or has a character that is not printable", f.Command)
	case !token.IsIdentifier(f.SetsFunc):
		return fmt.Errorf("gen: the function name %q is not a Go identifier", f.SetsFunc)
	case len(f.Sets) == 0:
		return errors.New("gen: the file has no rule set")
	}

	seen := map[string]bool{}
	for _, s := range f.Sets {
		switch {
		case s.Name == "" || !printable(s.Name):
			return fmt.Errorf("gen: the rule set name %q is empty or has a character that is not printable", s.Name)
		case seen[s.Name]:
			return fmt.Errorf("gen: two rule sets are named %q", s.Name)
		}
		seen[s.Name] = true
	}
	return nil
}

// printable reports whether s has only printable runes, so that a comment can
// hold it on one line.
func printable(s string) bool {
	for _, r := range s {
		if !strconv.IsPrint(r) {
			return false
		}
	}
	return true
}
