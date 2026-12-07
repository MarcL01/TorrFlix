package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
)

// requiredChecks are the CI job names that must pass on main before tagging.
// They are also the required status checks in the branch ruleset (see repo.go).
var requiredChecks = []string{"check", "test (windows-latest)"}

// optionalChecks are reported but not waited for. macOS is here while GitHub's
// macOS runners can't be had (jobs sit queued or get cancelled); move it back to
// requiredChecks, drop continue-on-error in ci.yml and run `repo --apply` when
// they recover.
var optionalChecks = []string{"test (macos-latest)"}

var semverRe = regexp.MustCompile(`^v(\d+)\.(\d+)\.(\d+)(-[0-9A-Za-z.-]+)?$`)

type semver struct {
	major, minor, patch int
	pre                 string
}

func parseSemver(s string) (semver, bool) {
	m := semverRe.FindStringSubmatch(s)
	if m == nil {
		return semver{}, false
	}
	a, _ := strconv.Atoi(m[1])
	b, _ := strconv.Atoi(m[2])
	c, _ := strconv.Atoi(m[3])
	return semver{a, b, c, strings.TrimPrefix(m[4], "-")}, true
}

func (v semver) String() string {
	s := fmt.Sprintf("v%d.%d.%d", v.major, v.minor, v.patch)
	if v.pre != "" {
		s += "-" + v.pre
	}
	return s
}

// next computes the version after cur for patch|minor|major, or validates an explicit vX.Y.Z[-pre].
func next(cur semver, bump string) (semver, error) {
	switch bump {
	case "patch":
		if cur.pre != "" { // v1.2.3-rc.1 -> v1.2.3
			return semver{cur.major, cur.minor, cur.patch, ""}, nil
		}
		return semver{cur.major, cur.minor, cur.patch + 1, ""}, nil
	case "minor":
		return semver{cur.major, cur.minor + 1, 0, ""}, nil
	case "major":
		return semver{cur.major + 1, 0, 0, ""}, nil
	}
	v, ok := parseSemver(bump)
	if !ok {
		return semver{}, fmt.Errorf("want patch, minor, major or an explicit version like v1.4.0 / v1.4.0-rc.1, got %q", bump)
	}
	return v, nil
}

