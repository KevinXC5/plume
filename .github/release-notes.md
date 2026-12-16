## 下载与安装

- **macOS**（Apple Silicon / M 系列）：下载 `plume-*-arm64.dmg`，打开后将 `Plume.app` 拖入「应用程序」文件夹即可运行；原生适配 macOS 浅色与深色双形态应用图标，随系统外观自动切换。
- **macOS**（Intel / x64）：下载 `plume-*-amd64.dmg`，打开后拖入「应用程序」文件夹运行。
- **Windows**（x64）：下载 `plume-setup-*-amd64.exe` 安装运行。
- **自动静默增量更新**：从正式安装包运行后，启动与每 5 分钟会自动检测新版本并在后台静默下载 **Ed25519 签名二进制增量补丁**（`.delta`），安装就绪后在窗口右下角以悬浮卡片提示一键「立即重启更新」，无需手动重新下载整包；也可在「设置 → 关于」中自由选择自动更新并重启、自动静默下载、仅检测提醒或手动检查。
- **自定义邮箱**可分别设置 IMAP 和 SMTP 的加密方式。建议保留默认的 SSL/TLS。仅在可信网络中按需选择不加密，以免密码和邮件内容被截获。
- 可通过 `checksums.txt` 核验所有安装包、归档与增量补丁的 SHA-256 校验和。

当前安装包未配置 Apple Developer ID 公证及 Windows Authenticode 签名，首次运行时系统可能提示未知来源；macOS 可在「系统设置 → 隐私与安全性」中点击「仍要打开」或执行 `xattr -dr com.apple.quarantine "/Applications/Plume.app"`。
