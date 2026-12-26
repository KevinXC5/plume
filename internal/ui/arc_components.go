package ui

import (
	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"
)

// ActionBtnState 描述 Arc 动态过程胶囊按钮的交互状态机：空闲 -> 进行中 -> 成功/失败。
type ActionBtnState int

const (
	ActionIdle ActionBtnState = iota
	ActionPending
	ActionSuccess
	ActionError
)

// ArcActionButtonVariant 定义按钮默认态基调：Primary 为高对比单色胶囊，Secondary 为描边次级胶囊。
type ArcActionButtonVariant int

const (
	ArcBtnPrimary ArcActionButtonVariant = iota
	ArcBtnSecondary
)

// ArcActionButtonSpec 配置一个具备状态过渡动画的 Arc 胶囊按钮。
type ArcActionButtonSpec struct {
	State        *myui.Signal[ActionBtnState]
	Variant      ArcActionButtonVariant
	Height       float32
	PaddingX     float32
	FontSize     float32
	IconSize     float32
	IdleIcon     *myui.SVG
	IdleLabel    string
	IdleLabelFn  func() string // 可选动态默认文案（如「确认发送」）
	PendingLabel string
	SuccessLabel string
	ErrorLabel   string
	Tooltip      string
	OnClick      func()
}

// renderArcActionButton 渲染多状态过渡操作按钮（Idle -> Pending(Spinner) -> Success / Error）：
// 拟物风采用锤子 OS 立体彩色主按键 / 微凸实体次级键帽，简约风采用 Arc 单色高对比胶囊。
// 仅在 Pending 期间挂载 myui.Spinner，结束后立即卸载，保证静置零 CPU 占用。
func renderArcActionButton(spec ArcActionButtonSpec) {
	smartisan := isSmartisanUI()
	height := spec.Height
	if height <= 0 {
		height = 32
	}
	padX := spec.PaddingX
	if padX <= 0 {
		padX = 14
	}
	fontSize := spec.FontSize
	if fontSize <= 0 {
		fontSize = 12.5
	}
	iconSize := spec.IconSize
	if iconSize <= 0 {
		iconSize = 13.5
	}

	stateFn := func() ActionBtnState {
		if spec.State == nil {
			return ActionIdle
		}
		return spec.State.Get()
	}

	isPending := myui.NewMemo(func() bool { return stateFn() == ActionPending })
	isSuccess := myui.NewMemo(func() bool { return stateFn() == ActionSuccess })
	isError := myui.NewMemo(func() bool { return stateFn() == ActionError })
	isIdleWithIcon := myui.NewMemo(func() bool {
		return stateFn() == ActionIdle && spec.IdleIcon != nil
	})
	isHovered := myui.NewSignal(false)

	var btn myui.Element
	if smartisan {
		idleSt := smPrimaryButtonAttr(true, "accent", 8, true)
		if spec.Variant == ArcBtnSecondary {
			idleSt = smButtonAttr(true, 8, true)
		}
		pendingSt := s.Of(
			smPressedAttr(true, 8, smBorder, false),
			s.Opacity(0.72),
		)
		successSt := s.Of(
			s.Radius(8),
			s.Background(colArcSuccessBg),
			s.BorderWidth(1),
			s.BorderColor(colArcSuccessBorder),
			s.Shadow(
				s.BoxShadow{X: 0, Y: 1, Blur: 0, Color: smTagHi, Inset: true},
				s.BoxShadow{X: 0, Y: 1, Blur: 2.5, Color: smCardShadow},
			),
		)
		errorSt := s.Of(
			s.Radius(8),
			s.Background(colArcErrorBg),
			s.BorderWidth(1),
			s.BorderColor(colArcErrorBorder),
			s.Shadow(
				s.BoxShadow{X: 0, Y: 1, Blur: 0, Color: smTagHi, Inset: true},
				s.BoxShadow{X: 0, Y: 1, Blur: 2.5, Color: smCardShadow},
			),
		)

		btn = myui.Row().Style(
			s.Height(height),
			s.Padding(0, padX),
			centerBoth,
			s.Gap(6),
			s.NoShrink(true),
			s.Cursor(func() s.CursorShape {
				if stateFn() == ActionPending {
					return s.CursorProgress
				}
				return s.CursorPointer
			}),
			s.Dynamic(func() s.Attr {
				switch stateFn() {
				case ActionPending:
					return pendingSt
				case ActionSuccess:
					return successSt
				case ActionError:
					return errorSt
				default:
					return idleSt
				}
			}),
			myui.Animate(trMorphBtn),
		).OnClick(func() {
			if spec.State != nil && spec.State.Peek() == ActionPending {
				return
			}
			if spec.OnClick != nil {
				spec.OnClick()
			}
		})
	} else {
		btn = myui.Row().Style(
			s.Height(height),
			s.Padding(0, padX),
			s.Radius(999),
			centerBoth,
			s.Gap(6),
			s.NoShrink(true),
			s.Cursor(func() s.CursorShape {
				if stateFn() == ActionPending {
					return s.CursorProgress
				}
				return s.CursorPointer
			}),
			s.Background(func() s.Color {
				switch stateFn() {
				case ActionPending:
					return colArcPendingBg
				case ActionSuccess:
					return colArcSuccessBg
				case ActionError:
					return colArcErrorBg
				default:
					if isHovered.Get() {
						if spec.Variant == ArcBtnSecondary {
							return colArcSecondaryHover
						}
						return colArcPrimaryHover
					}
					if spec.Variant == ArcBtnSecondary {
						return colArcSecondaryBg
					}
					return colArcPrimaryBg
				}
			}),
			s.BorderWidth(1),
			s.BorderColor(func() s.Color {
				switch stateFn() {
				case ActionPending:
					return s.Transparent
				case ActionSuccess:
					return colArcSuccessBorder
				case ActionError:
					return colArcErrorBorder
				default:
					if spec.Variant == ArcBtnSecondary {
						return colBorderStrong
					}
					return colArcPrimaryBorder
				}
			}),
			s.Shadow(func() s.BoxShadow {
				if stateFn() == ActionIdle && isHovered.Get() {
					if spec.Variant == ArcBtnSecondary {
						return s.BoxShadow{X: 0, Y: 2, Blur: 6, Color: colSecBtnShadow}
					}
					return s.BoxShadow{X: 0, Y: 3, Blur: 10, Color: colPopShadow}
				}
				if stateFn() == ActionIdle {
					return s.BoxShadow{X: 0, Y: 1, Blur: 2, Color: colSecBtnShadow}
				}
				return s.BoxShadow{}
			}),
			s.Hover(s.Scale(1.025), s.Y(-0.5)),
			s.Pressed(s.Scale(0.94), s.Y(0.5)),
			myui.Animate(trMorphBtn),
		).OnHover(func(in bool) {
			isHovered.Set(in)
		}).OnClick(func() {
			if spec.State != nil && spec.State.Peek() == ActionPending {
				return
			}
			if spec.OnClick != nil {
				spec.OnClick()
			}
		})
	}

	if spec.Tooltip != "" {
		btn.Tooltip(spec.Tooltip)
	}

	idleFg := colArcPrimaryFg
	pendingFg := colArcPendingFg
	if smartisan {
		idleFg = s.Hex("#FFFFFF")
		pendingFg = smTextSec
	}
	if spec.Variant == ArcBtnSecondary {
		idleFg = colArcSecondaryFg
		if smartisan {
			idleFg = smText
		}
	}

	btn.Children(func() {
		myui.Show(isIdleWithIcon, func() {
			myui.Icon(spec.IdleIcon).Style(
				s.Width(iconSize),
				s.Height(iconSize),
				s.TextColor(idleFg),
			)
		})
		myui.Show(isPending, func() {
			myui.Spinner().Style(
				s.FontSize(iconSize-2),
				s.TextColor(pendingFg),
			)
		})
		myui.Show(isSuccess, func() {
			myui.Icon(icoCheck).Style(
				s.Width(iconSize),
				s.Height(iconSize),
				s.TextColor(colArcSuccessIcon),
			)
		})
		myui.Show(isError, func() {
			myui.Icon(icoClose).Style(
				s.Width(iconSize),
				s.Height(iconSize),
				s.TextColor(colArcErrorIcon),
			)
		})

		myui.Text(func() string {
			switch stateFn() {
			case ActionPending:
				if spec.PendingLabel != "" {
					return spec.PendingLabel
				}
				return "处理中…"
			case ActionSuccess:
				if spec.SuccessLabel != "" {
					return spec.SuccessLabel
				}
				return "已完成"
			case ActionError:
				if spec.ErrorLabel != "" {
					return spec.ErrorLabel
				}
				return "操作失败"
			default:
				if spec.IdleLabelFn != nil {
					return spec.IdleLabelFn()
				}
				return spec.IdleLabel
			}
		}).Style(
			s.FontSize(fontSize),
			s.FontWeight(s.Medium),
			s.SingleLine(true),
			s.NoShrink(true),
			s.TextColor(func() s.Color {
				switch stateFn() {
				case ActionPending:
					return pendingFg
				case ActionSuccess:
					return colArcSuccessFg
				case ActionError:
					return colArcErrorFg
				default:
					return idleFg
				}
			}),
		)
	})
}

