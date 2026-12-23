; Plume Windows 安装器扩展钩子（由 mygo.json windows.installerInclude 引入）
; 职责：
; 1. 安装阶段保持默认关闭原则，不自动创建 plume.cmd 也不修改用户 PATH（由应用「设置 → AI 助手 → 本地 CLI」按需托管）
; 2. 卸载阶段兜底清理可能存在的 plume.cmd 并从当前用户 PATH（HKCU\Environment）移除 $INSTDIR，确保零残留

!macro customInstall
  ; 默认不自动注册 CLI，避免未开启本地 CLI 时暴露入口
!macroend

!macro customUnInstall
  Delete "$INSTDIR\plume.cmd"

  StrCpy $1 "$WINDIR\Sysnative\WindowsPowerShell\v1.0\powershell.exe"
  IfFileExists $1 +2
  StrCpy $1 "$SYSDIR\WindowsPowerShell\v1.0\powershell.exe"
  IfFileExists $1 0 plume_path_uninstall_done
  InitPluginsDir
  FileOpen $2 "$PLUGINSDIR\plume-rm-path.ps1" w
  FileWrite $2 "$$d = $$env:PLUME_INSTDIR.TrimEnd('\')$\r$\n"
  FileWrite $2 "$$p = [Environment]::GetEnvironmentVariable('Path', 'User')$\r$\n"
  FileWrite $2 "if ($$p) {$\r$\n"
  FileWrite $2 "  $$items = @($$p -split ';' | Where-Object { $$_.Trim() -ne '' -and $$_.Trim().TrimEnd('\') -ine $$d })$\r$\n"
  FileWrite $2 "  [Environment]::SetEnvironmentVariable('Path', ($$items -join ';'), 'User')$\r$\n"
  FileWrite $2 "}$\r$\n"
  FileClose $2
  System::Call 'Kernel32::SetEnvironmentVariable(t "PLUME_INSTDIR", t "$INSTDIR")'
  nsExec::Exec '"$1" -NoProfile -NonInteractive -ExecutionPolicy Bypass -File "$PLUGINSDIR\plume-rm-path.ps1"'
  Pop $2
  plume_path_uninstall_done:
!macroend
