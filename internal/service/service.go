package service

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Config controls how the OS background service launches `relayd serve`.
type Config struct {
	BinaryPath        string
	RepoRoot          string
	CloudURL          string
	Workspaces        string
	Addr              string
	RunTimeout        time.Duration
	WorktreeRetention time.Duration
	Supervise         bool
	HomeDir           string
	ServiceName       string
}

// RenderedService holds a generated OS daemon unit/script and lifecycle commands.
type RenderedService struct {
	OS                string   `json:"os"`
	ServiceName       string   `json:"service_name"`
	FilePath          string   `json:"file_path"`
	Content           string   `json:"content"`
	InstallCommands   []string `json:"install_commands"`
	UninstallCommands []string `json:"uninstall_commands"`
	Notes             string   `json:"notes,omitempty"`
}

func normalizeConfig(cfg Config) Config {
	if strings.TrimSpace(cfg.ServiceName) == "" {
		cfg.ServiceName = "relayd"
	}
	if strings.TrimSpace(cfg.BinaryPath) == "" {
		if exe, err := os.Executable(); err == nil && exe != "" {
			cfg.BinaryPath = exe
		} else {
			cfg.BinaryPath = "relayd"
		}
	}
	if strings.TrimSpace(cfg.Workspaces) == "" {
		cfg.Workspaces = "auto"
	}
	if strings.TrimSpace(cfg.Addr) == "" {
		cfg.Addr = "127.0.0.1:4310"
	}
	if cfg.RunTimeout <= 0 {
		cfg.RunTimeout = 30 * time.Minute
	}
	if cfg.WorktreeRetention < 0 {
		cfg.WorktreeRetention = 0
	}
	if strings.TrimSpace(cfg.HomeDir) == "" {
		if home, err := os.UserHomeDir(); err == nil {
			cfg.HomeDir = home
		}
	}
	return cfg
}

// BuildArgs returns the canonical `relayd serve ...` argument vector.
func BuildArgs(cfg Config) []string {
	cfg = normalizeConfig(cfg)
	args := []string{"serve"}
	if cfg.Supervise {
		args = append(args, "--supervise")
	}
	if strings.TrimSpace(cfg.Addr) != "" {
		args = append(args, "--addr", strings.TrimSpace(cfg.Addr))
	}
	if strings.TrimSpace(cfg.RepoRoot) != "" {
		args = append(args, "--repo", strings.TrimSpace(cfg.RepoRoot))
	}
	if strings.TrimSpace(cfg.Workspaces) != "" {
		args = append(args, "--workspaces", strings.TrimSpace(cfg.Workspaces))
	}
	if strings.TrimSpace(cfg.CloudURL) != "" {
		args = append(args, "--cloud-url", strings.TrimSpace(cfg.CloudURL))
	}
	if cfg.RunTimeout > 0 {
		args = append(args, "--run-timeout", cfg.RunTimeout.String())
	}
	args = append(args, "--worktree-retention", cfg.WorktreeRetention.String())
	return args
}