// ArcExpandingAction 定义 Expanding Button Group 中的单个可展开图标操作项。
type ArcExpandingAction struct {
	ID                   string
	ElementLabel         string         // 可选覆盖无障碍/测试 Label（为空时回退 Label）
	Icon                 *myui.SVG
	IconFn               func() *myui.SVG // 可选动态图标（如星标实心/空心）
	IconColorFn          func() s.Color   // 可选动态图标色
	LabelColorFn         func() s.Color   // 可选展开文字自定义色
	IdleBgFn             func() s.Color   // 可选空闲态自定义背景色
	IdleBorderFn         func() s.Color   // 可选空闲态自定义边框色
	HoverBgFn            func() s.Color   // 可选悬停/展开态自定义背景色
	HoverBorderFn        func() s.Color   // 可选悬停/展开态自定义边框色
	HoverFgFn            func() s.Color   // 可选悬停/展开态图标与文字自定义前景色
	IconRotateFn         func() float32   // 可选动态旋转角度（如刷新按钮有界 360° 旋转）
	Label                string
	LabelFn              func() string // 可选动态文案（如「标星 / 已标星」）
	ConfirmLabel         string        // 可选原地确认文案（点击后短暂展开成绿色勾选）
	Tooltip              string        // 可选提示文案（当空间受限无法展开文字时补充语义）
	ExpandedWidth        float32       // 可选覆盖宽度；为 0 时按当前文案字符数精确自适应贴合
	CollapsedWidth       float32       // 可选收起宽度；为 0 时默认 28px
	Danger               bool          // 危险操作（悬停时柔和红调）
	ActiveFn             func() bool   // 可选激活态（如 Popover 已打开或功能已开启）
	KeepExpandedOnActive bool          // 激活态是否保持展宽（用于菜单打开期间维持展开态）
	CanExpandFn          func() bool   // 可选是否允许展宽（窄宽边界时仅保留悬浮高亮与按压回弹）
	VisibleFn            func() bool   // 可选动态显隐（组内条件显示项）
	DisabledFn           func() bool   // 可选禁用态（半透明、不可点击且不展宽）
	BadgeDotFn           func() bool   // 可选右上角状态圆点（如筛选条件生效提示）
	OnClick              func()
	AnchorRef            *myui.Element            // 可选：传出元素引用供 Popover 锚定
	PopoverOpen          *myui.Signal[bool]       // 可选：内联锚定 Popover 开关（适用于带 VisibleFn 条件挂载的按钮）
	PopoverFn            func(panel myui.Element) // 可选：内联锚定 Popover 内容渲染函数
}

