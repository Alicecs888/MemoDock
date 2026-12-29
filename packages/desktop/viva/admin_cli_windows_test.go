package main

import (
	"bytes"
	"memodock/desktop/backend"
	"memodock/desktop/internal/bundle"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestWindowsCLIPathChange(t *testing.T) {
	const bin = "C:/Program Files/MemoDock/bin"
	directory := cliHelper("C:/Program Files/MemoDock/MemoDock.exe")
	if directory != `C:\Program Files\MemoDock\bin\memodock.exe` {
		t.Fatal(directory)
	}
	const native = `C:\Program Files\MemoDock\bin`
	original := `%USERPROFILE%\bin;D:\other;`
	added := cliPathChange(original, native, true)
	if added != original+";"+native || cliPathChange(added, native, true) != added || cliPathChange(added, native, false) != original {
		t.Fatal(added)
	}
	if cliPathChange(bin, native, true) != bin || cliPathChange("", native, true) != native || cliPathChange(native, native, false) != "" {
		t.Fatal("path normalization")
	}
}

func TestWindowsCLILauncher(t *testing.T) {
	if !bundle.Embedded {
		t.Skip("需要含内嵌启动器的Windows测试包")
	}
	root := t.TempDir()
	t.Setenv("USERPROFILE", root)
	data := filepath.Join(root, "archive")
	t.Setenv("MEMODOCK_DATA_DIR", data)
	t.Chdir(t.TempDir())
	assets := os.Getenv("MEMODOCK_TEST_ASSETS")
	if assets == "" {
		t.Fatal("缺少打包资源")
	}
	installed := filepath.Join(root, "MemoDock.exe")
	exe, err := os.ReadFile(filepath.Join(assets, "..", "..", "MemoDock.exe"))
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(installed, exe, 0755); err != nil {
		t.Fatal(err)
	}
	if err = ensureCLILauncher(installed); err != nil {
		t.Fatal(err)
	}
	if err = ensureCLILauncher(installed); err != nil {
		t.Fatal(err)
	}
	launcher := cliHelper(installed)
	if out, e := exec.Command(launcher, "version").Output(); e != nil || !bytes.Contains(out, []byte(`"version"`)) {
		t.Fatal(e, string(out))
	}
	if err = os.Mkdir(data, 0700); err != nil {
		t.Fatal(err)
	}
	store, err := backend.OpenStore(data)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	if err = (backend.CLIInstallation{Executable: installed}).Save(data); err != nil {
		t.Fatal(err)
	}
	if err = setCLI(data, filepath.Join(root, "Other", "MemoDock.exe"), false); err != nil {
		t.Fatal(err)
	}
	if out, e := exec.Command(launcher, "status").CombinedOutput(); e != nil || !bytes.Contains(out, []byte(`"readable":true`)) {
		t.Fatal(e, string(out))
	}
	if err = os.WriteFile(launcher, []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	if ensureCLILauncher(installed) == nil {
		t.Fatal("启动器冲突应保留原文件")
	}
	if b, err := os.ReadFile(launcher); err != nil || string(b) != "existing" {
		t.Fatal(err)
	}
}