// Render generates the OS-specific daemon service file and commands for targetOS
// ("linux", "darwin", or "windows").
func Render(targetOS string, cfg Config) (RenderedService, error) {
	cfg = normalizeConfig(cfg)
	osName := strings.ToLower(strings.TrimSpace(targetOS))
	if osName == "" {
		osName = runtime.GOOS
	}
	args := BuildArgs(cfg)

	switch osName {
	case "linux":
		unitPath := filepath.Join(cfg.HomeDir, ".config", "systemd", "user", cfg.ServiceName+".service")
		execParts := make([]string, 0, len(args)+1)
		execParts = append(execParts, quoteSystemd(cfg.BinaryPath))
		for _, a := range args {
			execParts = append(execParts, quoteSystemd(a))
		}
		var b strings.Builder
		b.WriteString("[Unit]\n")
		b.WriteString("Description=RelayMesh Local Daemon (relayd)\n")
		b.WriteString("After=network-online.target\n")
		b.WriteString("Wants=network-online.target\n\n")
		b.WriteString("[Service]\n")
		b.WriteString("Type=simple\n")
		if strings.TrimSpace(cfg.RepoRoot) != "" {
			b.WriteString("WorkingDirectory=" + cfg.RepoRoot + "\n")
		}
		b.WriteString("ExecStart=" + strings.Join(execParts, " ") + "\n")
		b.WriteString("Restart=on-failure\n")
		b.WriteString("RestartSec=5\n\n")
		b.WriteString("[Install]\n")
		b.WriteString("WantedBy=default.target\n")

		return RenderedService{
			OS:          "linux",
			ServiceName: cfg.ServiceName,
			FilePath:    unitPath,
			Content:     b.String(),
			InstallCommands: []string{
				"systemctl --user daemon-reload",
				"systemctl --user enable --now " + cfg.ServiceName + ".service",
			},
			UninstallCommands: []string{
				"systemctl --user disable --now " + cfg.ServiceName + ".service",
				"rm -f " + unitPath,
				"systemctl --user daemon-reload",
			},
			Notes: "Run `loginctl enable-linger $USER` if you want the user service to start at boot without an interactive login.",
		}, nil

	case "darwin":
		label := "io.relaymesh." + cfg.ServiceName
		plistPath := filepath.Join(cfg.HomeDir, "Library", "LaunchAgents", label+".plist")
		logDir := filepath.Join(cfg.HomeDir, ".relaymesh", "logs")
		var b strings.Builder
		b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
		b.WriteString(`<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">` + "\n")
		b.WriteString(`<plist version="1.0">` + "\n<dict>\n")
		b.WriteString("  <key>Label</key>\n  <string>" + xmlEscape(label) + "</string>\n")
		b.WriteString("  <key>ProgramArguments</key>\n  <array>\n")
		b.WriteString("    <string>" + xmlEscape(cfg.BinaryPath) + "</string>\n")
		for _, a := range args {
			b.WriteString("    <string>" + xmlEscape(a) + "</string>\n")
		}
		b.WriteString("  </array>\n")
		if strings.TrimSpace(cfg.RepoRoot) != "" {
			b.WriteString("  <key>WorkingDirectory</key>\n  <string>" + xmlEscape(cfg.RepoRoot) + "</string>\n")
		}
		b.WriteString("  <key>RunAtLoad</key>\n  <true/>\n")
		b.WriteString("  <key>KeepAlive</key>\n  <true/>\n")
		b.WriteString("  <key>StandardOutPath</key>\n  <string>" + xmlEscape(filepath.Join(logDir, cfg.ServiceName+".out.log")) + "</string>\n")
		b.WriteString("  <key>StandardErrorPath</key>\n  <string>" + xmlEscape(filepath.Join(logDir, cfg.ServiceName+".err.log")) + "</string>\n")
		b.WriteString("</dict>\n</plist>\n")

		return RenderedService{
			OS:          "darwin",
			ServiceName: label,
			FilePath:    plistPath,
			Content:     b.String(),
			InstallCommands: []string{
				"launchctl load -w " + plistPath,
			},
			UninstallCommands: []string{
				"launchctl unload -w " + plistPath,
				"rm -f " + plistPath,
			},
			Notes: "Starts automatically on login and restarts if relayd exits.",
		}, nil

	case "windows":
		taskName := "RelayMeshDaemon"
		scriptPath := filepath.Join(cfg.HomeDir, ".relaymesh", cfg.ServiceName+"-service.ps1")
		psArgs := make([]string, 0, len(args))
		for _, a := range args {
			psArgs = append(psArgs, quotePS(a))
		}
		var b strings.Builder
		b.WriteString("$ErrorActionPreference = 'Stop'\n")
		if strings.TrimSpace(cfg.RepoRoot) != "" {
			b.WriteString("Set-Location " + quotePS(cfg.RepoRoot) + "\n")
		}
		b.WriteString("$relayArgs = @(\n")
		for i, a := range psArgs {
			suffix := ","
			if i == len(psArgs)-1 {
				suffix = ""
			}
			b.WriteString("  " + a + suffix + "\n")
		}
		b.WriteString(")\n")
		b.WriteString("& " + quotePS(cfg.BinaryPath) + " @relayArgs\n")

		tr := fmt.Sprintf(`powershell.exe -NoProfile -WindowStyle Hidden -ExecutionPolicy Bypass -File "%s"`, scriptPath)
		return RenderedService{
			OS:          "windows",
			ServiceName: taskName,
			FilePath:    scriptPath,
			Content:     b.String(),
			InstallCommands: []string{
				fmt.Sprintf(`schtasks /Create /F /TN "%s" /SC ONLOGON /TR "%s"`, taskName, tr),
				fmt.Sprintf(`schtasks /Run /TN "%s"`, taskName),
			},
			UninstallCommands: []string{
				fmt.Sprintf(`schtasks /Delete /F /TN "%s"`, taskName),
				fmt.Sprintf(`Remove-Item -Force "%s"`, scriptPath),
			},
			Notes: "Uses Windows Task Scheduler to launch relayd silently on user logon without admin privileges.",
		}, nil

	default:
		return RenderedService{}, fmt.Errorf("unsupported target OS %q (expected linux, darwin, or windows)", osName)
	}
}