// estimateExpandedPillWidth 根据当前可见文案的真实字宽精确计算默认内边距（5px）下的胶囊展开宽度。
func estimateExpandedPillWidth(label string) float32 {
	return estimateExpandedPillWidthWithPad(label, 5)
}

// estimateExpandedPillWidthWithPad 根据当前可见文案的真实字宽与左内边距精确计算胶囊展开宽度，做到不截字也不多留空白。
func estimateExpandedPillWidthWithPad(label string, iconPadX float32) float32 {
	var textW float32
	for _, r := range label {
		switch {
		case r == ' ' || r == '·' || r == '.' || r == ',':
			textW += 3.6
		case r == 'I' || r == 'i' || r == 'l' || r == '|':
			textW += 3.6
		case r == '/':
			textW += 4.6
		case r >= '0' && r <= '9':
			textW += 6.8
		case r <= 0x7F:
			textW += 6.8
		default:
			textW += 11.8
		}
	}
	// 左内边距 iconPadX + 图标 16 + 间距 5 + 文字宽 + 右内边距 7 + 边框 2
	w := 30 + iconPadX + textW
	if w < 50 {
		w = 50
	}
	return w
}

// renderArcSwitch 双风格自适应拨动开关：
// 拟物风使用锤子 OS 标志性 44x24 经典发光蓝灯立体拨动开关；
// 简约风 1:1 复刻 uiarc.dev/r/switch.json 单色按压拉伸开关（均零高负载空转）。
func renderArcSwitch(checked *myui.Signal[bool], onChange func(bool), label ...string) {
	if isSmartisanUI() {
		renderSmartisanSwitch(checked, onChange, label...)
		return
	}
	pressed := myui.NewSignal(false)
	hovered := myui.NewSignal(false)
	el := myui.Row().Style(
		s.Width(42),
		s.Height(24),
		s.Padding(3),
		s.Radius(999),
		s.Align(s.Center),
		s.Cursor(s.CursorPointer),
		s.Background(func() s.Color {
			if checked.Get() {
				return colArcControlOn
			}
			if hovered.Get() {
				return colArcSwitchTrackHov
			}
			return colArcSwitchTrackOff
		}),
		myui.Animate(trSwitch),
	)
	if len(label) > 0 && label[0] != "" {
		el.Label(label[0])
	}
	el.OnPointer(func(ev myui.PointerEvent) {
		switch ev.Kind {
		case myui.PointerPress:
			pressed.Set(true)
		case myui.PointerRelease, myui.PointerCancel:
			pressed.Set(false)
		}
	}).OnHover(func(in bool) {
		hovered.Set(in)
		if !in && pressed.Peek() {
			pressed.Set(false)
		}
	}).OnClick(func() {
		pressed.Set(false)
		onChange(!checked.Peek())
	}).Children(func() {
		myui.Box().Style(
			s.Height(18),
			s.Width(func() s.Length {
				if pressed.Get() {
					return s.Px(23)
				}
				return s.Px(18)
			}),
			s.Radius(999),
			s.Background(func() s.Color {
				if checked.Get() {
					return colArcSwitchThumbOn
				}
				return colArcSwitchThumbOff
			}),
			s.Shadow(
				s.BoxShadow{X: 0, Y: 1, Blur: 2, Color: s.RGBA(0, 0, 0, 0.16)},
				s.BoxShadow{X: 0, Y: 2, Blur: 6, Color: s.RGBA(0, 0, 0, 0.06)},
			),
			s.X(func() float32 {
				on := checked.Get()
				if pressed.Get() {
					if on {
						// 开启态按住向左拉长 5px，右边缘锚定不动
						return 13
					}
					// 关闭态按住向右拉长 5px，左边缘锚定不动
					return 0
				}
				if on {
					return 18
				}
				return 0
			}),
			myui.Animate(trSwitch),
		)
	})
}

