# Plume · MyGo 1.0 原生桌面邮件客户端原型

本目录为 Plume 早期的独立 UI 交互原型工程（正式桌面客户端主程序位于仓库根目录 `cmd/plume`），基于 `github.com/egoist/mygo@v1.0.0-beta.2`（纯 Go 零 CGO、`CGO_ENABLED=0`）构建，1:1 对照 [final-arc-ui.png](../design/exports/final-arc-ui.png) 与 [plume.pen](../design/plume.pen) 还原 **Arc UI**（`uiarc.dev` 风格）三栏界面与微交互动效。

## 快速运行

```bash
cd proto

# 从源码直接运行（无需 C 编译器）
CGO_ENABLED=0 go run .

# 以深色模式启动
CGO_ENABLED=0 go run . --dark

# 或先构建本地二进制再运行
CGO_ENABLED=0 go build -o ./bin/Plume . && ./bin/Plume
```

## 内置动效与交互体验点

- **Magic Move 物理弹簧滑移**：
  - 点击中栏账号分段控件（`全部 / 工作 / 个人 / iCloud`），白色选中滑块沿同心圆角轨道弹簧平移；
  - 点击左栏快捷视图或子文件夹，白色浮卡随选中项丝滑飞跃。
- **Arc UI 触感按压回弹**：
  - 左上纯墨黑 **Split Button**「写邮件」（左侧点开撰写弹窗、右侧下拉弹出模板 Popover）、刷新图标 360° 旋转、全部次级按钮按压均带微缩放回弹。
- **AI 摘要与快捷回复弹簧抽屉**：
  - 点击右上角「**AI 摘要**」平滑展开当前邮件的要点与建议回复芯片；点任意芯片直接在底部滑出快捷回复框并自动填入文案（`⌘ + Enter` 发送）。
- **可拖拽三栏布局**：
  - 拖动左右分割线自由调整三栏宽度，双击分割线自动复位默认比例（`236px` / `364px`）。
- **零重建深浅色切换与 `⌘K` 命令面板**：
  - 按 `⌘ + ⇧ + D` 或点左栏底角切换浅/深色外观（`s.LightDark` 零视图树重建）；
  - 按 `⌘ + K` 打开原生命令面板搜索邮件或执行动作；`⌘ + N` 新建邮件；`⌘ + R` 刷新收件箱。
- **可撤销定制 Toast**：
  - 归档、删除或点击「立即聚合」均会弹出 Arc 风格底部胶囊通知，支持一键「撤销」。