// Install writes the rendered service definition to disk and activates it on targetOS.
func Install(targetOS string, cfg Config) (RenderedService, error) {
	spec, err := Render(targetOS, cfg)
	if err != nil {
		return RenderedService{}, err
	}
	if err := os.MkdirAll(filepath.Dir(spec.FilePath), 0o755); err != nil {
		return spec, fmt.Errorf("create service directory: %w", err)
	}
	if spec.OS == "darwin" {
		_ = os.MkdirAll(filepath.Join(normalizeConfig(cfg).HomeDir, ".relaymesh", "logs"), 0o755)
	}
	if err := os.WriteFile(spec.FilePath, []byte(spec.Content), 0o644); err != nil {
		return spec, fmt.Errorf("write service file %s: %w", spec.FilePath, err)
	}

	if err := activate(spec); err != nil {
		return spec, err
	}
	return spec, nil
}

func activate(spec RenderedService) error {
	switch spec.OS {
	case "linux":
		if out, err := exec.Command("systemctl", "--user", "daemon-reload").CombinedOutput(); err != nil {
			return fmt.Errorf("systemctl daemon-reload failed: %w: %s", err, strings.TrimSpace(string(out)))
		}
		if out, err := exec.Command("systemctl", "--user", "enable", "--now", spec.ServiceName+".service").CombinedOutput(); err != nil {
			return fmt.Errorf("systemctl enable --now failed: %w: %s", err, strings.TrimSpace(string(out)))
		}
		return nil
	case "darwin":
		if out, err := exec.Command("launchctl", "load", "-w", spec.FilePath).CombinedOutput(); err != nil {
			return fmt.Errorf("launchctl load failed: %w: %s", err, strings.TrimSpace(string(out)))
		}
		return nil
	case "windows":
		tr := fmt.Sprintf(`powershell.exe -NoProfile -WindowStyle Hidden -ExecutionPolicy Bypass -File "%s"`, spec.FilePath)
		if out, err := exec.Command("schtasks", "/Create", "/F", "/TN", spec.ServiceName, "/SC", "ONLOGON", "/TR", tr).CombinedOutput(); err != nil {
			return fmt.Errorf("schtasks /Create failed: %w: %s", err, strings.TrimSpace(string(out)))
		}
		if out, err := exec.Command("schtasks", "/Run", "/TN", spec.ServiceName).CombinedOutput(); err != nil {
			return fmt.Errorf("schtasks /Run failed: %w: %s", err, strings.TrimSpace(string(out)))
		}
		return nil
	default:
		return fmt.Errorf("unsupported target OS %q", spec.OS)
	}
}

func quoteSystemd(s string) string {
	if strings.ContainsAny(s, " \t\"'\\") {
		escaped := strings.ReplaceAll(s, `\`, `\\`)
		escaped = strings.ReplaceAll(escaped, `"`, `\"`)
		return `"` + escaped + `"`
	}
	return s
}

func quotePS(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

func xmlEscape(s string) string {
	r := strings.NewReplacer(
		"&", "&amp;",
		"<", "&lt;",
		">", "&gt;",
		`"`, "&quot;",
		"'", "&apos;",
	)
	return r.Replace(s)
}