// renderArcChip 双风格自适应可勾选小标签：
// 拟物风未选中呈实体微凸物理键帽，选中呈机械按下凹陷锁定态 + 工业蓝描边；
// 简约风对标 uiarc.dev/r/chip-group.json 单色药丸。
func renderArcChip(label string, active func() bool, onClick func()) {
	smartisan := isSmartisanUI()
	isSel := myui.NewMemo(active)
	if smartisan {
		selSt := smPressedAttr(true, 7.5, smBorderStrong, true)
		unselSt := smButtonAttr(true, 7.5, true)
		myui.Row().Style(
			s.Height(28),
			s.Padding(0, 11),
			centerBoth,
			s.Gap(5),
			s.Cursor(s.CursorPointer),
			s.Dynamic(func() s.Attr {
				if isSel.Get() {
					return selSt
				}
				return unselSt
			}),
		).OnClick(onClick).Children(func() {
			myui.Show(isSel, func() {
				myui.Icon(icoCheck).Style(s.Width(11.5), s.Height(11.5), s.TextColor(smAccent), s.NoShrink(true))
			})
			myui.Text(label).Style(
				s.FontSize(12),
				s.FontWeight(func() s.Weight {
					if isSel.Get() {
						return s.Semibold
					}
					return s.Regular
				}),
				s.SingleLine(true),
				s.NoShrink(true),
				s.TextColor(func() s.Color {
					if isSel.Get() {
						return smAccent
					}
					return smTextSec
				}),
			)
		})
		return
	}
	myui.Row().Style(
		s.Height(28),
		s.Padding(0, 11),
		s.Radius(999),
		centerBoth,
		s.Gap(5),
		s.Cursor(s.CursorPointer),
		s.Background(func() s.Color {
			if isSel.Get() {
				return colAccentSoft
			}
			return colCardBg
		}),
		s.BorderWidth(1),
		s.BorderColor(func() s.Color {
			if isSel.Get() {
				return colArcSelBorder
			}
			return colBorder
		}),
		s.Hover(
			s.Background(colNavHover),
			s.Y(-0.5),
			s.Shadow(s.BoxShadow{X: 0, Y: 2, Blur: 5, Color: colSecBtnShadow}),
		),
		s.Pressed(s.Scale(0.94), s.Y(0.5)),
		myui.Animate(trTactile),
	).OnClick(onClick).Children(func() {
		myui.Show(isSel, func() {
			myui.Icon(icoCheck).Style(s.Width(11.5), s.Height(11.5), s.TextColor(colArcSelFg), s.NoShrink(true))
		})
		myui.Text(label).Style(
			s.FontSize(12),
			s.FontWeight(func() s.Weight {
				if isSel.Get() {
					return s.Medium
				}
				return s.Regular
			}),
			s.SingleLine(true),
			s.NoShrink(true),
			s.TextColor(func() s.Color {
				if isSel.Get() {
					return colArcSelFg
				}
				return colTextSecondary
			}),
		)
	})
}

