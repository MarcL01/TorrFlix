package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func cmdPublish(args []string) error {
	fs := flag.NewFlagSet("publish", flag.ExitOnError)
	tag := fs.String("tag", os.Getenv("GITHUB_REF_NAME"), "tag to publish (defaults to $GITHUB_REF_NAME in Actions)")
	dir := fs.String("dist", "dist", "directory holding the built binaries")
	dryRun := fs.Bool("dry-run", false, "print the release instead of creating it")
	_ = fs.Parse(args)

	v, ok := parseSemver(*tag)
	if !ok {
		return fmt.Errorf("--tag must look like v1.2.3 or v1.2.3-rc.1, got %q", *tag)
	}

	step("Tag %s is on main", *tag)
	// Only admins can create v* tags (tag ruleset), but double-check it points into main's history.
	if err := run(nil, "git", "fetch", "--quiet", "origin", "main"); err != nil {
		return err
	}
	if err := run(nil, "git", "merge-base", "--is-ancestor", *tag+"^{commit}", "origin/main"); err != nil {
		return fmt.Errorf("refusing to publish: %s is not on main", *tag)
	}

	step("Release assets")
	assets := []string{filepath.Join(*dir, "sha256sums.txt")}
	for _, t := range targets {
		assets = append(assets, filepath.Join(*dir, t.binary()))
	}
	for _, a := range assets {
		st, err := os.Stat(a)
		if err != nil {
			return fmt.Errorf("missing %s (run: go run ./tools/ci build --version %s)", a, *tag)
		}
		fmt.Printf("    %-34s %6.1f MB\n", filepath.Base(a), float64(st.Size())/1e6)
	}

	repo := os.Getenv("GITHUB_REPOSITORY")
	if repo == "" {
		var err error
		if repo, err = repoSlug(); err != nil {
			return err
		}
	}
	notes := releaseNotes(repo, *tag)
	ghArgs := []string{"release", "create", *tag, "--repo", repo, "--verify-tag",
		"--title", "TorrFlix " + *tag, "--notes", notes, "--generate-notes"}
	if v.pre != "" {
		ghArgs = append(ghArgs, "--prerelease")
	}
	ghArgs = append(ghArgs, assets...)

	if *dryRun {
		fmt.Printf("\ndry run: gh %s\n\n%s\n", strings.Join(ghArgs[:6], " "), notes)
		return nil
	}
	step("Create GitHub Release %s", *tag)
	return run(nil, "gh", ghArgs...)
}

func releaseNotes(repo, tag string) string {
	dl := "https://github.com/" + repo + "/releases/download/" + tag
	var b strings.Builder
	b.WriteString("## Install\n\nDownload the single binary for your platform, make it executable and run it:\n\n")
	b.WriteString("| Platform | Binary |\n| --- | --- |\n")
	names := map[string]string{
		"linux/amd64": "Linux x86-64", "linux/arm64": "Linux ARM64",
		"windows/amd64": "Windows x86-64", "windows/arm64": "Windows ARM64",
		"darwin/amd64": "macOS Intel", "darwin/arm64": "macOS Apple Silicon",
	}
	for _, t := range targets {
		fmt.Fprintf(&b, "| %s | [`%s`](%s/%s) |\n", names[t.String()], t.binary(), dl, t.binary())
	}
	b.WriteString("\n```sh\n")
	fmt.Fprintf(&b, "curl -fLo torrflix %s/torrflix_linux_amd64 && chmod +x torrflix && ./torrflix\n", dl)
	b.WriteString("```\n\n## Verify\n\n")
	b.WriteString("Every binary has a SHA-256 in `sha256sums.txt` and a signed build-provenance attestation:\n\n")
	fmt.Fprintf(&b, "```sh\nsha256sum --ignore-missing -c sha256sums.txt\ngh attestation verify torrflix_linux_amd64 --repo %s\n```\n", repo)
	return b.String()
}
