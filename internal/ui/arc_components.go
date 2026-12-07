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

// renderArcActionButton 渲染 Arc UI 风格多状态过渡胶囊按钮（Idle -> Pending(Spinner) -> Success / Error）。
// 仅在 Pending 期间挂载 myui.Spinner，结束后立即卸载，保证静置零 CPU 占用。
func renderArcActionButton(spec ArcActionButtonSpec) {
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

	btn := myui.Row().Style(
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
		s.Pressed(s.Scale(0.96)),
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

	if spec.Tooltip != "" {
		btn.Tooltip(spec.Tooltip)
	}

	btn.Children(func() {
		myui.Show(isIdleWithIcon, func() {
			myui.Icon(spec.IdleIcon).Style(
				s.Width(iconSize),
				s.Height(iconSize),
				s.TextColor(func() s.Color {
					if spec.Variant == ArcBtnSecondary {
						return colArcSecondaryFg
					}
					return colArcPrimaryFg
				}),
			)
		})
		myui.Show(isPending, func() {
			myui.Spinner().Style(
				s.FontSize(iconSize-2),
				s.TextColor(colArcPendingFg),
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
					return colArcPendingFg
				case ActionSuccess:
					return colArcSuccessFg
				case ActionError:
					return colArcErrorFg
				default:
					if spec.Variant == ArcBtnSecondary {
						return colArcSecondaryFg
					}
					return colArcPrimaryFg
				}
			}),
		)
	})
}

// ArcExpandingAction 定义 Expanding Button Group 中的单个可展开图标操作项。
type ArcExpandingAction struct {
	ID            string
	Icon          *myui.SVG
	IconFn        func() *myui.SVG // 可选动态图标（如星标实心/空心）
	IconColorFn   func() s.Color   // 可选动态图标色
	Label         string
	LabelFn       func() string // 可选动态文案（如「标星 / 已标星」）
	ConfirmLabel  string        // 可选原地确认文案（点击后短暂展开成绿色勾选）
	ExpandedWidth float32       // 可选覆盖宽度；为 0 时按当前文案字符数精确自适应贴合
	Danger        bool          // 危险操作（悬停时柔和红调）
	OnClick       func()
	AnchorRef     *myui.Element // 可选：传出元素引用供 Popover 锚定
}

// estimateExpandedPillWidth 根据当前可见文案的真实字宽精确计算胶囊展开宽度，做到不截字也不多留空白。
func estimateExpandedPillWidth(label string) float32 {
	var textW float32
	for _, r := range label {
		if r <= 0x7F {
			textW += 7.2
		} else {
			textW += 12.2
		}
	}
	// 左内边距 7 + 图标 16 + 间距 6 + 文字宽 + 右内边距 11 + 边框 2
	w := 42 + textW
	if w < 56 {
		w = 56
	}
	return w
}

// renderArcSwitch 1:1 复刻 uiarc.dev/r/switch.json：
// 42x24 单色黑白轨道 + 18px 圆球，按住时圆球向移动方向微拉伸 5px，松手临界阻尼丝滑到位（零高负载空转）。
func renderArcSwitch(checked *myui.Signal[bool], onChange func(bool)) {
	pressed := myui.NewSignal(false)
	hovered := myui.NewSignal(false)
	myui.Row().Style(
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
	).OnPointer(func(ev myui.PointerEvent) {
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

// renderArcChip 1:1 对标 uiarc.dev/r/chip-group.json：
// 单色柔和微透选中底色 + 炭黑/亮白描边 + 选中态优雅浮现勾选图标。
func renderArcChip(label string, active func() bool, onClick func()) {
	isSel := myui.NewMemo(active)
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
		s.Hover(s.Background(colNavHover)),
		s.Pressed(s.Scale(0.97)),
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
// 悬停某一项时平滑展宽并渐显文字，右侧相邻图标随之自然右移；支持点击后的原地绿色确认态。
func renderArcExpandingButtonGroup(
	hoveredSig *myui.Signal[string],
	confirmSig *myui.Signal[string],
	items []ArcExpandingAction,
) {
	myui.Row().Style(
		s.Padding(3),
		s.Radius(999),
		s.Background(colExpandTrackBg),
		s.BorderWidth(1),
		s.BorderColor(colBorder),
		s.Align(s.Center),
		s.Gap(2),
	).OnHover(func(in bool) {
		if !in {
			hoveredSig.Set("")
		}
	}).Children(func() {
		for _, rawItem := range items {
			item := rawItem
			isConfirm := myui.NewMemo(func() bool {
				return confirmSig != nil && item.ConfirmLabel != "" && confirmSig.Get() == item.ID
			})
			isExpanded := myui.NewMemo(func() bool {
				return isConfirm.Get() || hoveredSig.Get() == item.ID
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

			el := myui.Row().Label(item.Label).Style(
				s.Height(28),
				s.Width(func() s.Length {
					if isExpanded.Get() {
						if item.ExpandedWidth > 0 {
							return s.Px(item.ExpandedWidth)
						}
						return s.Px(estimateExpandedPillWidth(currentLabel()))
					}
					return s.Px(30)
				}),
				s.Padding(0, 7),
				s.Radius(999),
				s.Align(s.Center),
				s.Justify(s.Start),
				s.Overflow(s.Clip),
				s.Cursor(s.CursorPointer),
				s.Background(func() s.Color {
					if isConfirm.Get() {
						return colArcSuccessBg
					}
					if isExpanded.Get() {
						if item.Danger {
							return colDangerSoft
						}
						return colExpandPillBg
					}
					return s.Transparent
				}),
				s.BorderWidth(1),
				s.BorderColor(func() s.Color {
					if isConfirm.Get() {
						return colArcSuccessBorder
					}
					if isExpanded.Get() {
						if item.Danger {
							return colArcErrorBorder
						}
						return colExpandPillBorder
					}
					return s.Transparent
				}),
				s.Shadow(func() s.BoxShadow {
					if isExpanded.Get() && !isConfirm.Get() {
						return s.BoxShadow{X: 0, Y: 1, Blur: 3, Color: colSecBtnShadow}
					}
					return s.BoxShadow{}
				}),
				s.Pressed(s.Scale(0.95)),
				myui.Animate(trExpandBtn),
			).OnHover(func(in bool) {
				if in {
					hoveredSig.Set(item.ID)
				} else if hoveredSig.Peek() == item.ID {
					hoveredSig.Set("")
				}
			}).OnClick(func() {
				if item.OnClick != nil {
					item.OnClick()
				}
			}).Children(func() {
				myui.Row().Style(s.Width(16), s.Height(16), centerBoth, s.NoShrink(true)).Children(func() {
					myui.Icon(func() *myui.SVG {
						if isConfirm.Get() {
							return icoCheck
						}
						if item.IconFn != nil {
							return item.IconFn()
						}
						return item.Icon
					}).Style(
						s.Width(14.5),
						s.Height(14.5),
						s.TextColor(func() s.Color {
							if isConfirm.Get() {
								return colArcSuccessIcon
							}
							if item.Danger && isExpanded.Get() {
								return colAccentRed
							}
							if item.IconColorFn != nil {
								return item.IconColorFn()
							}
							if isExpanded.Get() {
								return colTextPrimary
							}
							return colTextSecondary
						}),
					)
				})

				myui.Box().Style(
					s.Padding(0, 0, 0, 6),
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
						s.FontSize(12),
						s.FontWeight(s.Medium),
						s.SingleLine(true),
						s.NoShrink(true),
						s.TextColor(func() s.Color {
							if isConfirm.Get() {
								return colArcSuccessFg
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
		}
	})
}
