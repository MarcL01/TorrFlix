package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os/exec"
	"strings"
)

// GitHub ids used by rulesets.
const (
	adminRoleID        = 5     // built-in "Repository admin" role
	githubActionsAppID = 15368 // the GitHub Actions app, which reports CI checks
)

type apiCall struct {
	why          string
	method, path string
	body         any
}

// desiredRepoSettings is the whole public-repo hardening, in one reviewable place.
func desiredRepoSettings(repo string) []apiCall {
	r := "repos/" + repo
	adminBypass := []map[string]any{{"actor_id": adminRoleID, "actor_type": "RepositoryRole", "bypass_mode": "always"}}
	var checks []map[string]any
	for _, c := range requiredChecks {
		checks = append(checks, map[string]any{"context": c, "integration_id": githubActionsAppID})
	}
	return []apiCall{
		{"Delete merged PR branches automatically", "PATCH", r, map[string]any{"delete_branch_on_merge": true}},
		{"Workflows get a read-only GITHUB_TOKEN by default and can't approve PRs",
			"PUT", r + "/actions/permissions/workflow",
			map[string]any{"default_workflow_permissions": "read", "can_approve_pull_request_reviews": false}},
		{"Fork PRs from anyone outside the repo wait for your approval before any workflow runs",
			"PUT", r + "/actions/permissions/fork-pr-contributor-approval",
			map[string]any{"approval_policy": "all_external_contributors"}},
		{"Only GitHub-owned actions plus pnpm/action-setup may run, and every action must be pinned to a commit SHA",
			"PUT", r + "/actions/permissions",
			map[string]any{"enabled": true, "allowed_actions": "selected", "sha_pinning_required": true}},
		{"Allowed third-party actions", "PUT", r + "/actions/permissions/selected-actions",
			map[string]any{"github_owned_allowed": true, "verified_allowed": false, "patterns_allowed": []string{"pnpm/action-setup@*"}}},
		{"Dependabot alerts", "PUT", r + "/vulnerability-alerts", nil},
		{"Dependabot security fix PRs", "PUT", r + "/automated-security-fixes", nil},
		{"Private vulnerability reporting (Security tab -> Report a vulnerability)", "PUT", r + "/private-vulnerability-reporting", nil},
		{"Ruleset \"main\": PRs with passing CI, no force-push or deletion; admins may bypass",
			"RULESET", r, map[string]any{
				"name": "main", "target": "branch", "enforcement": "active",
				"conditions":    map[string]any{"ref_name": map[string]any{"include": []string{"~DEFAULT_BRANCH"}, "exclude": []string{}}},
				"bypass_actors": adminBypass,
				"rules": []map[string]any{
					{"type": "deletion"},
					{"type": "non_fast_forward"},
					{"type": "pull_request", "parameters": map[string]any{
						"required_approving_review_count":   0,
						"dismiss_stale_reviews_on_push":     true,
						"require_code_owner_review":         false,
						"require_last_push_approval":        false,
						"required_review_thread_resolution": true,
						"allowed_merge_methods":             []string{"squash", "rebase"},
					}},
					{"type": "required_status_checks", "parameters": map[string]any{
						"strict_required_status_checks_policy": false,
						"do_not_enforce_on_create":             false,
						"required_status_checks":               checks,
					}},
				},
			}},
		{"Ruleset \"release tags\": only admins can create, move or delete v* tags (which trigger releases)",
			"RULESET", r, map[string]any{
				"name": "release tags", "target": "tag", "enforcement": "active",
				"conditions":    map[string]any{"ref_name": map[string]any{"include": []string{"refs/tags/v*"}, "exclude": []string{}}},
				"bypass_actors": adminBypass,
				"rules":         []map[string]any{{"type": "creation"}, {"type": "update"}, {"type": "deletion"}},
			}},
	}
}

func cmdRepo(args []string) error {
	fs := flag.NewFlagSet("repo", flag.ExitOnError)
	apply := fs.Bool("apply", false, "apply the settings (default: only print them)")
	repoFlag := fs.String("repo", "", "owner/name (default: the current repository)")
	_ = fs.Parse(args)

	repo := *repoFlag
	if repo == "" {
		var err error
		if repo, err = repoSlug(); err != nil {
			return fmt.Errorf("can't determine the repository (%w); pass --repo owner/name", err)
		}
	}
	calls := desiredRepoSettings(repo)
	if !*apply {
		step("GitHub settings for %s (dry run; add --apply to set them)", repo)
		for _, c := range calls {
			fmt.Printf("\n- %s\n", c.why)
			if c.method == "RULESET" {
				fmt.Printf("  upsert ruleset in %s/rulesets\n", c.path)
			} else {
				fmt.Printf("  %s %s\n", c.method, c.path)
			}
			if c.body != nil {
				b, _ := json.MarshalIndent(c.body, "  ", "  ")
				fmt.Printf("  %s\n", b)
			}
		}
		return nil
	}

	step("Applying GitHub settings to %s", repo)
	existing, err := existingRulesets(repo)
	if err != nil {
		return err
	}
	for _, c := range calls {
		fmt.Printf("    %s ... ", c.why)
		method, path := c.method, c.path
		if method == "RULESET" {
			name := c.body.(map[string]any)["name"].(string)
			if id, ok := existing[name]; ok {
				method, path = "PUT", fmt.Sprintf("%s/rulesets/%d", c.path, id)
			} else {
				method, path = "POST", c.path+"/rulesets"
			}
		}
		if err := ghAPI(method, path, c.body); err != nil {
			fmt.Println("FAILED")
			return err
		}
		fmt.Println("ok")
	}
	fmt.Printf("\nReview: https://github.com/%s/settings/rules and https://github.com/%s/settings/actions\n", repo, repo)
	return nil
}

func existingRulesets(repo string) (map[string]int, error) {
	raw, err := output("gh", "api", "repos/"+repo+"/rulesets?includes_parents=false")
	if err != nil {
		return nil, err
	}
	var list []struct {
		ID   int    `json:"id"`
		Name string `json:"name"`
	}
	if err := json.Unmarshal([]byte(raw), &list); err != nil {
		return nil, err
	}
	m := map[string]int{}
	for _, r := range list {
		m[r.Name] = r.ID
	}
	return m, nil
}

func ghAPI(method, path string, body any) error {
	args := []string{"api", "--method", method, path, "--silent"}
	cmd := exec.Command("gh", args...)
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		cmd.Args = append(cmd.Args, "--input", "-")
		cmd.Stdin = strings.NewReader(string(b))
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("gh api %s %s: %w: %s", method, path, err, strings.TrimSpace(string(out)))
	}
	return nil
}
