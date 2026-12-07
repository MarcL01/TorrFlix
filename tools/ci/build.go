package main

import (
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

type target struct{ os, arch string }

func (t target) String() string { return t.os + "/" + t.arch }

func (t target) env() []string {
	return []string{"CGO_ENABLED=0", "GOOS=" + t.os, "GOARCH=" + t.arch}
}

// assetOS is the OS as people know it, for file names: Go calls macOS "darwin".
var assetOS = map[string]string{"darwin": "macos"}

// binary is the release asset name. It carries no version, so
// https://github.com/<repo>/releases/latest/download/<binary> is a stable link.
func (t target) binary() string {
	osName := t.os
	if n, ok := assetOS[t.os]; ok {
		osName = n
	}
	name := "torrflix_" + osName + "_" + t.arch
	if t.os == "windows" {
		name += ".exe"
	}
	return name
}

// packs reports whether the binary is UPX-compressed (--upx). Linux only:
// UPX refuses macOS (packed binaries break code signing), and packed Windows
// executables are often flagged by antivirus.
func (t target) packs() bool { return t.os == "linux" }

// targets are the published platforms.
var targets = []target{
	{"linux", "amd64"}, {"linux", "arm64"},
	{"windows", "amd64"}, {"windows", "arm64"},
	{"darwin", "amd64"}, {"darwin", "arm64"},
}

func cmdBuild(args []string) error {
	fs := flag.NewFlagSet("build", flag.ExitOnError)
	version := fs.String("version", "", "version stamped into the binary (default: git describe)")
	only := fs.String("targets", "", "comma-separated os/arch subset, e.g. linux/amd64,darwin/arm64")
	out := fs.String("out", "dist", "output directory (emptied first)")
	skipWeb := fs.Bool("skip-web", false, "reuse the existing web/dist instead of rebuilding the UI")
	upx := fs.String("upx", "", "UPX executable: compress the Linux binaries with it (--best --lzma)")
	_ = fs.Parse(args)

	list, err := pickTargets(*only)
	if err != nil {
		return err
	}
	if *version == "" {
		*version = describe()
	}
	if !*skipWeb {
		if err := buildWeb(false); err != nil {
			return err
		}
	} else if _, err := os.Stat("web/dist/index.html"); err != nil {
		return fmt.Errorf("--skip-web needs an existing UI build in web/dist (run without --skip-web once)")
	}

	if err := os.RemoveAll(*out); err != nil {
		return err
	}
	if err := os.MkdirAll(*out, 0o755); err != nil {
		return err
	}
	var sums []string
	for _, t := range list {
		step("Build %s", t)
		path := filepath.Join(*out, t.binary())
		if err := run(t.env(), "go", "build", "-trimpath", "-tags", goTags,
			"-ldflags", "-s -w -X main.version="+*version, "-o", path, "./cmd/torrflix"); err != nil {
			return err
		}
		if *upx != "" && t.packs() {
			if err := pack(*upx, path, t, *version); err != nil {
				return err
			}
		}
		sum, err := sha256File(path)
		if err != nil {
			return err
		}
		sums = append(sums, sum+"  "+t.binary())
	}
	if err := os.WriteFile(filepath.Join(*out, "sha256sums.txt"), []byte(strings.Join(sums, "\n")+"\n"), 0o644); err != nil {
		return err
	}
	fmt.Printf("\nbuilt %d binaries into %s/ (version %s)\n", len(list), *out, *version)
	return nil
}

// pack compresses a binary with UPX, checks the result unpacks, and, when it
// runs on this machine, that it still starts and reports its version.
func pack(upx, path string, t target, version string) error {
	before, err := os.Stat(path)
	if err != nil {
		return err
	}
	if err := run(nil, upx, "-q", "--best", "--lzma", path); err != nil {
		return fmt.Errorf("upx %s: %w", path, err)
	}
	if err := run(nil, upx, "-q", "-t", path); err != nil {
		return fmt.Errorf("upx -t %s: %w", path, err)
	}
	after, err := os.Stat(path)
	if err != nil {
		return err
	}
	fmt.Printf("    packed %s: %.1f MB -> %.1f MB\n", filepath.Base(path), float64(before.Size())/1e6, float64(after.Size())/1e6)
	if t.os == runtime.GOOS && t.arch == runtime.GOARCH {
		got, err := output(path, "version")
		if err != nil {
			return fmt.Errorf("packed %s doesn't run: %w", path, err)
		}
		if strings.TrimSpace(got) != version {
			return fmt.Errorf("packed %s reports version %q, want %q", path, got, version)
		}
		fmt.Printf("    packed %s runs (version %s)\n", filepath.Base(path), version)
	}
	return nil
}

func pickTargets(only string) ([]target, error) {
	if only == "" {
		return targets, nil
	}
	var list []target
	for _, s := range strings.Split(only, ",") {
		s = strings.TrimSpace(s)
		found := false
		for _, t := range targets {
			if t.String() == s {
				list, found = append(list, t), true
			}
		}
		if !found {
			return nil, fmt.Errorf("unknown target %q (known: %v)", s, targets)
		}
	}
	return list, nil
}

// describe returns `git describe` (e.g. v1.2.0-3-gabc1234-dirty), or "dev" outside git.
func describe() string {
	v, err := output("git", "describe", "--tags", "--always", "--dirty")
	if err != nil || v == "" {
		return "dev"
	}
	return v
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
