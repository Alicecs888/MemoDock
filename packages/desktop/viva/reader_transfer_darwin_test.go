package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestClaudeResumeEnvironment(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "previous")
	t.Setenv("PATH", home+":/usr/bin:/bin")
	if err := os.WriteFile(filepath.Join(home, "claude"), []byte("#!/bin/sh\nprintf '%s' \"$CLAUDE_CONFIG_DIR|$1|$2\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, config := range []string{".claude", "My $work’s 'files'"} {
		dir := filepath.Join(home, config)
		want := dir
		if config == ".claude" {
			want = ""
		}
		cmd := claudeSessionResumeCommand(home, "example", filepath.Join(dir, "projects", "demo", "example.jsonl"))
		out, err := exec.Command("/bin/sh", "-c", cmd+`; printf '%s' "|$CLAUDE_CONFIG_DIR"`).CombinedOutput()
		if err != nil || strings.TrimSpace(string(out)) != want+"|--resume|example|previous" {
			t.Fatal(err, string(out))
		}
	}
}
