package gen_test

import (
	"log"

	"github.com/xiam/bytescan/exp/matcher"
	"github.com/xiam/bytescan/exp/matcher/gen"
	"github.com/xiam/bytescan/rules/core"
)

// The package lexer defines the rules of its scanner, and commits their
// generated matcher. Its source names the rule set and the program that
// writes the matcher:
//
//	//go:generate go run ./internal/genmatchers
//
//	// MatcherSets returns the rule sets that have generated matchers.
//	func MatcherSets() []matcher.Set {
//		return []matcher.Set{{Name: "words", Rules: wordRules()}}
//	}
//
// The program, lexer/internal/genmatchers/main.go, runs the rules of the
// package and writes lexer/matchers_gen.go and lexer/matchers_gen_test.go.
// go generate runs it in the directory of the package lexer. This example is
// that program, with the rules in place of the call of lexer.MatcherSets.
func ExampleFile() {
	f := gen.File{
		Package:  "lexer",
		Path:     "matchers_gen.go",
		Command:  "go generate ./lexer",
		SetsFunc: "MatcherSets",
		Sets: []matcher.Set{{
			Name: "words",
			Rules: []matcher.Rule{
				{Type: "WORD", Rule: core.RuneRun(core.ASCIILetter)},
				{Type: "SPACE", Rule: core.RuneRun(core.ASCIISpace)},
			},
		}},
	}
	if err := f.Write(); err != nil {
		log.Fatal(err)
	}
}
