package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	// The test runs a freshly built binary, which Go's test cache cannot see.
	// Importing the interpreter ties the cached result to its source, so a
	// change to the lexer, parser, evaluator or stdlib reruns this test.
	_ "github.com/javanhut/TheCarrionLanguage/src/repl"
	_ "github.com/javanhut/TheCarrionLanguage/src/update"
)

var ansiEscape = regexp.MustCompile(`\x1b\[[0-9;]*m`)

// TestGoldenPrograms runs every golden/*.crl program and compares its complete
// output with the matching .out file. Each program pins down language
// semantics (arithmetic, scoping, calls, errors...), so a behavior change
// shows up as a diff rather than passing silently.
//
// To accept an intentional change, regenerate the .out file and review the diff.
func TestGoldenPrograms(t *testing.T) {
	root, err := findProjectRoot()
	if err != nil {
		t.Fatalf("find project root: %v", err)
	}

	bin := filepath.Join(t.TempDir(), "carrion")
	build := exec.Command("go", "build", "-o", bin, "./src")
	build.Dir = root
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build interpreter: %v\n%s", err, out)
	}

	programs, err := filepath.Glob(filepath.Join(root, "src", "tests", "golden", "*.crl"))
	if err != nil || len(programs) == 0 {
		t.Fatalf("no golden programs found (err=%v)", err)
	}

	for _, program := range programs {
		name := strings.TrimSuffix(filepath.Base(program), ".crl")
		t.Run(name, func(t *testing.T) {
			want, err := os.ReadFile(strings.TrimSuffix(program, ".crl") + ".out")
			if err != nil {
				t.Fatalf("missing expected output: %v", err)
			}
			cmd := exec.Command(bin, program)
			cmd.Dir = t.TempDir() // programs that write files write them here
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("%s exited with %v\n%s", name, err, out)
			}
			got := ansiEscape.ReplaceAllString(string(out), "")
			if got != string(want) {
				t.Errorf("%s output differs\n--- want\n%s--- got\n%s", name, want, got)
			}
		})
	}
}
