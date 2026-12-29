package main

import (
	"memodock/desktop/backend"
	"os"
	"path/filepath"
	"testing"
)

func TestCLIUserLink(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	dir := t.TempDir()
	link := filepath.Join(root, ".local", "bin", "memodock")
	helper := filepath.Join(root, "MemoDock 1")
	if err := os.WriteFile(helper, []byte("example"), 0644); err != nil {
		t.Fatal(err)
	}
	if setCLI(dir, helper, true) == nil {
		t.Fatal("不可执行的程序不应显示为已启用")
	}
	if err := os.Chmod(helper, 0755); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := setCLI(dir, helper, true); err != nil {
			t.Fatal(err)
		}
	}
	if target, err := os.Readlink(link); err != nil || target != helper {
		t.Fatal(target, err)
	}
	moved := filepath.Join(root, "MemoDock 2")
	if err := setCLI(dir, moved, false); err != nil {
		t.Fatal(err)
	}
	if state, err := backend.ReadCLIInstallation(dir); err != nil || state.Executable != helper || !state.Managed {
		t.Fatal(state, err)
	}
	if err := os.Rename(helper, moved); err != nil {
		t.Fatal(err)
	}
	if err := setCLI(dir, moved, true); err != nil {
		t.Fatal(err)
	}
	if target, err := os.Readlink(link); err != nil || target != moved {
		t.Fatal(target, err)
	}
	if err := setCLI(dir, moved, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(link); !os.IsNotExist(err) {
		t.Fatal("本库创建的入口未移除", err)
	}
	if err := os.Symlink(moved, link); err != nil {
		t.Fatal(err)
	}
	for _, enable := range []bool{true, true, false} {
		if err := setCLI(dir, moved, enable); err != nil {
			t.Fatal(err)
		}
	}
	if target, err := os.Readlink(link); err != nil || target != moved {
		t.Fatal("不能移除用户原有的链接", err)
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(link, []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	if setCLI(dir, moved, true) == nil {
		t.Fatal("replaced existing command")
	}
	if err := setCLI(dir, moved, false); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(link); err != nil || string(data) != "existing" {
		t.Fatal(err)
	}
}

func TestCLICommandConflict(t *testing.T) {
	root, dir := t.TempDir(), t.TempDir()
	t.Setenv("HOME", root)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err = setCLI(dir, exe, true); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, "memodock"), []byte("unrelated"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", root)
	if status := checkCLI(dir); status.hint == "" || status.command != terminalQuote(exe)+" --agent-cli status" {
		t.Fatal(status)
	}
}
