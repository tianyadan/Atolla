package service

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"atolla/server/config"
)

func TestResolveRemoteRelayDeployScript(t *testing.T) {
	root := t.TempDir()
	script := filepath.Join(root, "remote-relay", "deploy", "install.sh")
	if err := os.MkdirAll(filepath.Dir(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho ok\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	s := &Service{Cfg: config.Config{WorkspaceRoot: root}}
	got, repo, err := s.resolveRemoteRelayDeployScript("install.sh")
	if err != nil {
		t.Fatal(err)
	}
	if got != script {
		t.Fatalf("script=%s want %s", got, script)
	}
	if repo != root {
		t.Fatalf("repo=%s want %s", repo, root)
	}
}

func TestStartDeployRejectsEmptyHost(t *testing.T) {
	s := &Service{Cfg: config.Config{WorkspaceRoot: t.TempDir()}}
	_, err := s.StartRemoteRelayDeploy(RemoteRelayDeployRequest{SitePassword: "x"})
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestNormalizeSSHPassword(t *testing.T) {
	if got := normalizeSSHPassword("  p@ss\r  "); got != "p@ss" {
		t.Fatalf("got %q want p@ss", got)
	}
}

func TestRemoteRelayUpgradeUsesCanvasMirrorAndRemoteLock(t *testing.T) {
	scriptPath := filepath.Join("..", "..", "..", "remote-relay", "deploy", "upgrade.sh")
	raw, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatalf("read upgrade script: %v", err)
	}
	script := string(raw)
	for _, want := range []string{
		`npm_config_canvas_binary_host_mirror="https://npmmirror.com/mirrors/canvas"`,
		`LOCK_FILE="${REMOTE_DIR}/.upgrade.lock"`,
		`flock -n 9`,
		`release_remote_upgrade_lock`,
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("upgrade script missing %q", want)
		}
	}
	lockAt := strings.Index(script, `echo "==> Acquire remote upgrade lock"`)
	syncAt := strings.Index(script, `echo "==> Sync code to`)
	if lockAt < 0 || syncAt < 0 || lockAt >= syncAt {
		t.Fatalf("remote lock must be acquired before rsync: lock=%d sync=%d", lockAt, syncAt)
	}
}
