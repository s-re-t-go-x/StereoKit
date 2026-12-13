package ui

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"stereo-kit/internal/app"
	"stereo-kit/internal/driver"
)

// View builds the desktop shell once (integrated TitleBar + 216px custom sidebar +
// ScrollView main content + collapsible log drawer above 30px status bar).
func (st *UIState) View() {
	st.uiCtx = ui.Current()
	ui.Themed(st.theme).Style(stRoot).Children(func() {
		st.topBar()
		ui.Row().Style(stBodyRow).Children(func() {
			st.sidebar()
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0), s.Height(s.Fill)).Children(func() {
				ui.ScrollView().Style(stMainScroll).Children(func() {
					ui.Dynamic(func() {
						switch st.activePage.Get() {
						case "review":
							st.pageReview()
						case "vm":
							st.pageVM()
						case "audio":
							st.pageAudio()
						case "browser":
							st.pageBrowser()
						case "drivers":
							st.pageDrivers()
						default:
							st.pageQuick()
						}
					})
				})
			})
		})
		st.statusBarAndLogs()
		st.allDialogs()
	})
}

func (st *UIState) topBar() {
	bar := ui.Current().TitleBar()
	ui.Row().DragWindow().Style(
		stTopBar,
		s.Dynamic(func() s.Attr {
			b := bar.Get()
			h := max(b.Height, 38)
			return s.Of(s.Height(h), s.Padding(0, b.Right+10, 0, max(b.Left, 14)))
		}),
	).Children(func() {
		ui.Image(iconBrand).Style(s.Width(20), s.Height(20), s.NoShrink(true))
		ui.Text("立体音配置助手").Style(s.FontSize(13), s.FontWeight(s.Semibold), s.SingleLine(true))
		statusBadge("StereoKit 1.0.0", "neutral")
		ui.Spacer()
		ui.Button("刷新").Style(stCompactBtn).Disabled(st.busy).OnClick(func() {
			st.RunAction(func() { st.Coord.Refresh() })
		})
		ui.Button(func() string {
			if st.darkMode.Get() {
				return "浅色模式"
			}
			return "深色模式"
		}).Style(stCompactBtn).OnClick(func() {
			st.Coord.ToggleDarkMode()
		})
	})
}

func (st *UIState) sidebar() {
	ui.Column().Style(stSideCol).Children(func() {
		ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Padding(12, 10), s.Gap(2)).Children(func() {
			st.sidebarGroupLabel("引导主线")
			st.sidebarNavItem("quick", iconQuick, "快速配置", func() (string, string) {
				prog := app.EvaluateQuickSetup(st.snap.Get(), st.draft.Get(), st.Coord.QuickProgress().Step3Done)
				lvl := "neutral"
				if prog.CompletedSteps == 3 {
					lvl = "ok"
				}
				return fmt.Sprintf("%d/3", prog.CompletedSteps), lvl
			})
			st.sidebarNavItem("review", iconReview, "统一复查", func() (string, string) {
				n := reviewCompletedCount(st.draft.Get())
				lvl := "neutral"
				if n == 6 {
					lvl = "ok"
				}
				return fmt.Sprintf("%d/6", n), lvl
			})

			ui.Box().Style(s.Height(10))
			st.sidebarGroupLabel("进阶工作台")
			st.sidebarNavItem("vm", iconMixer, "立体音配置", nil)
			st.sidebarNavItem("audio", iconAudio, "系统声音", func() (string, string) {
				snap := st.snap.Get()
				draft := st.draft.Get()
				if snap.DefaultAudio.AlignedToBanana {
					return "已对齐", "ok"
				}
				if !draft.QuickOptions.AlignDefaultAudio {
					return "保持原默认", "neutral"
				}
				return "待对齐", "warn"
			})
			st.sidebarNavItem("browser", iconBrowser, "浏览器模板", nil)
			st.sidebarNavItem("drivers", iconDriver, "驱动与工具", func() (string, string) {
				snap := st.snap.Get()
				missing := 0
				for _, id := range []driver.DriverID{driver.DriverBanana, driver.DriverVBCable, driver.DriverVACLite} {
					if snap.Drivers[id].Readiness != driver.ReadinessReady {
						missing++
					}
				}
				if missing == 0 {
					return "齐备", "ok"
				}
				return fmt.Sprintf("缺%d项", missing), "warn"
			})
		})

		st.bananaEngineCard()
	})
}