// renderArcExpandingButtonGroup 渲染对标 uiarc.dev/components/expanding-button-group 的胶囊按钮组：
// 悬停某一项时平滑展宽并渐显文字，右侧相邻图标随之自然右移；支持点击后的原地绿色确认态、激活态高亮与图标微动效。
func renderArcExpandingButtonGroup(
	hoveredSig *myui.Signal[string],
	confirmSig *myui.Signal[string],
	items []ArcExpandingAction,
) {
	renderArcExpandingButtonGroupSized(hoveredSig, confirmSig, 24, 14, 11.5, 2, items)
}

// renderArcCompactExpandingButtonGroup 渲染紧凑版可展开胶囊按钮组（总高约 26px），适配分组标题、多选栏与卡片右上角操作区。
func renderArcCompactExpandingButtonGroup(
	hoveredSig *myui.Signal[string],
	confirmSig *myui.Signal[string],
	items []ArcExpandingAction,
) {
	renderArcExpandingButtonGroupSized(hoveredSig, confirmSig, 20, 12.5, 11, 2, items)
}

// renderDialogCloseBtn 渲染全应用弹窗统一右上角关闭按钮：
// 拟物风使用实体微凸小物理方键；简约风使用悬浮圆胶囊，悬停 × 图标均微旋 90°。
func renderDialogCloseBtn(onClick func()) {
	smartisan := isSmartisanUI()
	textPri := uiTextPrimaryCol()
	textMuted := uiTextMutedCol()
	hovered := myui.NewSignal(false)
	var btn myui.Element
	if smartisan {
		btn = myui.Row().Label("关闭").Style(
			s.Width(28), s.Height(28), centerBoth,
			s.Cursor(s.CursorPointer),
			smButtonAttr(true, 7, true),
		)
	} else {
		btn = myui.Row().Label("关闭").Style(
			s.Width(28), s.Height(28), s.Radius(999), centerBoth,
			s.Cursor(s.CursorPointer),
			s.Background(func() s.Color {
				if hovered.Get() {
					return colExpandPillBg
				}
				return s.Transparent
			}),
			s.BorderWidth(1),
			s.BorderColor(func() s.Color {
				if hovered.Get() {
					return colExpandPillBorder
				}
				return s.Transparent
			}),
			s.Shadow(func() s.BoxShadow {
				if hovered.Get() {
					return s.BoxShadow{X: 0, Y: 1, Blur: 3, Color: colSecBtnShadow}
				}
				return s.BoxShadow{}
			}),
			s.Hover(s.Scale(1.06)),
			s.Pressed(s.Scale(0.92)),
			myui.Animate(trTactile),
		)
	}
	btn.OnHover(func(in bool) {
		hovered.Set(in)
	}).OnClick(onClick).Children(func() {
		myui.Icon(icoClose).Style(
			s.Width(14), s.Height(14),
			s.TextColor(func() s.Color {
				if hovered.Get() {
					return textPri
				}
				return textMuted
			}),
			s.Rotate(func() float32 {
				if hovered.Get() {
					return 90
				}
				return 0
			}),
			myui.Animate(trTactile),
		)
	})
}

