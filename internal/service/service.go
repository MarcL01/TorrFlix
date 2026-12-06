// Package service installs TorrFlix as a system service (systemd on Linux, launchd on macOS)
// using kardianos/service. Windows is intentionally unsupported: run it in a terminal.
package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	ks "github.com/kardianos/service"
)

// Name is the service identifier.
const Name = "torrflix"

// ErrUnsupported is returned on Windows.
var ErrUnsupported = errors.New("service install is not supported on Windows; run torrflix.exe in a terminal")

// systemdUnit is the default kardianos unit plus network-online ordering and CAP_NET_RAW
// (needed for SO_BINDTODEVICE on kernels older than 5.7 when torrent.interface is set).
const systemdUnit = `[Unit]
Description={{Description}}
ConditionFileIsExecutable={{Path | cmdEscape}}
{{range Dependencies}}{{.}}
{{end}}
[Service]
StartLimitInterval=5
StartLimitBurst=10
ExecStart={{Path | cmdEscape}}{{range Arguments}} {{. | cmd}}{{end}}
{{if WorkingDirectory}}WorkingDirectory={{WorkingDirectory | cmdEscape}}
{{end}}{{if UserName}}User={{UserName}}
{{end}}{{if LimitNOFILE}}LimitNOFILE={{LimitNOFILE}}
{{end}}{{if Restart}}Restart={{Restart}}
{{end}}RestartSec=5
AmbientCapabilities=CAP_NET_RAW
NoNewPrivileges=true
EnvironmentFile=-/etc/sysconfig/{{Name}}

{{range EnvVars}}{{.}}
{{end}}[Install]
WantedBy=multi-user.target
`

// Program runs the server under the service manager.
type Program struct {
	Run    func(ctx context.Context) error
	cancel context.CancelFunc
	done   chan error
}

func (p *Program) Start(ks.Service) error {
	ctx, cancel := context.WithCancel(context.Background())
	p.cancel, p.done = cancel, make(chan error, 1)
	go func() { p.done <- p.Run(ctx) }()
	return nil
}

func (p *Program) Stop(ks.Service) error {
	if p.cancel != nil {
		p.cancel()
		<-p.done
	}
	return nil
}

// Options for install.
type Options struct {
	ConfigPath string
	User       string
}

func build(prog ks.Interface, o Options) (ks.Service, error) {
	if runtime.GOOS == "windows" {
		return nil, ErrUnsupported
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	args := []string{"serve"}
	if o.ConfigPath != "" {
		abs, err := filepath.Abs(o.ConfigPath)
		if err != nil {
			return nil, err
		}
		args = append(args, "--config", abs)
	}
	cfg := &ks.Config{
		Name: Name, DisplayName: "TorrFlix", Description: "TorrFlix self-hosted torrent streaming",
		Executable: exe, Arguments: args, UserName: o.User,
		Dependencies: []string{"After=network-online.target", "Wants=network-online.target"},
		Option: ks.KeyValue{
			"Restart":       "always",
			"SystemdScript": systemdUnit,
			"RunAtLoad":     true,
			"KeepAlive":     true,
			"UserService":   os.Geteuid() != 0 && runtime.GOOS == "darwin",
		},
	}
	return ks.New(prog, cfg)
}

// Control runs install | uninstall | start | stop | status.
func Control(action string, o Options) (string, error) {
	s, err := build(&Program{Run: func(context.Context) error { return nil }}, o)
	if err != nil {
		return "", err
	}
	switch action {
	case "install", "uninstall", "start", "stop", "restart":
		return fmt.Sprintf("%s: ok", action), ks.Control(s, action)
	case "status":
		st, err := s.Status()
		if err != nil {
			return "", err
		}
		switch st {
		case ks.StatusRunning:
			return "running", nil
		case ks.StatusStopped:
			return "stopped", nil
		}
		return "unknown", nil
	}
	return "", fmt.Errorf("unknown service action %q (install, uninstall, start, stop, restart, status)", action)
}

// RunAsService runs fn under the service manager when launched by it. It returns
// (false, nil) when running interactively so the caller runs normally.
func RunAsService(fn func(ctx context.Context) error) (bool, error) {
	if runtime.GOOS == "windows" || ks.Interactive() {
		return false, nil
	}
	s, err := build(&Program{Run: fn}, Options{})
	if err != nil {
		return false, err
	}
	return true, s.Run()
}
