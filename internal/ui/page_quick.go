package ui

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"stereo-kit/internal/app"
	"stereo-kit/internal/browser"
	"stereo-kit/internal/driver"
)

func (st *UIState) pageQuick() {
	ui.Row().Style(stRowBetween).Children(func() {
		ui.Column().Style(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
			ui.Text("快速配置").Style(stPageTitle)
			ui.Text("按 3 步向导完成虚拟声卡安装、Banana 立体音路由与浏览器独立环境生成").Style(stMuted)
		})
		ui.Dynamic(func() {
			prog := app.EvaluateQuickSetup(st.snap.Get(), st.draft.Get(), st.Coord.QuickProgress().Step3Done)
			pct := float32(prog.CompletedSteps) * 100 / 3
			ui.Column().Style(s.Gap(5), s.Align(s.End), s.NoShrink(true)).Children(func() {
				ui.Row().Style(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(8)).Children(func() {
					ui.Textf("已完成 %d / 3 步", prog.CompletedSteps).Style(s.FontSize(12), s.FontWeight(s.Semibold))
					if prog.CompletedSteps == 3 {
						statusBadge("配置就绪", "ok")
					}
				})
				progressBar(pct, prog.CompletedSteps == 3)
			})
		})
	})

	ui.Dynamic(func() {
		snap := st.snap.Get()
		draft := st.draft.Get()
		if snap.Edition.PotatoSafeLock() {
			bannerBox("检测到 VoiceMeeter Potato 正在运行或已配置自启：已自动锁定禁止禁用虚拟端点，仅可配置 Banana 自身路由。", "warn")
		} else if snap.Edition.PotatoDiskOnly() && !draft.PotatoConfirmedOnce {
			bannerBox("检测到磁盘曾安装过 VoiceMeeter Potato（当前未运行）。为防误伤，暂锁定虚拟端点清理。", "warn")
		}
	})

	// Step 1 Card
	st.quickStepCard(
		1,
		"安装软件与虚拟声卡",
		"VoiceMeeter Banana、VB-CABLE、VAC Lite 4.71",
		st.step1Open,
		func() (bool, bool, string, string) {
			snap := st.snap.Get()
			prog := app.EvaluateQuickSetup(snap, st.draft.Get(), st.Coord.QuickProgress().Step3Done)
			if prog.Step1Done {
				return true, false, "已齐备", "ok"
			}
			if prog.Step1PendingReboot {
				return false, true, "需重启生效", "warn"
			}
			missing := 0
			for _, id := range []driver.DriverID{driver.DriverBanana, driver.DriverVBCable, driver.DriverVACLite} {
				if snap.Drivers[id].Readiness != driver.ReadinessReady {
					missing++
				}
			}
			return false, true, fmt.Sprintf("待安装 %d 项", missing), "error"
		},
		func() {
			ui.Dynamic(func() {
				snap := st.snap.Get()
				for _, id := range []driver.DriverID{driver.DriverBanana, driver.DriverVBCable, driver.DriverVACLite} {
					did := id
					dst := snap.Drivers[did]
					lvl := "warn"
					if dst.Readiness == driver.ReadinessReady {
						lvl = "ok"
					} else if dst.Readiness == driver.ReadinessMissing || dst.Readiness == driver.ReadinessUnknown {
						lvl = "error"
					}
					ui.Row().Style(stSubtleRow, s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
						ui.Text(dst.DisplayName).Style(s.FontSize(13), s.FontWeight(s.Medium))
						ui.Row().Style(stRowCenter).Children(func() {
							statusBadge(dst.Readiness.String(), lvl)
							if dst.Readiness == driver.ReadinessMissing {
								if did == driver.DriverBanana {
									ui.Button("WinGet 安装").Style(stCompactBtn).Disabled(st.busy.Get()).OnClick(func() {
										st.RunAction(func() { _ = st.Coord.InstallBananaWinGet(false) })
									})
								} else {
									ui.Button("官网校验安装").Style(stCompactBtn).Disabled(st.busy.Get()).OnClick(func() {
										st.RunAction(func() { _ = st.Coord.InstallOfficialDriver(did) })
									})
								}
								ui.Button("本地包...").Style(stCompactBtn).Disabled(st.busy.Get()).OnClick(func() {
									st.pickLocalDriverPackage(did)
								})
							}
						})
					})
				}
				prog := app.EvaluateQuickSetup(snap, st.draft.Get(), st.Coord.QuickProgress().Step3Done)
				if prog.Step1PendingReboot {
					bannerBox(prog.Step1BlockReason, "warn")
				}
			})
		},
	)

	// Step 2 Card
	st.quickStepCard(
		2,
		"应用立体音配置并对齐系统声音",
		"自建 5 通道左右摆位矩阵 + A1 关闭独占 + 浏览器 4 通道路由",
		st.step2Open,
		func() (bool, bool, string, string) {
			draft := st.draft.Get()
			prog := app.EvaluateQuickSetup(st.snap.Get(), draft, st.Coord.QuickProgress().Step3Done)
			if prog.Step2Done {
				if draft.QuickOptions.AlignDefaultAudio {
					return true, false, "已对齐", "ok"
				}
				return true, false, "已配置", "ok"
			}
			return false, prog.Step1Done, "待配置", "warn"
		},
		func() {
			ui.Dynamic(func() {
				snap := st.snap.Get()
				prog := app.EvaluateQuickSetup(snap, st.draft.Get(), st.Coord.QuickProgress().Step3Done)
				if !prog.Step1Done && prog.Step1BlockReason != "" {
					ui.Row().Style(
						s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8),
						s.Padding(9, 12), s.Radius(8), s.Background(colWarnSoft), s.BorderWidth(1), s.BorderColor(colWarnBorder), s.Width(s.Fill),
					).Children(func() {
						ui.Text(prog.Step1BlockReason).Style(s.FontSize(12), s.TextColor(s.Palette.Warning), s.Grow(1), s.MinWidth(0))
						ui.Button("回到第 1 步").Style(stCompactBtn, s.NoShrink(true)).OnClick(func() {
							st.step1Open.Set(true)
							st.step2Open.Set(false)
						})
					})
				}
			})

			ui.Text("监听输出 Output A1（固定 MME 共享模式，默认自动关闭该设备独占模式）").Style(stSmall)
			ui.Row().Style(stRowCenter).Children(func() {
				ui.Select(st.selectedA1Name, st.a1Options).Style(s.MinWidth(280)).OnChange(func() {
					st.selectA1ByFriendlyName(st.selectedA1Name.Peek())
				})
				statusBadge("MME 共享", "accent")
			})

			ui.Column().Style(stSubtleRow, s.Gap(6)).Children(func() {
				ui.Checkbox(st.quickAlign, "对齐 Windows 全局默认播放（Voicemeeter Input）与录制（Out B1）").OnChange(func() {
					st.pushQuickOptions()
				})
				ui.Checkbox(st.quickAutoRoute, "自动分配本机浏览器 4 通道独立音频路由（VAIO / AUX / CABLE / Line 1）").OnChange(func() {
					st.pushQuickOptions()
				})
				ui.Checkbox(st.quickHide, "隐藏 Banana 不可达虚拟通道（B3/B4/B5、VAIO3；Potato 共存时自动跳过）").OnChange(func() {
					st.pushQuickOptions()
				})
			})

			ui.Dynamic(func() {
				snap := st.snap.Get()
				prog := app.EvaluateQuickSetup(snap, st.draft.Get(), st.Coord.QuickProgress().Step3Done)
				cta := "一键应用配置"
				if prog.Step2Done {
					cta = "重新应用配置"
				}
				ui.Row().Style(stRowWrap).Children(func() {
					ui.PrimaryButton(cta).Disabled(!prog.Step1Done || st.busy.Get()).OnClick(func() {
						st.RunAction(func() { _ = st.Coord.ApplyQuickSetupStep2() })
					})
					ui.Button("查看通道详情").OnClick(func() {
						st.Coord.SetPage("audio")
					})
					if !prog.Step1Done {
						ui.Text("需先完成第 1 步驱动就绪").Style(stMuted)
					}
				})
			})
		},
	)

	// Step 3 Card
	st.quickStepCard(
		3,
		"批量生成浏览器 Profile 目录（可选）",
		"默认直接放进 User Data 的 Profile-Stereo01（立体音 01），不改现有日常资料",
		st.step3Open,
		func() (bool, bool, string, string) {
			prog := app.EvaluateQuickSetup(st.snap.Get(), st.draft.Get(), st.Coord.QuickProgress().Step3Done)
			if prog.Step3Done {
				return true, false, "已生成", "ok"
			}
			return false, prog.Step2Done, "按需生成", "neutral"
		},
		func() {
			ui.Dynamic(func() {
				snap := st.snap.Get()
				draft := st.draft.Get()
				ui.Row().Style(stRowWrap).Children(func() {
					for _, b := range snap.Browsers {
						if !b.Installed && !b.IsCustom {
							continue
						}
						entry := b
						it := draft.CloneItems[entry.ID]
						srcTag := "内置"
						if it.Source == browser.SourceImported && it.TemplateID != "" {
							srcTag = "外置ZIP"
						}
						chipToggle(fmt.Sprintf("%s · %s", entry.ShortLabel, srcTag), it.Checked, func() {
							it.BrowserID = entry.ID
							it.Checked = !it.Checked
							if it.Count <= 0 {
								it.Count = max(1, draft.CloneCount)
							}
							st.Coord.SetCloneItem(it)
						})
					}
				})
				ui.Row().Style(stRowCenter).Children(func() {
					ui.Text("每个浏览器生成").Style(stMuted)
					ui.Button("−").Style(stCompactBtn).OnClick(func() {
						st.Coord.SetQuickCloneCount(max(1, draft.CloneCount-1))
					})
					ui.Textf("%d", max(1, draft.CloneCount)).Style(s.FontSize(13), s.FontWeight(s.Semibold), s.MinWidth(20), s.TextAlign(s.Center))
					ui.Button("+").Style(stCompactBtn).OnClick(func() {
						st.Coord.SetQuickCloneCount(min(browser.MaxCloneCountPerBrowser, max(1, draft.CloneCount)+1))
					})
					ui.Text(fmt.Sprintf("个 Profile（单浏览器上限 %d）", browser.MaxCloneCountPerBrowser)).Style(stMuted)
				})
			})
			ui.Row().Style(stRowWrap).Children(func() {
				ui.Button(func() string {
					dirName, _ := st.previewProfileNaming()
					return "生成 " + dirName
				}).Disabled(st.busy).OnClick(func() {
					st.RunAction(func() { _, _ = st.Coord.GenerateProfiles() })
				})
				ui.Button("导入模板 ZIP...").Disabled(st.busy).OnClick(func() {
					st.pickAndImportTemplateZips()
				})
				ui.Button("前往浏览器模板详情").OnClick(func() {
					st.Coord.SetPage("browser")
				})
			})
			ui.Dynamic(func() {
				snap := st.snap.Get()
				results := st.Coord.LastCloneResults()
				if len(results) == 0 {
					return
				}
				plan := st.Coord.LastCloneLaunchPlan()
				hint := cloneResultsHint(plan)
				ui.Divider()
				if hint != "" || len(plan.Targets) > 0 {
					ui.Row().Style(stRowBetween).Children(func() {
						if hint != "" {
							ui.Text(hint).Style(stSmall, s.Grow(1), s.MinWidth(0))
						} else {
							ui.Spacer()
						}
						st.launchAllProfilesButton(plan)
					})
				}
				st.renderCloneResultRows(snap, results, true)
			})
		},
	)

	card("配置收尾 · 统一手动复查", func() {
		ui.Dynamic(func() {
			prog := app.EvaluateQuickSetup(st.snap.Get(), st.draft.Get(), st.Coord.QuickProgress().Step3Done)
			ui.Row().Style(stRowBetween).Children(func() {
				ui.Text("配完后可在一站式“统一复查”面板逐一打开 Banana、系统声音与应用音量核对。").Style(stMuted, s.Grow(1), s.MinWidth(0))
				if prog.ReadyForReview {
					ui.PrimaryButton("进入统一复查").OnClick(func() { st.Coord.SetPage("review") })
				} else {
					ui.Button("进入统一复查").OnClick(func() { st.Coord.SetPage("review") })
				}
			})
		})
	})
}

