package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestWindowsClaudeResumeEnvironment(t *testing.T) {
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "previous")
	cwd := filepath.Join(home, "Atlas [A] & O'Brien")
	if err := os.Mkdir(cwd, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TEST_CWD", cwd)
	for _, config := range []string{".claude", "My $work’s 'files'"} {
		dir := filepath.Join(home, config)
		want := dir
		if config == ".claude" {
			want = ""
		}
		t.Setenv("TEST_CONFIG", want)
		cmd := claudeSessionResumeCommand(cwd, "example", filepath.Join(dir, "projects", "demo", "example.jsonl"))
		// 只在隔离的PowerShell进程内调用同名测试函数，模拟命令异常退出。
		script := `
$ErrorActionPreference = 'Stop'
$initial = $PWD.Path
function claude {
  if ($PWD.Path -ne $env:TEST_CWD -or [string]$env:CLAUDE_CONFIG_DIR -ne [string]$env:TEST_CONFIG -or ($args -join ' ') -ne '--resume example') { throw 'wrong target' }
  throw 'test abort'
}
try { ` + cmd + ` } catch { if ($_.Exception.Message -ne 'test abort') { throw }; $called = $true }
if (!$called -or $env:CLAUDE_CONFIG_DIR -ne 'previous' -or $PWD.Path -ne $initial) { throw 'session environment changed' }
`
		if out, err := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", script).CombinedOutput(); err != nil {
			t.Fatal(err, string(out))
		}
	}
}
