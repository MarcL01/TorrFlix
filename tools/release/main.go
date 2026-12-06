// Command release builds the web UI and cross-compiles CGo-free torrflix binaries.
//
//	go run ./tools/release                 # UI build + all targets into ./dist
//	go run ./tools/release --skip-web      # reuse existing web/dist
//	go run ./tools/release --targets linux/amd64,windows/amd64
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

type target struct{ os, arch, arm string }

func (t target) String() string { return t.os + "/" + t.arch }

var all = []target{
	{"linux", "amd64", ""}, {"linux", "arm64", ""}, {"linux", "arm", "7"},
	{"darwin", "amd64", ""}, {"darwin", "arm64", ""},
	{"windows", "amd64", ""}, {"windows", "arm64", ""},
	{"freebsd", "amd64", ""},
}

func main() {
	targets := flag.String("targets", "", "comma separated os/arch list (default: all 8)")
	skipWeb := flag.Bool("skip-web", false, "do not build the web UI")
	out := flag.String("out", "dist", "output directory")
	flag.Parse()

	list := all
	if *targets != "" {
		list = nil
		for _, s := range strings.Split(*targets, ",") {
			s = strings.TrimSpace(s)
			found := false
			for _, t := range all {
				if t.String() == s {
					list, found = append(list, t), true
				}
			}
			if !found {
				fatal("unknown target %q", s)
			}
		}
	}
	if !*skipWeb {
		// LookPath honours PATHEXT on Windows, so pnpm.exe (standalone) and pnpm.cmd (npm/corepack) both resolve.
		pnpm, err := exec.LookPath("pnpm")
		if err != nil {
			fatal("pnpm not found on PATH (install pnpm or pass --skip-web): %v", err)
		}
		run(nil, pnpm, "-C", "web", "install", "--frozen-lockfile")
		run(nil, pnpm, "-C", "web", "build")
		// vite empties web/dist; keep the placeholder so a clean checkout still embeds.
		if f, err := os.OpenFile(filepath.Join("web", "dist", ".gitkeep"), os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
			f.Close()
		}
	}
	version := "dev"
	if b, err := exec.Command("git", "describe", "--tags", "--always", "--dirty").Output(); err == nil {
		version = strings.TrimSpace(string(b))
	}
	if err := os.MkdirAll(*out, 0o755); err != nil {
		fatal("%v", err)
	}
	var sums []string
	for _, t := range list {
		name := fmt.Sprintf("torrflix_%s_%s", t.os, t.arch)
		if t.arm != "" {
			name = fmt.Sprintf("torrflix_%s_armv%s", t.os, t.arm)
		}
		if t.os == "windows" {
			name += ".exe"
		}
		path := filepath.Join(*out, name)
		env := []string{"CGO_ENABLED=0", "GOOS=" + t.os, "GOARCH=" + t.arch}
		if t.arm != "" {
			env = append(env, "GOARM="+t.arm)
		}
		fmt.Printf("==> %s\n", t)
		run(env, "go", "build", "-trimpath", "-tags", "nosqlite",
			"-ldflags", "-s -w -X main.version="+version, "-o", path, "./cmd/torrflix")
		sum, err := sha256File(path)
		if err != nil {
			fatal("%v", err)
		}
		sums = append(sums, sum+"  "+name)
	}
	if err := os.WriteFile(filepath.Join(*out, "sha256sums.txt"), []byte(strings.Join(sums, "\n")+"\n"), 0o644); err != nil {
		fatal("%v", err)
	}
	fmt.Printf("built %d targets into %s (version %s)\n", len(list), *out, version)
}

func run(env []string, name string, args ...string) {
	cmd := exec.Command(name, args...)
	cmd.Env = append(os.Environ(), env...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		fatal("%s %s: %v", name, strings.Join(args, " "), err)
	}
}

func sha256File(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func fatal(f string, a ...any) {
	fmt.Fprintf(os.Stderr, "release: "+f+"\n", a...)
	os.Exit(1)
}
