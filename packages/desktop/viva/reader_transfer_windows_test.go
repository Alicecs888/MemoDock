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
	// Windows临时目录可能是8.3短路径，PowerShell会展开它。让子进程用相对路径验证真正的工作目录。
	marker, err := os.CreateTemp(cwd, "resume-*.txt")
	if err != nil {
		t.Fatal(err)
	}
	if err := marker.Close(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TEST_CWD", cwd)
	t.Setenv("TEST_MARKER", filepath.Base(marker.Name()))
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
  if ($PWD.Path -ne (Get-Item -LiteralPath $env:TEST_CWD).FullName) { throw 'wrong PowerShell directory' }
  $marker = cmd.exe /d /c dir /b $env:TEST_MARKER
  if ($LASTEXITCODE -ne 0 -or $marker -cne $env:TEST_MARKER) { throw 'wrong child working directory' }
  if ([string]$env:CLAUDE_CONFIG_DIR -cne [string]$env:TEST_CONFIG) { throw 'wrong account' }
  if (($args -join ' ') -cne '--resume example') { throw 'wrong arguments' }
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
