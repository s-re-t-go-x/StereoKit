package ui

import (
	"path/filepath"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"stereo-kit/internal/driver"
	"stereo-kit/internal/startup"
)

func (st *UIState) pageVM() {
	ui.Row().Style(stRowBetween).Children(func() {
		ui.Column().Style(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
			ui.Text("立体音配置（VoiceMeeter Banana）").Style(stPageTitle)
			ui.Text("5 通道左/右声道摆位路由预览，自动生成时间戳 XML 并挂载到 Load Settings on Startup").Style(stMuted)
		})
		ui.Row().Style(stRowCenter, s.NoShrink(true)).Children(func() {
			ui.Button("导出配置").Disabled(st.busy).OnClick(func() {
				st.exportBuiltStereoXML()
			})
			ui.PrimaryButton("生成并应用到 Banana").Disabled(st.busy).OnClick(func() {
				st.RunAction(func() { _ = st.Coord.ApplyStereoXML() })
			})
		})
	})

	card("5 通道立体声分轨与监听输出 A1", func() {
		ui.Dynamic(func() {
			snap := st.snap.Get()
			draft := st.draft.Get()

			type stripSpec struct {
				Tag   string
				Title string
				Desc  string
				Pan   string // "left" | "center" | "right"
				PanTx string
				Buses []string
				Muted bool
				Need  driver.DriverID
			}
			strips := []stripSpec{
				{"Strip 1", "物理输入", "默认留空 · 静音", "center", "居中 0.0", []string{"Muted"}, true, ""},
				{"Strip 2", "VB-CABLE", "CABLE Output", "left", "极左 L (-0.5)", []string{"A1"}, false, driver.DriverVBCable},
				{"Strip 3", "VAC Line 1", "Line 1 (MME)", "right", "极右 R (+0.5)", []string{"A1"}, false, driver.DriverVACLite},
				{"Strip 4", "虚拟 VAIO", "VM Input", "left", "极左 L (-0.5)", []string{"A1", "B1"}, false, driver.DriverBanana},
				{"Strip 5", "虚拟 AUX", "VM Aux", "right", "极右 R (+0.5)", []string{"A1", "B2"}, false, driver.DriverBanana},
			}

			ui.Row().Style(
				s.Direction(s.Horizontal),
				s.Align(s.Stretch),
				s.Gap(8),
				s.Width(s.Fill),
			).Children(func() {
				for _, ch := range strips {
					item := ch
					missing := item.Need != "" && snap.Drivers[item.Need].Readiness != driver.ReadinessReady
					note := item.Desc
					if missing {
						note = snap.Drivers[item.Need].Readiness.String()
					}

					bg := s.Palette.Surface
					borderCol := s.Palette.Border
					lineStyle := s.Solid
					if item.Muted {
						bg = colSubtleBg
						lineStyle = s.Dashed
					} else if missing {
						bg = colWarnSoft
						borderCol = colWarnBorder
					}

					col := ui.Column().Style(
						s.Grow(1),
						s.Basis(0),
						s.MinWidth(0),
						s.Padding(10, 9),
						s.Gap(6),
						s.Radius(8),
						s.Background(bg),
						s.BorderWidth(1),
						s.BorderStyle(lineStyle),
						s.BorderColor(borderCol),
						s.When(missing, s.Cursor(s.CursorPointer), s.Hover(s.BorderColor(s.Palette.Warning))),
					)
					if missing {
						col.Role(ui.RoleButton).Focusable().Label(item.Title + " 前往安装").OnClick(func() {
							st.Coord.SetPage("drivers")
						})
					}
					col.Children(func() {
						ui.Text(item.Tag).Style(s.FontSize(10), s.FontWeight(s.Bold), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
						ui.Text(item.Title).Style(s.FontSize(13), s.FontWeight(s.Semibold), s.SingleLine(true))
						ui.Text(note).Style(s.FontSize(11), s.When(missing, s.TextColor(s.Palette.Warning)), s.When(!missing, s.TextColor(s.Palette.TextMuted)), s.MaxLines(2))
						panRail(item.Pan, item.Muted)
						ui.Text(item.PanTx).Style(s.FontSize(10), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
						ui.Spacer()
						ui.Row().Style(stRowWrap, s.Gap(4)).Children(func() {
							for _, bus := range item.Buses {
								lvl := "accent"
								if item.Muted {
									lvl = "neutral"
								} else if missing {
									lvl = "warn"
								}
								statusBadge(bus, lvl)
							}
						})
					})
				}

				// Arrow column
				ui.Box().Style(s.Width(18), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					ui.Text("→").Style(s.FontSize(16), s.FontWeight(s.Bold), s.TextColor(s.Palette.Accent))
				})

				// Output A1 highlighted blue card
				exText := "独占状态：未探测"
				exLvl := "neutral"
				if ex, ok := snap.ExclusiveStates[draft.SelectedA1ID]; ok && ex.ProbeError == nil {
					if ex.AllowExclusive {
						exText = "独占开启（建议关闭）"
						exLvl = "warn"
					} else {
						exText = "独占模式已关闭"
						exLvl = "ok"
					}
				}
				ui.Column().Style(
					s.Width(215),
					s.NoShrink(true),
					s.Padding(10, 12),
					s.Gap(8),
					s.Radius(8),
					s.Background(colAccentSoft),
					s.BorderWidth(1),
					s.BorderColor(colAccentBorder),
				).Children(func() {
					ui.Row().Style(stRowBetween).Children(func() {
						ui.Text("Output A1").Style(s.FontSize(13), s.FontWeight(s.Bold), s.TextColor(s.Palette.Accent))
						statusBadge("MME 共享", "accent")
					})
					ui.Select(st.selectedA1Name, st.a1Options).Style(s.Width(s.Fill), s.MinWidth(0)).OnChange(func() {
						st.selectA1ByFriendlyName(st.selectedA1Name.Peek())
					})
					ui.Spacer()
					statusBadge(exText, exLvl)
				})
			})
		})
	})

	card("配置导入、导出与原生自启", func() {
		ui.Row().Style(stRowWrap).Children(func() {
			ui.Button("导入自定义 XML...").OnClick(func() {
				st.importExternalXML()
			})
			ui.Dynamic(func() {
				snap := st.snap.Get()
				ui.Button("设置 Banana 隐藏自启 (-h)").Disabled(st.busy.Get() || snap.Startup.Status == "probe_failed").OnClick(func() {
					st.RunAction(func() { _ = st.Coord.EnsureBananaAutostart() })
				})
			})
			ui.Button("重新检测").Disabled(st.busy).OnClick(func() {
				st.RunAction(func() { st.Coord.Refresh() })
			})
			ui.Button("打开启动文件夹").OnClick(func() {
				st.RunAction(func() { _ = st.Coord.OpenStartupFolder() })
			})
		})
		ui.Dynamic(func() {
			snap := st.snap.Get()
			label, lvl := startup.StatusLabel(snap.Startup.Status)
			ui.Row().Style(stRowCenter).Children(func() {
				ui.Text("Banana 开机自启状态：").Style(stMuted)
				statusBadge(label, lvl)
			})
		})

		techOpen := ui.NewSignal(false)
		ui.Collapsible("查看技术明细（写入路径、Startup 注册表键与 6 项菜单默认键）", techOpen, func() {
			ui.Dynamic(func() {
				snap := st.snap.Get()
				paths := st.Coord.Paths()
				xmlShown := snap.LastSavedXMLPath
				if xmlShown == "" {
					xmlShown = filepath.Join(paths.VMDocumentsDir, "立体音_YYYYMMDDHHMMSS.xml")
				}
				ui.Textf("• XML 落盘路径：%s", xmlShown).Style(stSmall)
				ui.Text("• 启动挂载键：HKCU\\VB-Audio\\VoiceMeeter -> VMB_StartupFile / VMB_UseStartupFile=1").Style(stSmall)
				ui.Text("• 菜单默认键：AutoRestart=1, AutoRestartAll=1, SysTray=1, DelayedStartS=5, SysTrayShowOnRun=0, HideMode=1").Style(stSmall)
			})
		})
	})
}

func (st *UIState) exportBuiltStereoXML() {
	st.saveFile("导出立体音 Banana XML 配置", "立体音_Banana模板.xml", "XML 配置", []string{"xml"}, func(out string) {
		if err := st.Coord.ExportStereoXML(out); err != nil {
			st.dispatchToUI(func() { st.toast("导出失败：" + err.Error()) })
		} else {
			st.dispatchToUI(func() { st.toast("已导出立体音 XML") })
		}
	})
}

func (st *UIState) importExternalXML() {
	st.pickFiles("选择 VoiceMeeter Banana XML 配置文件", "XML 配置", []string{"xml"}, false, func(paths []string) {
		prev, perr := st.Coord.ParseExternalXML(paths[0])
		if perr != nil {
			st.dispatchToUI(func() {
				st.toast("解析外部 XML 失败：" + perr.Error())
			})
			return
		}
		if len(prev.VBANRisks) > 0 {
			st.dispatchToUI(func() {
				st.vbanPreview.Set(prev)
				st.vbanOpen.Set(true)
			})
			return
		}
		st.dispatchToUI(func() {
			st.RunAction(func() {
				_ = st.Coord.ApplyExternalXML(prev.SourcePath, prev.SHA256)
			})
		})
	})
}
