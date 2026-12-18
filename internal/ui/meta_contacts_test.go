package ui

import (
	"fmt"
	"math"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"github.com/KevinXC5/plume/internal/mail"
)

func TestMetaContactsScrollIntegerRows(t *testing.T) {
	cases := []struct {
		name      string
		smartisan bool
		dark      bool
		contacts  []string
	}{
		{
			name:      "standard-light-zh",
			smartisan: false,
			dark:      false,
			contacts: func() []string {
				out := make([]string, 0, 24)
				for i := 1; i <= 24; i++ {
					out = append(out, fmt.Sprintf("综合保障部门%02d <dept%02d@example.org>", i, i))
				}
				return out
			}(),
		},
		{
			name:      "smartisan-light-zh",
			smartisan: true,
			dark:      false,
			contacts: func() []string {
				out := make([]string, 0, 24)
				for i := 1; i <= 24; i++ {
					out = append(out, fmt.Sprintf("综合保障部门%02d <dept%02d@example.org>", i, i))
				}
				return out
			}(),
		},
		{
			name:      "standard-dark-en",
			smartisan: false,
			dark:      true,
			contacts: func() []string {
				out := make([]string, 0, 24)
				for i := 1; i <= 24; i++ {
					out = append(out, fmt.Sprintf("Engineering Team %02d <eng%02d@example.org>", i, i))
				}
				return out
			}(),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := NewMailModel(nil, true)
			m.metaExpanded.Set(true)
			m.darkMode.Set(tc.dark)
			if tc.smartisan {
				m.uiStyle.Set("smartisan")
			} else {
				m.uiStyle.Set("standard")
			}

			msg := mail.Message{
				ID:        "demo:many-recipients-" + tc.name,
				AccountID: "demo-work",
				FromName:  "行政办公室",
				FromEmail: "office@example.org",
				To:        tc.contacts,
				Subject:   "活动预告测试",
				BodyText:  "正文内容测试",
				Date:      time.Now(),
			}
			m.messages.Set([]mail.Message{msg})
			m.filteredMessages.Set([]mail.Message{msg})
			m.selectedID.Set(msg.ID)
			m.selectedMessage.Set(&msg)

			tt := myui.NewTester(BuildAppView(m), 1440, 900)
			tt.SetScale(2)
			tt.Advance(400 * time.Millisecond)
			assertZeroSignalViolations(t, tt)

			// 收集按 Y 分组的联系人行（每行取文本中心 Y）
			var rowYs []float32
			for _, raw := range tc.contacts {
				name := extractDisplayName(raw)
				r, found := tt.Find(name)
				if !found {
					t.Fatalf("未找到联系人节点 %q", name)
				}
				if len(rowYs) == 0 || math.Abs(float64(r.Y-rowYs[len(rowYs)-1])) > 1.0 {
					rowYs = append(rowYs, r.Y)
				}
			}
			if len(rowYs) <= metaContactsMaxVisibleRows {
				t.Fatalf("测试数据行数不足以触发滚动: rows=%d, need>%d", len(rowYs), metaContactsMaxVisibleRows)
			}

			// 1. 验证每一行的行步长严格等于 chipHeight + rowGap
			wantPitch := metaContactChipHeight + metaContactRowGap
			for i := 1; i < len(rowYs); i++ {
				pitch := rowYs[i] - rowYs[i-1]
				if math.Abs(float64(pitch-wantPitch)) > 0.2 {
					t.Fatalf("第 %d 行与第 %d 行步长异常: got=%.2f want=%.2f (rowYs=%v)", i, i+1, pitch, wantPitch, rowYs)
				}
			}

			// 2. 验证「时间」行位于收件人滚动容器下方：
			//    收件人区顶边 = 第 1 行芯片顶边 = rowYs[0] - (chipHeight - textH)/2
			firstRect, _ := tt.Find(extractDisplayName(tc.contacts[0]))
			scrollTop := firstRect.Y - (metaContactChipHeight-firstRect.H)/2
			scrollBottom := scrollTop + metaContactsScrollMaxHeight

			// 第 metaContactsMaxVisibleRows 行的芯片底边应严格 <= scrollBottom（无遮挡）
			lastVisibleIdx := metaContactsMaxVisibleRows - 1
			lastVisibleBottom := scrollTop + float32(lastVisibleIdx)*wantPitch + metaContactChipHeight
			if lastVisibleBottom > scrollBottom+0.01 {
				t.Fatalf("第 %d 行联系人底边超出滚动视口被遮挡: chipBottom=%.2f > scrollBottom=%.2f",
					metaContactsMaxVisibleRows, lastVisibleBottom, scrollBottom)
			}

			// 第 metaContactsMaxVisibleRows+1 行的芯片顶边应严格 > scrollBottom（不露出半截）
			firstHiddenTop := scrollTop + float32(metaContactsMaxVisibleRows)*wantPitch
			if firstHiddenTop <= scrollBottom+1.0 {
				t.Fatalf("第 %d 行联系人顶边侵入默认滚动视口导致裁切露头: nextChipTop=%.2f <= scrollBottom=%.2f",
					metaContactsMaxVisibleRows+1, firstHiddenTop, scrollBottom)
			}

			// 3. 验证下方的「时间」标签位于滚动视口之外且间距合理（卡片 Gap=8）
			timeRect, ok := tt.Find("时间")
			if !ok {
				t.Fatal("未找到「时间」元数据行")
			}
			gapToTime := timeRect.Y - scrollBottom
			if gapToTime < 7.0 || gapToTime > 12.0 {
				t.Fatalf("收件人滚动容器底边与「时间」行间距异常: got=%.2f (scrollBottom=%.2f timeY=%.2f)",
					gapToTime, scrollBottom, timeRect.Y)
			}
		})
	}
}
