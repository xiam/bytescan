// Package markupset holds the rules and the driver of the three scanners of
// the case markup of package internal/bench: the inline, tag and attribute
// value scanners of the Markdown region lexer of #188, copied.
//
// They live apart from internal/bench because that package registers the
// generated matchers of these scanners when the program starts. This package
// registers none. So the test binary of this package is a program with no
// generated code, and its case coldempty measures the cold build of these
// scanners there (markupset_test.go).
package markupset

import (
	"github.com/xiam/bytescan"
	"github.com/xiam/bytescan/cursor"
	"github.com/xiam/bytescan/modes"
	"github.com/xiam/bytescan/rules/core"
)

// Rule is one rule of a scanner, in the order of registration.
type Rule struct {
	Type bytescan.TokenType
	Rule bytescan.Rule
}

// The token types of the three scanners.
const (
	NL      bytescan.TokenType = "NL"
	SP      bytescan.TokenType = "SP"
	Other   bytescan.TokenType = "OTHER"
	Ticks   bytescan.TokenType = "TICKS"
	Escape  bytescan.TokenType = "ESCAPE"
	Comment bytescan.TokenType = "COMMENT"
	PI      bytescan.TokenType = "PI"
	CDATA   bytescan.TokenType = "CDATA"
	Decl    bytescan.TokenType = "DECL"
	Tag     bytescan.TokenType = "TAG"
	Image   bytescan.TokenType = "IMAGE"
	LBrack  bytescan.TokenType = "LBRACK"
	LinkMid bytescan.TokenType = "LINKMID"
	RBrack  bytescan.TokenType = "RBRACK"
	Text    bytescan.TokenType = "TEXT"
	Name    bytescan.TokenType = "NAME"
	Eq      bytescan.TokenType = "EQ"
	GT      bytescan.TokenType = "GT"
	SlashGT bytescan.TokenType = "SLASHGT"
	DQ      bytescan.TokenType = "DQ"
	SQ      bytescan.TokenType = "SQ"
	Unq     bytescan.TokenType = "UNQUOTED"
)

// Scanners returns new rule values of the three scanners, in the order of
// registration: inline, tag and value. They are inlineRules, tagRules and
// valueRules of the region lexer's rules.go, copied.
func Scanners() (inline, tag, value []Rule) {
	blank := core.RuneSet(" \t")
	tagBlank := core.RuneRun(core.RuneSet(" \t\v\f"))
	nl := core.Choice(core.Literal("\r\n"), core.Literal("\n"), core.Literal("\r"))
	other := core.Rune(core.AnyRune)
	escapable := core.RuneSet("!\"#$%&'()*+,-./:;=>?@[\\]^_`{|}~")
	nameStart := core.ASCIILetter.Or(core.RuneSet("_:"))
	nameRest := core.ASCIILetter.Or(core.ASCIIDigit).Or(core.RuneSet("_.:-"))
	tagRest := core.ASCIILetter.Or(core.ASCIIDigit).Or(core.RuneSet("-"))

	inline = []Rule{
		{NL, nl},
		{SP, core.RuneRun(blank)},
		{Ticks, core.RuneRun(core.RuneSet("`"))},
		{Escape, core.Sequence(core.Literal("\\"), core.Rune(escapable))},
		{Comment, core.Literal("<!--")},
		{PI, core.Literal("<?")},
		{CDATA, core.Literal("<![CDATA[")},
		{Decl, core.Sequence(core.Literal("<!"), core.Rune(core.ASCIILetter))},
		{Tag, core.Sequence(core.Literal("<"), core.Optional(core.Literal("/")),
			core.Rune(core.ASCIILetter), core.Optional(core.RuneRun(tagRest)))},
		{Image, core.Literal("![")},
		{LBrack, core.Literal("[")},
		{LinkMid, core.Literal("](")},
		{RBrack, core.Literal("]")},
		{Text, core.RuneRun(core.RuneSet(" \t\r\n`\\<[]!").Not())},
		{Other, other},
	}
	tag = []Rule{
		{NL, nl},
		{SP, tagBlank},
		{Name, core.Sequence(core.Rune(nameStart), core.Optional(core.RuneRun(nameRest)))},
		{Eq, core.Literal("=")},
		{GT, core.Literal(">")},
		{SlashGT, core.Literal("/>")},
		{Other, other},
	}
	value = []Rule{
		{NL, nl},
		{SP, tagBlank},
		{DQ, core.Sequence(core.Literal(`"`), core.Optional(core.RuneRun(core.RuneSet(`"`).Not())), core.Literal(`"`))},
		{SQ, core.Sequence(core.Literal(`'`), core.Optional(core.RuneRun(core.RuneSet(`'`).Not())), core.Literal(`'`))},
		{Unq, core.RuneRun(core.RuneSet(" \t\v\f\r\n\"'=<>`").Not())},
		{Other, other},
	}
	return inline, tag, value
}

// Driver builds the three scanners of the rules inline, tag and value on cur,
// and a driver over them that starts with the inline scanner. The switch
// follows a tag: a TAG token of the inline scanner starts the tag scanner; EQ
// in a tag reads one token with the value scanner; the end of the tag, a line
// ending or an unexpected byte goes back to the inline scanner.
func Driver(cur *cursor.Reader, inlineRules, tagRules, valueRules []Rule) (bytescan.Source, []*bytescan.Scanner) {
	inline := newScanner(cur, inlineRules)
	tag := newScanner(cur, tagRules)
	value := newScanner(cur, valueRules)
	d := modes.New(cur, inline, modes.WithSwitch(func(active *bytescan.Scanner, tok *bytescan.Token) *bytescan.Scanner {
		switch active {
		case inline:
			if tok.Type() == Tag {
				return tag
			}
		case tag:
			switch tok.Type() {
			case Eq:
				return value
			case GT, SlashGT, NL, Other:
				return inline
			}
		case value:
			if tok.Type() == NL {
				return inline
			}
			return tag
		}
		return nil
	}))
	return d, []*bytescan.Scanner{inline, tag, value}
}

func newScanner(cur *cursor.Reader, rules []Rule) *bytescan.Scanner {
	sc := bytescan.NewWithCursor(cur)
	for _, r := range rules {
		sc.MustAddRule(r.Type, r.Rule)
	}
	return sc
}

// ColdInput returns the input of the cold cases of these scanners: one line of
// 64 bytes with a tag and its attributes, so that the tag and the value
// scanners read too.
func ColdInput() []byte {
	return []byte("Go <a href=\"/x\" id=y>see</a> `code` [t](/u) \\* ![i](p.png) okay\n")
}