func (st *UIState) sidebarGroupLabel(title string) {
	ui.Text(title).Style(
		s.Padding(6, 10, 4, 10),
		s.FontSize(11),
		s.FontWeight(s.Semibold),
		s.TextColor(s.Palette.TextMuted),
	)
}

func (st *UIState) sidebarNavItem(id string, icon *ui.SVG, label string, badgeFn func() (string, string)) {
	ui.Row().Role(ui.RoleButton).Focusable().Label(label).Style(
		s.Direction(s.Horizontal),
		s.Align(s.Center),
		s.Gap(8),
		s.Padding(7, 9),
		s.Radius(7),
		s.BorderWidth(1),
		s.Width(s.Fill),
		s.Cursor(s.CursorPointer),
		s.Dynamic(func() s.Attr {
			if st.activePage.Get() == id {
				return s.Of(
					s.Background(s.Palette.Surface),
					s.BorderColor(s.Palette.Border),
					s.Shadow(s.BoxShadow{Y: 1, Blur: 2, Color: s.RGBA(15, 23, 42, 0.05)}),
				)
			}
			return s.Of(
				s.Background(s.Transparent),
				s.BorderColor(s.Transparent),
				s.Hover(s.Background(s.Palette.SurfaceHover)),
			)
		}),
	).OnClick(func() {
		st.Coord.SetPage(id)
	}).Children(func() {
		ui.Box().Style(
			s.Width(3),
			s.Height(15),
			s.Radius(2),
			s.NoShrink(true),
			s.Dynamic(func() s.Attr {
				if st.activePage.Get() == id {
					return s.Background(s.Palette.Accent)
				}
				return s.Background(s.Transparent)
			}),
		)
		ui.Image(icon).Style(
			s.Width(15),
			s.Height(15),
			s.NoShrink(true),
			s.Dynamic(func() s.Attr {
				if st.activePage.Get() == id {
					return s.TextColor(s.Palette.Accent)
				}
				return s.TextColor(s.Palette.TextMuted)
			}),
		)
		ui.Text(label).Style(
			s.FontSize(13),
			s.Grow(1),
			s.MinWidth(0),
			s.SingleLine(true),
			s.Dynamic(func() s.Attr {
				if st.activePage.Get() == id {
					return s.Of(s.FontWeight(s.Semibold), s.TextColor(s.Palette.Text))
				}
				return s.Of(s.FontWeight(s.Medium), s.TextColor(s.Palette.Text))
			}),
		)
		if badgeFn != nil {
			ui.Dynamic(func() {
				text, lvl := badgeFn()
				if text != "" {
					statusBadge(text, lvl)
				}
			})
		}
	})
}

