package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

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
// Programs named uncaught_* must end with an uncaught error; their output
// includes the error report.
//
// To accept an intentional change, regenerate the .out file and review the diff.
func TestGoldenPrograms(t *testing.T) {
	bin, root := buildInterpreter(t)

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
			// Run by bare name from a scratch directory: error reports then
			// show a stable path, and files the program writes land there.
			dir := t.TempDir()
			src, err := os.ReadFile(program)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, filepath.Base(program)), src, 0o644); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, bin, filepath.Base(program))
			cmd.Dir = dir
			out, err := cmd.CombinedOutput()
			if ctx.Err() != nil {
				t.Fatalf("%s timed out after 30s\n%s", name, out)
			}
			// Only uncaught_* programs may end in an error, so a crash can never
			// be recorded as expected output by accident.
			if uncaught := strings.HasPrefix(name, "uncaught_"); uncaught && err == nil {
				t.Fatalf("%s was expected to end with an uncaught error\n%s", name, out)
			} else if !uncaught && err != nil {
				t.Fatalf("%s exited with %v\n%s", name, err, out)
			}
			got := ansiEscape.ReplaceAllString(string(out), "")
			if got != string(want) {
				t.Errorf("%s output differs\n--- want\n%s--- got\n%s", name, want, got)
			}
		})
	}
}
