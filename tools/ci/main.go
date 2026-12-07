// Command ci is TorrFlix's task runner. GitHub Actions runs exactly these
// commands, so a green local run means a green CI run.
//
//	go run ./tools/ci check                 # everything CI checks: Go, web, generated code, cross-compiles
//	go run ./tools/ci test                  # Go tests only (the macOS/Windows CI jobs)
//	go run ./tools/ci build                 # release binaries + sha256sums.txt into ./dist
//	go run ./tools/ci release minor         # tag the next version on main and push it (CI publishes)
//	go run ./tools/ci publish --tag v1.2.3  # create the GitHub Release from ./dist (CI only)
//	go run ./tools/ci repo                  # show GitHub protections; add --apply to set them
//
// Run any command with -h for its flags.
package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type command struct {
	name, summary string
	run           func(args []string) error
}

var commands = []command{
	{"check", "run every CI check (Go fmt/vet/tests, generated code, web lint/build, cross-compile)", cmdCheck},
	{"test", "run the Go tests", cmdTest},
	{"build", "build release binaries and checksums into ./dist", cmdBuild},
	{"release", "tag the next version (patch|minor|major|vX.Y.Z) on main and push it", cmdRelease},
	{"publish", "create the GitHub Release for a tag from ./dist (used by the release workflow)", cmdPublish},
	{"repo", "show or --apply the GitHub branch/tag rulesets and Actions hardening", cmdRepo},
}

func main() {
	if len(os.Args) < 2 || os.Args[1] == "-h" || os.Args[1] == "--help" || os.Args[1] == "help" {
		usage()
		return
	}
	if err := chdirRoot(); err != nil {
		fatal(err)
	}
	for _, c := range commands {
		if c.name == os.Args[1] {
			start := time.Now()
			if err := c.run(os.Args[2:]); err != nil {
				fatal(err)
			}
			fmt.Printf("\n%s ok (%s)\n", c.name, time.Since(start).Round(time.Second))
			return
		}
	}
	fmt.Fprintf(os.Stderr, "unknown command %q\n\n", os.Args[1])
	usage()
	os.Exit(2)
}

func usage() {
	fmt.Println("usage: go run ./tools/ci <command> [flags]\n\ncommands:")
	for _, c := range commands {
		fmt.Printf("  %-8s %s\n", c.name, c.summary)
	}
}

func fatal(err error) {
	fmt.Fprintf(os.Stderr, "\nci: %v\n", err)
	os.Exit(1)
}

// chdirRoot moves to the repository root (the directory holding go.mod) so
// commands work from any subdirectory.
func chdirRoot() error {
	dir, err := os.Getwd()
	if err != nil {
		return err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return os.Chdir(dir)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return fmt.Errorf("go.mod not found; run from inside the repository")
		}
		dir = parent
	}
}

// step prints a section header, so CI logs and local runs read the same.
func step(format string, a ...any) {
	fmt.Printf("\n==> %s\n", fmt.Sprintf(format, a...))
}

// run executes a command with inherited stdio.
func run(env []string, name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Env = append(os.Environ(), env...)
	cmd.Stdout, cmd.Stderr, cmd.Stdin = os.Stdout, os.Stderr, os.Stdin
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
	}
	return nil
}

// output executes a command and returns its trimmed stdout.
func output(name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	b, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(string(b)), nil
}

// pnpm resolves pnpm however it is installed (pnpm.exe, pnpm.cmd, or a shim).
func pnpm() (string, error) {
	p, err := exec.LookPath("pnpm")
	if err != nil {
		return "", fmt.Errorf("pnpm not found on PATH (install it, or pass --skip-web): %w", err)
	}
	return p, nil
}
