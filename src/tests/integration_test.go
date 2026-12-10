package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// findProjectRoot finds the project root by looking for go.mod
func findProjectRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}

	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("go.mod not found")
		}
		dir = parent
	}
}

// buildInterpreter compiles the interpreter into a temporary directory and
// returns the binary's path and the project root.
func buildInterpreter(t *testing.T) (bin, root string) {
	t.Helper()
	root, err := findProjectRoot()
	if err != nil {
		t.Fatalf("find project root: %v", err)
	}
	bin = filepath.Join(t.TempDir(), "carrion")
	build := exec.Command("go", "build", "-o", bin, "./src")
	build.Dir = root
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build interpreter: %v\n%s", err, out)
	}
	return bin, root
}

// exampleSkips are examples a test run must not execute, with the reason.
var exampleSkips = map[string]string{
	"api_request_demo.crl":     "calls the GitHub API over the network",
	"http_server_demo.crl":     "starts a server that runs until killed",
	"http_kv_store_demo.crl":   "starts a server that runs until killed",
	"http_rest_api_demo.crl":   "starts a server that runs until killed",
	"quick_webserver_demo.crl": "starts a server that runs until killed",
	"webserver_demo.crl":       "starts a server that runs until killed",
}

// exampleFailures demonstrate an uncaught error, so they must exit non-zero.
var exampleFailures = map[string]bool{
	"failing_with_call.crl": true,
}

// exampleStdin is the input fed to examples that read from the keyboard.
var exampleStdin = map[string]string{
	"math.crl": "6\n3", // no final newline: the last line still counts
}

// TestExamples runs every example in examples/ and src/examples/ and fails on
// any error, so a language change that breaks an example is caught here
// rather than by a user.
func TestExamples(t *testing.T) {
	bin, root := buildInterpreter(t)

	// Examples write files and use paths like ../../docs, so they run in a
	// copy of the tree that keeps its layout and leaves the real one clean.
	work := t.TempDir()
	for _, dir := range []string{"examples", "src/examples", "docs"} {
		if err := os.CopyFS(filepath.Join(work, dir), os.DirFS(filepath.Join(root, dir))); err != nil {
			t.Fatalf("copy %s: %v", dir, err)
		}
	}
	var files []string
	for _, dir := range []string{"examples", "src/examples"} {
		found, _ := filepath.Glob(filepath.Join(work, dir, "*.crl"))
		files = append(files, found...)
	}
	if len(files) == 0 {
		t.Fatal("no examples found")
	}

	for _, file := range files {
		rel, _ := filepath.Rel(work, file)
		name := filepath.Base(file)
		t.Run(rel, func(t *testing.T) {
			if reason, skip := exampleSkips[name]; skip {
				t.Skip(reason)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, bin, name)
			cmd.Dir = filepath.Dir(file)
			cmd.Stdin = strings.NewReader(exampleStdin[name])
			out, err := cmd.CombinedOutput()
			switch {
			case ctx.Err() != nil:
				t.Fatalf("timed out after 30s\n%s", ansiEscape.ReplaceAllString(string(out), ""))
			case exampleFailures[name] && err == nil:
				t.Errorf("expected an uncaught error, but it exited cleanly")
			case !exampleFailures[name] && err != nil:
				t.Errorf("%v\n%s", err, ansiEscape.ReplaceAllString(string(out), ""))
			}
		})
	}
}

// TestREPLSession drives the interactive prompt through a pipe: errors must
// quote the input that failed, the session must survive them, and exit()
// must end it.
func TestREPLSession(t *testing.T) {
	bin, _ := buildInterpreter(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin)
	cmd.Dir = t.TempDir()
	cmd.Stdin = strings.NewReader("x = [1, 2, 3]\nx[::-1]\n{\"a\": 1}[\"b\"]\nprint(\"still alive\")\nexit()\nprint(\"after exit\")\n")
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatalf("REPL did not exit\n%s", out)
	}
	if err != nil {
		t.Fatalf("REPL exited with %v\n%s", err, out)
	}
	got := ansiEscape.ReplaceAllString(string(out), "")
	for _, want := range []string{"[3, 2, 1]", "KeyError: 'b'", "1 | {\"a\": 1}[\"b\"]", "still alive"} {
		if !strings.Contains(got, want) {
			t.Errorf("output lacks %q\n%s", want, got)
		}
	}
	if strings.Contains(got, "after exit") || strings.Contains(got, "1 | x = [1, 2, 3]") {
		t.Errorf("exit() ignored, or the error quoted the wrong input\n%s", got)
	}
}

// TestSindriAppraisals builds the sindri test runner and runs the Carrion-level
// test suites under tests/, so they fail go test instead of going unrun.
func TestSindriAppraisals(t *testing.T) {
	_, root := buildInterpreter(t)
	sindri := filepath.Join(t.TempDir(), "sindri")
	build := exec.Command("go", "build", "-o", sindri, ".")
	build.Dir = filepath.Join(root, "cmd", "sindri")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build sindri: %v\n%s", err, out)
	}
	work := t.TempDir()
	if err := os.CopyFS(filepath.Join(work, "tests"), os.DirFS(filepath.Join(root, "tests"))); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, sindri, "appraise", "tests")
	cmd.Dir = work
	out, err := cmd.CombinedOutput()
	got := ansiEscape.ReplaceAllString(string(out), "")
	if ctx.Err() != nil || err != nil || strings.Contains(got, "FAILED") || !strings.Contains(got, "Passed:") {
		t.Errorf("sindri appraise failed (%v)\n%s", err, got)
	}
}
