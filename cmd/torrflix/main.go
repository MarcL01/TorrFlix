// Command torrflix is the self-hosted torrent streaming server.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"runtime/debug"
	"strings"
	"syscall"

	"github.com/torrflix/torrflix/internal/api"
	"github.com/torrflix/torrflix/internal/app"
	"github.com/torrflix/torrflix/internal/auth"
	"github.com/torrflix/torrflix/internal/config"
	"github.com/torrflix/torrflix/internal/service"
	"github.com/torrflix/torrflix/web"
)

// version is set with -ldflags "-X main.version=...".
var version = ""

func getVersion() string {
	if version != "" {
		return version
	}
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" && bi.Main.Version != "(devel)" {
		return bi.Main.Version
	}
	return "dev"
}

func usage() {
	fmt.Fprint(os.Stderr, `TorrFlix `+getVersion()+`

Usage:
  torrflix [serve] [--config path]     run the server (default)
  torrflix service <install|uninstall|start|stop|restart|status> [--config path] [--user name]
  torrflix openapi                     print the OpenAPI 3.1 spec to stdout
  torrflix hash-password [password]    print an argon2id hash (reads stdin when no argument)
  torrflix version
`)
}

func main() {
	args := os.Args[1:]
	cmd := "serve"
	if len(args) > 0 && (!strings.HasPrefix(args[0], "-") || args[0] == "--version" || args[0] == "-v") {
		cmd, args = args[0], args[1:]
	}
	switch cmd {
	case "serve":
		os.Exit(serve(args))
	case "service":
		os.Exit(serviceCmd(args))
	case "openapi":
		b, err := api.OpenAPIJSON()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Stdout.Write(append(b, '\n'))
	case "version", "--version", "-v":
		fmt.Println(getVersion())
	case "hash-password":
		pw := ""
		if len(args) > 0 {
			pw = args[0]
		} else {
			fmt.Fprint(os.Stderr, "Password: ")
			pw, _ = bufio.NewReader(os.Stdin).ReadString('\n')
			pw = strings.TrimRight(pw, "\r\n")
		}
		h, err := auth.HashPassword(pw)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println(h)
	case "help", "-h", "--help":
		usage()
	default:
		usage()
		os.Exit(2)
	}
}

func newLogger() *slog.Logger {
	opts := &slog.HandlerOptions{Level: slog.LevelInfo}
	if os.Getenv("TORRFLIX_LOG_LEVEL") == "debug" {
		opts.Level = slog.LevelDebug
	}
	if strings.EqualFold(os.Getenv("TORRFLIX_LOG_FORMAT"), "json") {
		return slog.New(slog.NewJSONHandler(os.Stderr, opts))
	}
	return slog.New(slog.NewTextHandler(os.Stderr, opts))
}

func serve(args []string) int {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	cfgPath := fs.String("config", "", "path to torrflix.toml")
	_ = fs.Parse(args)
	log := newLogger()
	slog.SetDefault(log)

	// Validate the config up front so a broken file fails fast, also under a service manager.
	if _, err := config.Load(*cfgPath); err != nil {
		log.Error("config", "err", err)
		return 1
	}
	run := func(ctx context.Context) error {
		for {
			cfg, err := config.Load(*cfgPath)
			if err != nil {
				return err
			}
			if cfg.Path != "" {
				log.Info("config loaded", "path", cfg.Path)
			} else {
				log.Info("no config file yet; first-run setup will create it", "path", cfg.NewPath)
			}
			a, err := app.New(ctx, cfg, getVersion(), web.Dist(), log)
			if err != nil {
				return err
			}
			fmt.Fprintln(os.Stderr, a.Banner())
			err = a.Serve(ctx)
			if !errors.Is(err, app.ErrRestart) {
				return err
			}
		}
	}
	if ran, err := service.RunAsService(run); ran || err != nil {
		if err != nil {
			log.Error("service", "err", err)
			return 1
		}
		return 0
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil {
		log.Error("server", "err", err)
		return 1
	}
	return 0
}

func serviceCmd(args []string) int {
	if len(args) == 0 {
		usage()
		return 2
	}
	action := args[0]
	fs := flag.NewFlagSet("service", flag.ExitOnError)
	cfgPath := fs.String("config", "", "config file the service should use")
	user := fs.String("user", "", "run the service as this user")
	_ = fs.Parse(args[1:])
	msg, err := service.Control(action, service.Options{ConfigPath: *cfgPath, User: *user})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Println(msg)
	return 0
}
