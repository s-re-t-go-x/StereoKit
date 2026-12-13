package ui

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"stereo-kit/internal/review"
)

func (st *UIState) pageReview() {
	ui.Row().Style(stRowBetween).Children(func() {
		ui.Column().Style(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
			ui.Text("统一复查工作台").Style(stPageTitle)
			ui.Text("配置完成后逐项一键打开系统窗口与输出目录核对，确认无误后打勾收尾").Style(stMuted)
		})
		ui.Row().Style(stRowCenter, s.NoShrink(true)).Children(func() {
			ui.Dynamic(func() {
				done := reviewCompletedCount(st.draft.Get())
				lvl := "neutral"
				if done == 6 {
					lvl = "ok"
				}
				statusBadge(fmt.Sprintf("已复核 %d / 6", done), lvl)
			})
			ui.Button("重置复查").Style(stCompactBtn).OnClick(func() { st.Coord.ResetReview() })
		})
	})

	ui.Dynamic(func() {
		if reviewCompletedCount(st.draft.Get()) == 6 {
			bannerBox("全部 6 项系统声音、VoiceMeeter Banana 路由、开机自启与浏览器 Profile 已人工复核完成！", "ok")
		}
	})

	card("逐项核验清单", func() {
		ui.Column().Style(
			s.Radius(8),
			s.BorderWidth(1),
			s.BorderColor(s.Palette.Border),
			s.Overflow(s.Clip),
			s.Width(s.Fill),
		).Children(func() {
			ui.Row().Style(
				s.Direction(s.Horizontal),
				s.Align(s.Center),
				s.Gap(10),
				s.Padding(8, 12),
				s.Background(colSubtleBg),
				s.BorderWidth(0, 0, 1, 0),
				s.BorderColor(s.Palette.Border),
				s.Width(s.Fill),
			).Children(func() {
				ui.Text("核查项与确认要点").Style(s.FontSize(12), s.FontWeight(s.Semibold), s.Grow(1), s.MinWidth(0))
				ui.Text("自动检测").Style(s.FontSize(12), s.FontWeight(s.Semibold), s.Width(150), s.NoShrink(true))
				ui.Text("快捷打开").Style(s.FontSize(12), s.FontWeight(s.Semibold), s.Width(110), s.NoShrink(true))
				ui.Text("人工确认").Style(s.FontSize(12), s.FontWeight(s.Semibold), s.Width(96), s.NoShrink(true))
			})

			ui.Dynamic(func() {
				draft := st.draft.Get()
				for i, it := range draft.ReviewStates {
					item := it
					rowBg := s.Palette.Surface
					if item.Checked {
						rowBg = colSignalSoft
					}
					borderBottom := float32(1)
					if i == len(draft.ReviewStates)-1 {
						borderBottom = 0
					}

					ui.Row().Style(
						s.Direction(s.Horizontal),
						s.Align(s.Center),
						s.Gap(10),
						s.Padding(10, 12),
						s.Background(rowBg),
						s.BorderWidth(0, 0, borderBottom, 0),
						s.BorderColor(s.Palette.Border),
						s.Width(s.Fill),
					).Children(func() {
						ui.Column().Style(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
							ui.Textf("%d. %s", i+1, item.Title).Style(s.FontSize(13), s.FontWeight(s.Semibold))
							ui.Text(item.Detail).Style(stSmall, s.MaxLines(2))
						})
						ui.Box().Style(s.Width(150), s.NoShrink(true)).Children(func() {
							statusBadge(item.AutoStatusText, item.AutoStatusLevel)
						})
						ui.Box().Style(s.Width(110), s.NoShrink(true)).Children(func() {
							openLabel := reviewButtonLabel(item.ID, item.Opened)
							ui.Button(openLabel).Style(stCompactBtn).OnClick(func() {
								st.RunAction(func() { _ = st.Coord.OpenReviewItem(item.ID) })
							})
						})
						ui.Box().Style(s.Width(96), s.NoShrink(true)).Children(func() {
							chkLabel := "标记已复核"
							chkBg := colSubtleBg
							chkBorder := s.Palette.Border
							chkFG := s.Palette.TextMuted
							if item.Checked {
								chkLabel = "✓ 已复核"
								chkBg = s.Palette.Success
								chkBorder = s.Palette.Success
								chkFG = s.Hex("#FFFFFF")
							}
							ui.Box().Role(ui.RoleButton).Focusable().Label(fmt.Sprintf("%s %s", item.Title, chkLabel)).Style(
								s.Padding(4, 10),
								s.Radius(999),
								s.Background(chkBg),
								s.BorderWidth(1),
								s.BorderColor(chkBorder),
								s.Cursor(s.CursorPointer),
								s.Align(s.Center),
								s.Justify(s.Center),
								s.Hover(s.BorderColor(s.Palette.Success)),
							).OnClick(func() {
								st.Coord.SetReviewChecked(item.ID, !item.Checked)
							}).Children(func() {
								ui.Text(chkLabel).Style(s.FontSize(11), s.FontWeight(s.Semibold), s.TextColor(chkFG), s.SingleLine(true))
							})
						})
					})
				}
			})
		})
	})
}

func reviewButtonLabel(id review.ReviewItemID, opened bool) string {
	if opened {
		return "已打开 · 重开"
	}
	switch id {
	case review.ItemVMWindow:
		return "打开窗口"
	case review.ItemSoundPlayback:
		return "打开播放页"
	case review.ItemSoundRecording:
		return "打开录制页"
	case review.ItemAppsVolume:
		return "打开设置"
	case review.ItemStartupApps:
		return "打开启动项"
	case review.ItemOutputDirs:
		return "打开目录"
	default:
		return "打开"
	}
}