// renderArcStandaloneExpandingPill 渲染无外层轨道的独立可展开胶囊按钮，静置为紧凑圆角图标，悬停平滑展宽渐显文字。
func renderArcStandaloneExpandingPill(item ArcExpandingAction, height float32, idleBordered bool) {
	if height <= 0 {
		height = 24
	}
	if item.ID == "" {
		item.ID = "pill"
	}
	if item.CollapsedWidth <= 0 {
		item.CollapsedWidth = height
	}
	iconSize := float32(13)
	fontSize := float32(11.5)
	if height <= 22 {
		iconSize = 12.5
		fontSize = 11
	} else if height >= 28 {
		iconSize = 13.5
		fontSize = 12
	}
	hoveredSig := myui.NewSignal("")
	renderArcExpandingButtonItem(hoveredSig, nil, height, iconSize, fontSize, idleBordered, item)
}

func renderArcExpandingButtonGroupSized(
	hoveredSig *myui.Signal[string],
	confirmSig *myui.Signal[string],
	itemHeight, iconSize, fontSize, trackPad float32,
	items []ArcExpandingAction,
) {
	smartisan := isSmartisanUI()
	if hoveredSig == nil {
		hoveredSig = myui.NewSignal("")
	}
	trackAttr := s.Of(
		s.Padding(trackPad),
		s.Radius(999),
		s.Background(colExpandTrackBg),
		s.BorderWidth(1),
		s.BorderColor(colBorder),
	)
	if smartisan {
		trackAttr = s.Of(
			s.Padding(trackPad),
			smWellAttr(true, 8.5),
		)
	}
	myui.Row().Style(
		trackAttr,
		s.Align(s.Center),
		s.Gap(2),
		s.NoShrink(true),
	).OnHover(func(in bool) {
		if !in {
			hoveredSig.Set("")
		}
	}).Children(func() {
		for _, rawItem := range items {
			item := rawItem
			if item.VisibleFn != nil {
				vis := myui.NewMemo(item.VisibleFn)
				myui.Show(vis, func() {
					renderArcExpandingButtonItem(hoveredSig, confirmSig, itemHeight, iconSize, fontSize, false, item)
				})
				continue
			}
			renderArcExpandingButtonItem(hoveredSig, confirmSig, itemHeight, iconSize, fontSize, false, item)
		}
	})
}