func (st *UIState) bananaEngineCard() {
	ui.Box().Style(s.Padding(8, 10, 10, 10), s.NoShrink(true)).Children(func() {
		ui.Column().Style(
			s.Padding(10, 11),
			s.Gap(8),
			s.Radius(8),
			s.Background(s.Palette.Surface),
			s.BorderWidth(1),
			s.BorderColor(s.Palette.Border),
			s.Width(s.Fill),
		).Children(func() {
			ui.Dynamic(func() {
				snap := st.snap.Get()
				draft := st.draft.Get()
				running := snap.Edition.BananaRunning
				installed := snap.Edition.BananaInstalled
				dotColor := s.Palette.TextMuted
				stateLabel := "未安装"
				if running {
					dotColor = s.Palette.Success
					stateLabel = "运行中"
				} else if installed {
					dotColor = s.Palette.Warning
					stateLabel = "未运行"
				}

				ui.Row().Style(stRowBetween).Children(func() {
					ui.Text("VoiceMeeter").Style(s.FontSize(12), s.FontWeight(s.Semibold), s.SingleLine(true))
					ui.Row().Style(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(5), s.NoShrink(true)).Children(func() {
						ui.Box().Style(s.Width(7), s.Height(7), s.Radius(4), s.Background(dotColor), s.NoShrink(true))
						ui.Text(stateLabel).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
					})
				})

				if snap.Edition.PotatoSafeLock() {
					statusBadge("Potato 保护锁已开启", "warn")
				} else if snap.Edition.PotatoDiskOnly() && !draft.PotatoConfirmedOnce {
					statusBadge("检测到 Potato 残留", "warn")
				}

				ui.Row().Style(s.Direction(s.Horizontal), s.Gap(6), s.Width(s.Fill)).Children(func() {
					if running {
						ui.Button("关闭").Style(stCompactBtn, s.Grow(1)).Disabled(!installed).OnClick(func() {
							st.RunAction(func() { _ = st.Coord.StopBanana() })
						})
					} else {
						ui.Button("启动").Style(stCompactBtn, s.Grow(1)).Disabled(!installed).OnClick(func() {
							st.RunAction(func() { _ = st.Coord.StartBanana(false) })
						})
					}
					ui.Button("重启引擎").Style(stCompactBtn).Disabled(!running).OnClick(func() {
						st.RunAction(func() { _ = st.Coord.RestartBanana() })
					})
				})
			})
		})
	})
}

func (st *UIState) statusBarAndLogs() {
	ui.Show(st.logOpen, func() {
		ui.Column().Style(stLogDrawer).Children(func() {
			ui.Row().Style(stRowBetween).Children(func() {
				ui.Text("诊断日志（最新 300 条）").Style(s.FontSize(12), s.FontWeight(s.Semibold))
				ui.Row().Style(stRowCenter).Children(func() {
					ui.Button("复制日志").Style(stCompactBtn).OnClick(func() {
						st.copyWithToast(st.Coord.Logs().FormatAll(), "已复制完整日志")
					})
					ui.Button("清空").Style(stCompactBtn).OnClick(func() { st.Coord.ClearLogs() })
				})
			})
			ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill), s.Gap(3)).Children(func() {
				ui.Dynamic(func() {
					entries := st.logs.Get()
					for i := len(entries) - 1; i >= 0; i-- {
						e := entries[i]
						line := fmt.Sprintf("[%s] [%s] %s", e.Timestamp.Format("15:04:05"), e.Level, e.ShortSummary)
						if e.Detail != "" {
							line += " | " + e.Detail
						}
						ui.Text(line).Style(s.FontSize(11), s.Font("monospace"), s.TextColor(s.Palette.TextMuted))
					}
				})
			})
		})
	})

	ui.Row().Style(stStatusBar).Children(func() {
		ui.Dynamic(func() {
			snap := st.snap.Get()
			entries := st.logs.Get()
			summary := "就绪"
			dotColor := s.Palette.Success
			if len(entries) > 0 {
				latest := entries[len(entries)-1]
				summary = fmt.Sprintf("%s  %s", latest.Timestamp.Format("15:04:05"), latest.ShortSummary)
				switch latest.Level {
				case "error":
					dotColor = s.Palette.Danger
				case "warn":
					dotColor = s.Palette.Warning
				}
			}
			ui.Box().Style(s.Width(8), s.Height(8), s.Radius(4), s.Background(dotColor), s.NoShrink(true))
			ui.Text(summary).Style(s.FontSize(11), s.SingleLine(true), s.Grow(1))
			ui.Textf("上次检测 %d ms", snap.RefreshDurationMs).Style(stSmall)
		})
		ui.Button(func() string {
			n := len(st.logs.Get())
			if st.logOpen.Get() {
				return fmt.Sprintf("收起日志 (%d)", n)
			}
			return fmt.Sprintf("展开日志 (%d)", n)
		}).Style(s.Padding(2, 8), s.FontSize(11)).OnClick(func() {
			st.Coord.ToggleLogDrawer()
		})
	})
}