func (st *UIState) quickStepCard(
	num int,
	title, subtitle string,
	openSig *ui.Signal[bool],
	stateFn func() (done, current bool, badgeText, badgeLvl string),
	body func(),
) {
	ui.Column().Style(
		s.Padding(14, 16),
		s.Gap(10),
		s.Radius(10),
		s.Background(s.Palette.Surface),
		s.BorderWidth(1),
		s.Shadow(s.BoxShadow{Y: 1, Blur: 2, Color: s.RGBA(15, 23, 42, 0.04)}),
		s.Width(s.Fill),
		s.Dynamic(func() s.Attr {
			done, current, _, _ := stateFn()
			if current {
				return s.BorderColor(colAccentBorder)
			}
			if done {
				return s.BorderColor(colSignalBorder)
			}
			return s.BorderColor(s.Palette.Border)
		}),
	).Children(func() {
		ui.Row().Role(ui.RoleButton).Focusable().Label(title).Style(
			stRowBetween,
			s.Cursor(s.CursorPointer),
		).OnClick(func() {
			openSig.Set(!openSig.Peek())
		}).Children(func() {
			ui.Dynamic(func() {
				done, current, badgeText, badgeLvl := stateFn()
				ui.Row().Style(stRowCenter, s.Grow(1), s.MinWidth(0)).Children(func() {
					stepNumCircle(num, done, current)
					ui.Column().Style(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
						ui.Text(title).Style(s.FontSize(14), s.FontWeight(s.Semibold))
						ui.Text(subtitle).Style(stSmall)
					})
				})
				ui.Row().Style(stRowCenter, s.NoShrink(true)).Children(func() {
					statusBadge(badgeText, badgeLvl)
					chevron := "展开"
					if openSig.Get() {
						chevron = "收起"
					}
					ui.Text(chevron).Style(stSmall)
				})
			})
		})

		ui.Show(openSig, func() {
			ui.Column().Style(s.Gap(10), s.Width(s.Fill)).Children(func() {
				ui.Divider()
				body()
			})
		})
	})
}

func (st *UIState) pickAndImportTemplateZips() {
	st.pickFiles("选择单浏览器或合集模板 ZIP（可多选）", "ZIP 模板包", []string{"zip"}, true, func(paths []string) {
		res := st.Coord.ImportTemplateZips(paths)
		if len(res.Errors) > 0 {
			st.dispatchToUI(func() { st.toast("模板导入存在失败项：" + res.Errors[0]) })
		}
		if len(res.NeedsAssignment) > 0 {
			st.dispatchToUI(func() {
				st.unassigned.Set(res.NeedsAssignment)
				st.assignZipOpen.Set(true)
			})
		}
	})
}
