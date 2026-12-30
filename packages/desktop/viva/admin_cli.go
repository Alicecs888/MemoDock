package main

import (
	"errors"
	"memodock/desktop/backend"
	"os"
	"os/exec"
	"runtime"
	"strings"

	"github.com/vivaui/viva/ui"
)

type cliStatus struct {
	enabled             bool
	path, hint, command string
}

func sameCLIApp(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func checkCLI(dir string) cliStatus {
	state, err := backend.ReadCLIInstallation(dir)
	if err != nil {
		return cliStatus{hint: err.Error()}
	}
	status := cliStatus{enabled: state.Executable != ""}
	if !status.enabled {
		status.hint = tr("启用后，可信的本机程序可读取项目历史并提交待审核记忆。")
		return status
	}
	executable, err := os.Executable()
	if err != nil {
		status.hint = tr("无法定位桌面程序")
		return status
	}
	status.path = cliHelper(state.Executable)
	if !sameCLIApp(state.Executable, executable) {
		status.hint = tr("CLI由另一份安装管理。若已移动应用，请修复入口。")
		return status
	}
	info, err := os.Lstat(status.path)
	if err != nil || !info.Mode().IsRegular() || (runtime.GOOS == "darwin" && info.Mode()&0111 == 0) {
		status.hint = tr("未找到可用的CLI，请修复入口。")
		return status
	}
	// 绝对路径不受PATH中同名命令影响，在当前终端中按平台转义。
	status.command = terminalQuote(executable) + " --agent-cli status"
	if runtime.GOOS == "windows" {
		status.command = "& " + terminalQuote(status.path) + " status"
	}
	found, err := exec.LookPath("memodock")
	if err != nil {
		status.hint = tr(cliPathHint)
		return status
	}
	target, err := os.Stat(found)
	if err != nil || !os.SameFile(info, target) {
		status.hint = tr("检测到其他同名命令。请核对PATH或复制完整命令。")
	}
	return status
}

func uninstallCLI() error {
	location, err := backend.OpenLocation()
	if err != nil {
		return err
	}
	defer location.Close()
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	return setCLI(location.Directory, executable, false)
}

func setCLI(dir, executable string, enabled bool) error {
	state, err := backend.ReadCLIInstallation(dir)
	if err != nil {
		return err
	}
	if !enabled {
		if !sameCLIApp(state.Executable, executable) {
			return nil
		}
		if err := (backend.CLIInstallation{}).Save(dir); err != nil {
			return err
		}
		if state.Managed {
			_, err = configureCLIPath(executable, false, true)
		}
		return err
	}
	if state.Executable != "" && !sameCLIApp(state.Executable, executable) {
		if _, err = os.Lstat(state.Executable); !os.IsNotExist(err) {
			return errors.New(tr("请先在原安装中禁用CLI。"))
		}
		// 移动应用后，只能接管本资料库创建且已失效的命令。
		if state.Managed {
			if _, err = configureCLIPath(state.Executable, false, true); err != nil {
				return err
			}
		}
		state.Managed = false
	}
	owned, err := configureCLIPath(executable, true, state.Managed)
	if err != nil {
		return err
	}
	next := backend.CLIInstallation{Executable: executable, Managed: owned}
	if state == next {
		return nil
	}
	if err := next.Save(dir); err != nil {
		if owned && !state.Managed {
			_, undo := configureCLIPath(executable, false, true)
			return errors.Join(err, undo)
		}
		return err
	}
	return nil
}

func (m *model) cliSettings() {
	status := &m.adminState.settings.cli
	refresh := func() {
		*status = checkCLI(m.service.DataDir)
		m.adminState.settings.cliInstructions.refresh()
	}
	change := func(enable bool) {
		exe, err := os.Executable()
		if err == nil {
			err = setCLI(m.service.DataDir, exe, enable)
		}
		refresh()
		if err != nil {
			m.notice(err.Error())
			return
		}
		if enable {
			m.notice(tr(cliPathHint))
		} else {
			if status.enabled {
				m.notice(tr("请先在原安装中禁用CLI。"))
			} else {
				m.notice(tr("CLI 已禁用"))
			}
		}
	}
	adminGroup(tr("命令行工具 CLI"), func() {
		adminLine(func() {
			label := tr("CLI 未启用")
			if status.enabled {
				label = tr("CLI 已启用")
			}
			adminCaption(label, status.hint)
			enabled := status.enabled
			if ui.Switch(&enabled, "").Label(tr("启用 CLI")).Changed() {
				if enabled {
					m.confirm(tr("启用 CLI？"), tr(cliInstallHint), func() { change(true) })
				} else {
					change(false)
				}
			}
		})
		if status.enabled {
			adminHint(status.path)
			if m.adminState.config.RequirePairingToken {
				adminHint(tr("严格配对已开启，调用时需要 MEMODOCK_TOKEN。"))
			}
		}
		adminLine(func() {
			if ui.Button(tr("检测环境")).Small().Height(28).Outline().Clicked() {
				refresh()
				if status.hint == "" {
					m.notice(tr("CLI 已就绪"))
				}
			}
			if status.enabled {
				if ui.Button(tr("修复入口")).Small().Height(28).Outline().Clicked() {
					m.confirm(tr("修复入口？"), tr(cliInstallHint), func() { change(true) })
				}
				if ui.Button(tr("复制命令")).Small().Height(28).Outline().Disabled(status.command == "").Clicked() {
					m.adminCopy(status.command)
				}
			}
		})
		m.cliInstructionsSettings(status.enabled)
	})
}
