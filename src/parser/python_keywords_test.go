package parser

import (
	"strings"
	"testing"

	"github.com/javanhut/TheCarrionLanguage/src/lexer"
)

func TestPythonKeywordsGetOneHint(t *testing.T) {
	cases := map[string]string{
		"def f():\n    return 1\n":               "'def' is Python; Carrion writes: spell",
		"for i in x:\n    break\n":               "'break' is Python; Carrion writes: stop",
		"try:\n    x = 1\n":                      "'try' is Python; Carrion writes: attempt",
		"f = lambda x: x\n":                      "'lambda' is Python; Carrion writes: spell (args)",
		"if a:\n    x = 1\nelif b:\n    x = 2\n": "'elif' is Python; Carrion writes: otherwise",
	}
	for src, want := range cases {
		p := New(lexer.New(src))
		p.ParseProgram()
		errs := p.Errors()
		if len(errs) != 1 || !strings.Contains(errs[0], want) {
			t.Errorf("%q: want exactly one error containing %q, got %q", src, want, errs)
		}
	}
}

func TestPythonKeywordNamesStayUsableAsVariables(t *testing.T) {
	for _, src := range []string{
		"pass = 1\n", "break = [1]\nbreak[0] += 1\n", "lambda = {}\n", "x = pass + 1\n",
		"print(assert, with)\n", "class.x = 1\n", "y = -pass\n", "pass - 1\n",
	} {
		p := New(lexer.New(src))
		p.ParseProgram()
		if errs := p.Errors(); len(errs) != 0 {
			t.Errorf("%q: want no errors, got %q", src, errs)
		}
	}
}
