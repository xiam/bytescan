// Command markupmatchers writes the generated matchers of the three scanners of
// the case markup of package bench, and their test: matchers_gen.go and
// matchers_gen_test.go. go generate runs it in the directory of the package:
//
//	go generate ./internal/bench
package main

import (
	"log"

	"github.com/xiam/bytescan/exp/matcher/gen"
	"github.com/xiam/bytescan/internal/bench"
)

func main() {
	f := gen.File{
		Package:  "bench",
		Path:     "matchers_gen.go",
		Command:  "go generate ./internal/bench",
		SetsFunc: "MarkupMatcherSets",
		Sets:     bench.MarkupMatcherSets(),
	}
	if err := f.Write(); err != nil {
		log.Fatal(err)
	}
}
