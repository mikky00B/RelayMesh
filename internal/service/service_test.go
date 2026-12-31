package service

import (
	"strings"
	"testing"
	"time"
)

func TestRenderLinuxDarwinWindowsAndUnsupported(t *testing.T) {
	cfg := Config{
		BinaryPath:        "/usr/local/bin/relayd",
		RepoRoot:          "/srv/my app",
		CloudURL:          "wss://hub.example.com/sync/ws",
		Workspaces:        "auto",
		Addr:              "127.0.0.1:4310",
		RunTimeout:        30 * time.Minute,
		WorktreeRetention: time.Hour,
		Supervise:         true,
		HomeDir:           "/home/dev",
	}

	linux, err := Render("linux", cfg)
	if err != nil {
		t.Fatalf("linux render failed: %v", err)
	}
	if !strings.Contains(linux.FilePath, "relayd.service") ||
		!strings.Contains(linux.Content, "[Unit]") ||
		!strings.Contains(linux.Content, "--workspaces auto") ||
		!strings.Contains(linux.Content, "wss://hub.example.com/sync/ws") ||
		!strings.Contains(linux.Content, `"/srv/my app"`) {
		t.Fatalf("unexpected linux unit:\npath=%s\n%s", linux.FilePath, linux.Content)
	}

	darwin, err := Render("darwin", cfg)
	if err != nil {
		t.Fatalf("darwin render failed: %v", err)
	}
	if !strings.Contains(darwin.FilePath, "LaunchAgents") ||
		!strings.Contains(darwin.Content, "<plist version=\"1.0\">") ||
		!strings.Contains(darwin.Content, "<string>--cloud-url</string>") ||
		!strings.Contains(darwin.Content, "<string>auto</string>") {
		t.Fatalf("unexpected darwin plist:\npath=%s\n%s", darwin.FilePath, darwin.Content)
	}

	win, err := Render("windows", Config{
		BinaryPath:        `C:\tools\relayd.exe`,
		RepoRoot:          `C:\work\my'repo`,
		CloudURL:          "wss://hub.example.com/sync/ws",
		Workspaces:        "auto",
		Addr:              "127.0.0.1:4310",
		RunTimeout:        30 * time.Minute,
		WorktreeRetention: time.Hour,
		Supervise:         true,
		HomeDir:           `C:\Profiles\dev`,
	})
	if err != nil {
		t.Fatalf("windows render failed: %v", err)
	}
	if !strings.Contains(win.FilePath, "relayd-service.ps1") ||
		!strings.Contains(win.Content, "my''repo") ||
		!strings.Contains(strings.Join(win.InstallCommands, "\n"), "schtasks /Create") {
		t.Fatalf("unexpected windows script:\npath=%s\n%s\n%v", win.FilePath, win.Content, win.InstallCommands)
	}

	if _, err := Render("plan9", cfg); err == nil {
		t.Fatal("expected error for unsupported OS")
	}
}