func cmdRelease(args []string) error {
	fs := flag.NewFlagSet("release", flag.ExitOnError)
	dryRun := fs.Bool("dry-run", false, "show what would be tagged without tagging or pushing")
	yes := fs.Bool("yes", false, "don't ask for confirmation")
	skipCI := fs.Bool("skip-ci-check", false, "tag even if CI hasn't passed on this commit (not recommended)")
	fs.Usage = func() {
		fmt.Println("usage: go run ./tools/ci release [--dry-run] [--yes] <patch|minor|major|vX.Y.Z[-pre]>")
		fs.PrintDefaults()
	}
	// Allow flags after the positional argument too: `release minor --dry-run`.
	var bump string
	var rest []string
	for _, a := range args {
		if !strings.HasPrefix(a, "-") && bump == "" {
			bump = a
		} else {
			rest = append(rest, a)
		}
	}
	_ = fs.Parse(rest)
	if bump == "" {
		fs.Usage()
		return fmt.Errorf("missing version bump")
	}

	step("Repository state")
	if dirty, err := output("git", "status", "--porcelain"); err != nil {
		return err
	} else if dirty != "" && !*dryRun {
		return fmt.Errorf("working tree has uncommitted changes:\n%s", dirty)
	}
	if branch, err := output("git", "rev-parse", "--abbrev-ref", "HEAD"); err != nil {
		return err
	} else if branch != "main" {
		return fmt.Errorf("releases are cut from main; you are on %q (git switch main)", branch)
	}
	if err := run(nil, "git", "fetch", "--quiet", "--tags", "origin", "main"); err != nil {
		return err
	}
	head, err := output("git", "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	remote, err := output("git", "rev-parse", "origin/main")
	if err != nil {
		return err
	}
	if head != remote {
		return fmt.Errorf("local main (%s) differs from origin/main (%s); pull or push first", short(head), short(remote))
	}
	fmt.Printf("    on main at %s, in sync with origin\n", short(head))

	cur, curName := latestTag()
	want, err := next(cur, bump)
	if err != nil {
		return err
	}
	if exists, _ := output("git", "tag", "--list", want.String()); exists != "" {
		return fmt.Errorf("tag %s already exists", want)
	}
	if curName != "" && !greater(want, cur) {
		return fmt.Errorf("%s is not newer than the latest release %s", want, curName)
	}
	from := curName
	if from == "" {
		from = "(none)"
	}
	fmt.Printf("    latest release: %s -> next: %s\n", from, want)

	if !*skipCI {
		step("CI status for %s", short(head))
		if err := ciPassed(head); err != nil {
			return err
		}
	}

	if *dryRun {
		fmt.Printf("\ndry run: would tag %s at %s and push it, which starts the Release workflow\n", want, short(head))
		return nil
	}
	if !*yes && !confirm(fmt.Sprintf("Tag %s at %s and push it? This publishes a public release.", want, short(head))) {
		return fmt.Errorf("aborted")
	}

	step("Tag and push %s", want)
	if err := run(nil, "git", "tag", "--annotate", want.String(), "--message", "TorrFlix "+want.String()); err != nil {
		return err
	}
	if err := run(nil, "git", "push", "origin", want.String()); err != nil {
		return fmt.Errorf("%w\n(the local tag exists; delete it with `git tag -d %s` before retrying)", err, want)
	}
	if repo, err := repoSlug(); err == nil {
		fmt.Printf("\nRelease workflow: https://github.com/%s/actions/workflows/release.yml\n", repo)
		fmt.Printf("Release page (when done): https://github.com/%s/releases/tag/%s\n", repo, want)
	}
	return nil
}

// latestTag returns the highest vX.Y.Z[-pre] tag, or v0.0.0 when there is none.
func latestTag() (semver, string) {
	out, _ := output("git", "tag", "--list", "v*")
	var best semver
	name := ""
	for _, t := range strings.Fields(out) {
		v, ok := parseSemver(t)
		if ok && (name == "" || greater(v, best)) {
			best, name = v, t
		}
	}
	return best, name
}

// greater compares semver precedence (a pre-release sorts before its release).
func greater(a, b semver) bool {
	if a.major != b.major {
		return a.major > b.major
	}
	if a.minor != b.minor {
		return a.minor > b.minor
	}
	if a.patch != b.patch {
		return a.patch > b.patch
	}
	switch {
	case a.pre == b.pre:
		return false
	case a.pre == "":
		return true
	case b.pre == "":
		return false
	}
	return a.pre > b.pre
}

// ciPassed checks, via the GitHub API, that every required check succeeded on sha.
func ciPassed(sha string) error {
	repo, err := repoSlug()
	if err != nil {
		return fmt.Errorf("can't verify CI (%w); install and sign in to the GitHub CLI, or pass --skip-ci-check", err)
	}
	raw, err := output("gh", "api", fmt.Sprintf("repos/%s/commits/%s/check-runs?per_page=100", repo, sha))
	if err != nil {
		return err
	}
	var res struct {
		CheckRuns []struct {
			Name       string `json:"name"`
			Status     string `json:"status"`
			Conclusion string `json:"conclusion"`
		} `json:"check_runs"`
	}
	if err := json.Unmarshal([]byte(raw), &res); err != nil {
		return err
	}
	stateOf := func(name string) string {
		state := "missing"
		for _, r := range res.CheckRuns {
			if r.Name == name {
				state = r.Conclusion
				if r.Status != "completed" {
					state = r.Status
				}
				if state == "success" {
					break
				}
			}
		}
		return state
	}
	var problems []string
	for _, want := range requiredChecks {
		state := stateOf(want)
		fmt.Printf("    %-24s %s\n", want, state)
		if state != "success" {
			problems = append(problems, want+": "+state)
		}
	}
	for _, opt := range optionalChecks {
		fmt.Printf("    %-24s %s (optional)\n", opt, stateOf(opt))
	}
	if len(problems) > 0 {
		return fmt.Errorf("CI has not passed on %s (%s); wait for it or fix it first", short(sha), strings.Join(problems, ", "))
	}
	return nil
}

func repoSlug() (string, error) {
	return output("gh", "repo", "view", "--json", "nameWithOwner", "--jq", ".nameWithOwner")
}

func confirm(q string) bool {
	fmt.Printf("\n%s [y/N] ", q)
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	return strings.EqualFold(strings.TrimSpace(line), "y") || strings.EqualFold(strings.TrimSpace(line), "yes")
}

func short(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}
