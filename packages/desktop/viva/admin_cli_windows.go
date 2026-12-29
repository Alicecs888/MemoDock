package main

import (
	"bytes"
	"errors"
	"memodock/desktop/internal/bundle"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const cliPathHint = "请重启终端或AI客户端后再检测PATH。"
const cliInstallHint = "将在需要时补齐启动器并将bin目录加入用户PATH。可信的本机程序可读取项目历史并提交记忆候选。"

func cliHelper(executable string) string {
	return filepath.Join(filepath.Dir(executable), "bin", "memodock.exe")
}

func cliPathChange(value, bin string, enable bool) string {
	entries := strings.Split(value, ";")
	index := slices.IndexFunc(entries, func(entry string) bool { return strings.EqualFold(filepath.Clean(strings.Trim(entry, "\"")), bin) })
	if enable && index < 0 {
		if value == "" {
			return bin
		}
		return value + ";" + bin
	}
	if !enable && index >= 0 {
		return strings.Join(slices.Delete(entries, index, index+1), ";")
	}
	return value
}

// 旧版升级只会替换桌面程序，启动器丢失时从内嵌资源恢复，不覆盖同名文件。
func ensureCLILauncher(executable string) error {
	if !strings.EqualFold(filepath.Base(executable), "MemoDock.exe") {
		return errors.New(tr("请先将单文件程序命名为MemoDock.exe并重新启动。"))
	}
	if !bundle.Embedded {
		return errors.New(tr("未找到可用的CLI，请修复入口。"))
	}
	raw, err := bundle.ReadFile("Resources/assets/cli-launcher.exe")
	if err != nil {
		return err
	}
	path := cliHelper(executable)
	bin := filepath.Dir(path)
	if err = os.Mkdir(bin, 0755); err != nil && !os.IsExist(err) {
		return err
	}
	if info, err := os.Lstat(bin); err != nil || !info.IsDir() {
		return errors.New(tr("已有同名命令，请先手动检查并保留原文件。"))
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0755)
	if os.IsExist(err) {
		if info, e := os.Lstat(path); e == nil && info.Mode().IsRegular() && info.Size() == int64(len(raw)) {
			other, e := os.ReadFile(path)
			if e == nil && bytes.Equal(other, raw) {
				return nil
			}
		}
		return errors.New(tr("已有同名命令，请先手动检查并保留原文件。"))
	}
	if err != nil {
		return err
	}
	_, err = file.Write(raw)
	if err = errors.Join(err, file.Close()); err != nil {
		return errors.Join(err, os.Remove(path))
	}
	return nil
}

func configureCLIPath(executable string, enable, managed bool) (bool, error) {
	bin := filepath.Dir(cliHelper(executable))
	if strings.ContainsAny(bin, ";%") {
		return false, errors.New(tr("安装路径含有PATH不支持的字符。"))
	}
	if enable {
		if err := ensureCLILauncher(executable); err != nil {
			return false, err
		}
	} else if !managed {
		return false, nil
	}
	key, err := registry.OpenKey(registry.CURRENT_USER, "Environment", registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return false, err
	}
	defer key.Close()
	value, kind, err := key.GetStringValue("Path")
	if err != nil && !errors.Is(err, registry.ErrNotExist) {
		return false, err
	}
	next := cliPathChange(value, bin, enable)
	if next == value {
		return enable && managed, nil
	}
	if kind == registry.SZ {
		err = key.SetStringValue("Path", next)
	} else {
		err = key.SetExpandStringValue("Path", next)
	}
	if err != nil {
		return false, err
	}
	environment, _ := windows.UTF16PtrFromString("Environment")
	windows.NewLazySystemDLL("user32.dll").NewProc("SendMessageTimeoutW").Call(0xffff, 0x1a, 0, uintptr(unsafe.Pointer(environment)), 2, 1000, 0)
	return enable, nil
}
