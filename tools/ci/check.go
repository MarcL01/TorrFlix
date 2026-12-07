package main

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// goTags are the build tags every build and test uses (no CGo).
// nosqlite: anacrolix/torrent's SQLite piece storage, which TorrFlix doesn't use
// (its database is bbolt). nowebtorrent: WebRTC peers, which the engine disables
// anyway (about 4 MB of pion and OpenTelemetry code).
const goTags = "nosqlite,nowebtorrent"

func cmdCheck(args []string) error {
	fs := flag.NewFlagSet("check", flag.ExitOnError)
	skipWeb := fs.Bool("skip-web", false, "skip the web UI install, lint and build")
	_ = fs.Parse(args)

	if err := checkGo(); err != nil {
		return err
	}
	step("Generated OpenAPI spec is up to date")
	if err := checkOpenAPI(); err != nil {
		return err
	}
	if !*skipWeb {
		if err := buildWeb(true); err != nil {
			return err
		}
	}
	step("Cross-compile every release target")
	for _, t := range targets {
		fmt.Printf("    %s\n", t)
		// `go build ./...` type-checks and compiles every package for the target and discards the output.
		if err := run(t.env(), "go", "build", "-tags", goTags, "./..."); err != nil {
			return err
		}
	}
	return nil
}

func cmdTest(args []string) error {
	fs := flag.NewFlagSet("test", flag.ExitOnError)
	_ = fs.Parse(args)
	step("go test")
	return run([]string{"CGO_ENABLED=0"}, "go", "test", "-tags", goTags, "-count=1", "./...")
}

func checkGo() error {
	step("gofmt")
	dirs, err := output("go", "list", "-f", "{{.Dir}}", "./...")
	if err != nil {
		return err
	}
	unformatted, err := output("gofmt", append([]string{"-l"}, strings.Fields(dirs)...)...)
	if err != nil {
		return err
	}
	if unformatted != "" {
		return fmt.Errorf("these files need gofmt:\n%s\n(run: gofmt -w <file>)", unformatted)
	}

	step("go mod verify")
	if err := run(nil, "go", "mod", "verify"); err != nil {
		return err
	}
	step("go vet")
	if err := run([]string{"CGO_ENABLED=0"}, "go", "vet", "-tags", goTags, "./..."); err != nil {
		return err
	}
	return cmdTest(nil)
}

// checkOpenAPI fails when web/openapi.json no longer matches the server's spec,
// i.e. someone changed the API without regenerating the client.
func checkOpenAPI() error {
	cmd := exec.Command("go", "run", "-tags", goTags, "./cmd/torrflix", "openapi")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	live, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("torrflix openapi: %w: %s", err, stderr.String())
	}
	committed, err := os.ReadFile("web/openapi.json")
	if err != nil {
		return err
	}
	norm := func(b []byte) []byte { return bytes.TrimSpace(bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n"))) }
	if !bytes.Equal(norm(live), norm(committed)) {
		return fmt.Errorf("web/openapi.json is stale. Regenerate it:\n" +
			"    go run -tags nosqlite,nowebtorrent ./cmd/torrflix openapi > web/openapi.json && pnpm -C web gen:api")
	}
	fmt.Println("    web/openapi.json matches the server")
	return nil
}

// buildWeb installs exactly the locked dependencies, then (optionally) lints, then
// typechecks and builds the UI into web/dist, which the Go binary embeds.
func buildWeb(lint bool) error {
	p, err := pnpm()
	if err != nil {
		return err
	}
	step("Web: install (frozen lockfile)")
	if err := run(nil, p, "-C", "web", "install", "--frozen-lockfile"); err != nil {
		return err
	}
	if lint {
		step("Web: lint")
		if err := run(nil, p, "-C", "web", "lint"); err != nil {
			return err
		}
	}
	step("Web: typecheck + build")
	if err := run(nil, p, "-C", "web", "build"); err != nil {
		return err
	}
	// Vite empties web/dist; keep the placeholder so a clean checkout still embeds.
	f, err := os.OpenFile("web/dist/.gitkeep", os.O_CREATE|os.O_WRONLY, 0o644)
	if err == nil {
		f.Close()
	}
	return err
}