func renderArcExpandingButtonItem(
	hoveredSig *myui.Signal[string],
	confirmSig *myui.Signal[string],
	itemHeight, iconSize, fontSize float32,
	idleBordered bool,
	item ArcExpandingAction,
) {
	collapsedW := item.CollapsedWidth
	if collapsedW <= 0 {
		if itemHeight <= 20 {
			collapsedW = 24
		} else {
			collapsedW = 28
		}
	}
	iconBoxSize := float32(16)
	if itemHeight <= 20 {
		iconBoxSize = 14
	}
	// 按收起态宽度精确居中图标，展开时左内边距不变，确保图标纹丝不动、零水平抖动
	iconPadX := (collapsedW - 2 - iconBoxSize) / 2
	if iconPadX < 3 {
		iconPadX = 3
	}
	isDisabled := myui.NewMemo(func() bool {
		return item.DisabledFn != nil && item.DisabledFn()
	})
	isConfirm := myui.NewMemo(func() bool {
		return confirmSig != nil && item.ConfirmLabel != "" && confirmSig.Get() == item.ID
	})
	isActive := myui.NewMemo(func() bool {
		return item.ActiveFn != nil && item.ActiveFn()
	})
	isHighlighted := myui.NewMemo(func() bool {
		if isDisabled.Get() {
			return false
		}
		return isConfirm.Get() || hoveredSig.Get() == item.ID || isActive.Get()
	})
	isExpanded := myui.NewMemo(func() bool {
		if isDisabled.Get() {
			return false
		}
		if item.CanExpandFn != nil && !item.CanExpandFn() {
			return false
		}
		return isConfirm.Get() || hoveredSig.Get() == item.ID || (item.KeepExpandedOnActive && isActive.Get())
	})
	currentLabel := func() string {
		if isConfirm.Get() {
			return item.ConfirmLabel
		}
		if item.LabelFn != nil {
			return item.LabelFn()
		}
		return item.Label
	}
	smartisan := isSmartisanUI()
	elLabel := item.Label
	if item.ElementLabel != "" {
		elLabel = item.ElementLabel
	}

	var surfaceAttr s.Attr
	if smartisan {
		const itemR float32 = 6.5
		confirmSt := s.Of(
			s.Radius(itemR),
			s.Background(colArcSuccessBg),
			s.BorderWidth(1),
			s.BorderColor(colArcSuccessBorder),
			s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 0, Color: smTagHi, Inset: true}),
		)
		activeSt := smPressedAttr(true, itemR, smBorderStrong, false)
		hoverSt := smButtonAttr(true, itemR, false)
		if item.Danger {
			hoverSt = s.Of(
				smButtonAttr(true, itemR, false),
				s.BorderColor(colArcErrorBorder),
			)
		}
		idleSt := s.Of(
			s.Radius(itemR),
			s.Background(s.Transparent),
			s.BorderWidth(1),
			s.BorderColor(s.Transparent),
			s.Shadow(s.BoxShadow{}),
		)
		if idleBordered {
			idleSt = smButtonAttr(true, itemR, false)
		}
		surfaceAttr = s.Dynamic(func() s.Attr {
			if isConfirm.Get() {
				return confirmSt
			}
			if isActive.Get() {
				return activeSt
			}
			if isHighlighted.Get() {
				return hoverSt
			}
			return idleSt
		})
	} else {
		surfaceAttr = s.Of(
			s.Radius(999),
			s.Background(func() s.Color {
				if isConfirm.Get() {
					return colArcSuccessBg
				}
				if isHighlighted.Get() {
					if item.HoverBgFn != nil {
						return item.HoverBgFn()
					}
					if item.Danger {
						return colDangerSoft
					}
					return colExpandPillBg
				}
				if item.IdleBgFn != nil {
					return item.IdleBgFn()
				}
				if idleBordered {
					return colSecBtnBg
				}
				return s.Transparent
			}),
			s.BorderWidth(1),
			s.BorderColor(func() s.Color {
				if isConfirm.Get() {
					return colArcSuccessBorder
				}
				if isHighlighted.Get() {
					if item.HoverBorderFn != nil {
						return item.HoverBorderFn()
					}
					if item.Danger {
						return colArcErrorBorder
					}
					return colExpandPillBorder
				}
				if item.IdleBorderFn != nil {
					return item.IdleBorderFn()
				}
				if idleBordered {
					return colBorder
				}
				return s.Transparent
			}),
			s.Shadow(func() s.BoxShadow {
				if isHighlighted.Get() && !isConfirm.Get() {
					return s.BoxShadow{X: 0, Y: 1, Blur: 3, Color: colSecBtnShadow}
				}
				if idleBordered && !isConfirm.Get() {
					return s.BoxShadow{X: 0, Y: 1, Blur: 2, Color: colSecBtnShadow}
				}
				return s.BoxShadow{}
			}),
		)
	}

	el := myui.Row().Label(elLabel).Style(
		s.Height(itemHeight),
		s.Width(func() s.Length {
			if isExpanded.Get() {
				if item.ExpandedWidth > 0 && !isConfirm.Get() {
					return s.Px(item.ExpandedWidth)
				}
				return s.Px(estimateExpandedPillWidthWithPad(currentLabel(), iconPadX))
			}
			return s.Px(collapsedW)
		}),
		s.Padding(0, iconPadX),
		s.Align(s.Center),
		s.Justify(s.Start),
		s.Overflow(s.Clip),
		s.NoShrink(true),
		s.Cursor(func() s.CursorShape {
			if isDisabled.Get() {
				return s.CursorDefault
			}
			return s.CursorPointer
		}),
		s.Opacity(func() float32 {
			if isDisabled.Get() {
				return 0.42
			}
			return 1
		}),
		surfaceAttr,
		s.Pressed(s.Scale(0.93)),
		myui.Animate(trExpandBtn),
	).OnHover(func(in bool) {
		if in && !isDisabled.Peek() {
			hoveredSig.Set(item.ID)
		} else if hoveredSig.Peek() == item.ID {
			hoveredSig.Set("")
		}
	}).OnClick(func() {
		if isDisabled.Peek() {
			return
		}
		if item.OnClick != nil {
			item.OnClick()
		}
	})

	if item.Tooltip != "" {
		el.Tooltip(item.Tooltip)
	}

	el.Children(func() {
		myui.Box().Style(s.Width(iconBoxSize), s.Height(iconBoxSize), s.NoShrink(true)).Children(func() {
			myui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), centerBoth).Children(func() {
				iconAttrs := []s.Attr{
					s.Width(iconSize),
					s.Height(iconSize),
					s.TextColor(func() s.Color {
						if isConfirm.Get() {
							return colArcSuccessIcon
						}
						if isHighlighted.Get() && item.HoverFgFn != nil {
							return item.HoverFgFn()
						}
						if item.Danger && isHighlighted.Get() {
							return colAccentRed
						}
						if item.IconColorFn != nil {
							return item.IconColorFn()
						}
						if isHighlighted.Get() {
							return colTextPrimary
						}
						return colTextSecondary
					}),
				}
				if item.IconRotateFn != nil {
					iconAttrs = append(iconAttrs, s.Rotate(item.IconRotateFn), myui.Animate(trSpin))
				}
				myui.Icon(func() *myui.SVG {
					if isConfirm.Get() {
						return icoCheck
					}
					if item.IconFn != nil {
						return item.IconFn()
					}
					return item.Icon
				}).Style(iconAttrs...)
			})
			if item.BadgeDotFn != nil {
				hasDot := myui.NewMemo(item.BadgeDotFn)
				myui.Show(hasDot, func() {
					myui.Box().Style(
						s.Position(s.Absolute),
						s.Top(-1), s.Right(-1),
						s.Width(5.5), s.Height(5.5),
						s.Radius(3),
						s.Background(colAccentBlue),
					)
				})
			}
		})

		myui.Box().Style(
			s.Padding(0, 0, 0, 5),
			s.NoShrink(true),
			s.Opacity(func() float32 {
				if isExpanded.Get() {
					return 1
				}
				return 0
			}),
			s.X(func() float32 {
				if isExpanded.Get() {
					return 0
				}
				return -3
			}),
			myui.Animate(trExpandBtn),
		).Children(func() {
			myui.Text(func() string {
				if isConfirm.Get() {
					return item.ConfirmLabel
				}
				if item.LabelFn != nil {
					return item.LabelFn()
				}
				return item.Label
			}).Style(
				s.FontSize(fontSize),
				s.FontWeight(s.Medium),
				s.SingleLine(true),
				s.NoShrink(true),
				s.TextColor(func() s.Color {
					if isConfirm.Get() {
						return colArcSuccessFg
					}
					if isHighlighted.Get() && item.HoverFgFn != nil {
						return item.HoverFgFn()
					}
					if item.LabelColorFn != nil {
						return item.LabelColorFn()
					}
					if item.Danger {
						return colAccentRed
					}
					return colTextPrimary
				}),
			)
		})
	})
	if item.AnchorRef != nil {
		*item.AnchorRef = el
	}
	if item.PopoverOpen != nil && item.PopoverFn != nil {
		myui.Popover(el, item.PopoverOpen, item.PopoverFn)
	}
}
