package ui

import (
	"fmt"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"stereo-kit/internal/audio"
	"stereo-kit/internal/review"
)

func (st *UIState) pageAudio() {
	ui.Row().Style(stRowBetween).Children(func() {
		ui.Column().Style(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
			ui.Text("系统声音").Style(stPageTitle)
			ui.Text("按浏览器 4 通道成对独立路由，或调整默认设备对齐、A1 独占模式与多余通道隐藏").Style(stMuted)
		})
		ui.Segmented(st.audioTab, "浏览器 4 通道路由", "设备对齐与清理").Style(s.NoShrink(true)).OnChange(func() {
			st.Coord.SetAudioSubTab(st.audioTab.Peek())
		})
	})

	ui.Dynamic(func() {
		if st.audioTab.Get() == 1 {
			st.pageAudioDeviceTab()
		} else {
			st.pageAudioRoutingTab()
		}
	})
}

func (st *UIState) pageAudioRoutingTab() {
	card("4 个成对固定通道槽位（输出 + 麦克风成对绑定）", func() {
		ui.Row().Style(stRowBetween).Children(func() {
			ui.Row().Style(stRowWrap).Children(func() {
				ui.Button("智能自动分配").Style(stCompactBtn).OnClick(func() { st.Coord.AutoAssignRouting() })
				ui.Button("+ 添加自定义浏览器").Style(stCompactBtn).OnClick(func() {
					st.openAddBrowserModal()
				})
			})
			ui.Row().Style(stRowCenter, s.NoShrink(true)).Children(func() {
				ui.Button("恢复默认").Style(stCompactBtn).Disabled(st.busy).OnClick(func() {
					st.RunAction(func() { _ = st.Coord.ResetRouting() })
				})
				ui.PrimaryButton("应用浏览器独立路由").Disabled(st.busy).OnClick(func() {
					st.RunAction(func() { _ = st.Coord.ApplyRouting() })
				})
			})
		})

		ui.Dynamic(func() {
			snap := st.snap.Get()
			draft := st.draft.Get()

			optNames := []string{"（不分配）"}
			nameToID := map[string]string{"（不分配）": ""}
			idToName := map[string]string{"": "（不分配）"}
			for _, b := range snap.Browsers {
				if !b.Installed {
					continue
				}
				label := fmt.Sprintf("%s [%s]", b.DisplayName, b.ID)
				optNames = append(optNames, label)
				nameToID[label] = b.ID
				idToName[b.ID] = label
			}

			for _, slot := range audio.OrderedSlotIDs {
				curSlot := slot
				slotTitle, stripName, rHint, cHint := audio.SlotLabel(curSlot)
				curBID := draft.RoutingPlan.Slots[curSlot]
				curLabel := idToName[curBID]
				if curLabel == "" {
					curLabel = "（不分配）"
				}
				sel := ui.NewSignal(curLabel)
				ui.Row().Style(
					stSubtleRow,
					s.Direction(s.Horizontal),
					s.Align(s.Center),
					s.Gap(10),
				).Children(func() {
					ui.Column().Style(s.Gap(2), s.Width(140), s.NoShrink(true)).Children(func() {
						statusBadge(slotTitle, "accent")
						ui.Text(stripName).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
					})
					ui.Column().Style(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
						ui.Textf("播放：%s", rHint).Style(s.FontSize(12), s.SingleLine(true))
						ui.Textf("录制：%s", cHint).Style(stSmall, s.SingleLine(true))
					})
					ui.Select(sel, optNames).Style(s.Width(230), s.NoShrink(true)).OnChange(func() {
						st.Coord.SetRoutingSlot(curSlot, nameToID[sel.Peek()])
					})
				})
			}
		})

		bannerBox("提示：系统默认播放 Voicemeeter Input 与默认录制 Out B1 会与 VAIO 槽位重合，未单独分配的应用声将自然进入 VAIO 通道。", "info")
	})

	card("独立保留使用物理设备（直出 Output A1 + 物理麦克风）", func() {
		ui.Text("勾选后的浏览器将退出上述 4 个虚拟槽位，显式直出当前所选物理 A1 与预捕获物理麦（互不抢占）。").Style(stSmall)
		ui.Dynamic(func() {
			snap := st.snap.Get()
			draft := st.draft.Get()
			ui.Row().Style(stRowWrap).Children(func() {
				for _, b := range snap.Browsers {
					if !b.Installed {
						continue
					}
					bid := b.ID
					iso := slices.Contains(draft.RoutingPlan.IsolatedPhysical, bid)
					label := b.ShortLabel
					if iso {
						label = "✓ " + label + " (直出 A1)"
					}
					chipToggle(label, iso, func() {
						st.Coord.ToggleIsolatedPhysical(bid, !iso)
					})
				}
			})
		})
	})

	card("手工对照与系统音量入口", func() {
		ui.Row().Style(stRowWrap).Children(func() {
			ui.Button("打开应用音量设置").OnClick(func() {
				st.RunAction(func() { _ = st.Coord.OpenReviewItem(review.ItemAppsVolume) })
			})
		})

		guideOpen := ui.NewSignal(false)
		ui.Collapsible("展开 4 通道手工对照表（系统接口不兼容时可复制对照设置）", guideOpen, func() {
			ui.Dynamic(func() {
				snap := st.snap.Get()
				draft := st.draft.Get()
				var cands []audio.BrowserCandidate
				for _, b := range snap.Browsers {
					if b.Installed {
						cands = append(cands, audio.BrowserCandidate{ID: b.ID, DisplayName: b.DisplayName, ExePath: b.ExePath})
					}
				}
				a1Name := "未选择 A1"
				for _, ep := range snap.PhysicalOutputs {
					if ep.ID == draft.SelectedA1ID {
						a1Name = ep.FriendlyName
					}
				}
				micName := ""
				if snap.DefaultAudio.PreCapturedPhysicalIn != nil {
					micName = snap.DefaultAudio.PreCapturedPhysicalIn.FriendlyName
				}
				table := audio.FormatManualReferenceTable(draft.RoutingPlan, cands, a1Name, micName)
				ui.Text(table).Style(s.FontSize(11), s.Font("monospace"), s.TextColor(s.Palette.TextMuted))
				ui.Button("复制对照表").Style(stCompactBtn).OnClick(func() {
					st.copyWithToast(table, "已复制 4 通道手工对照表")
				})
			})
		})
	})
}

func (st *UIState) pageAudioDeviceTab() {
	card("默认播放与录制设备对齐（3 角色复核与自动回滚）", func() {
		ui.Dynamic(func() {
			snap := st.snap.Get()
			alignEnabled := st.draft.Get().QuickOptions.AlignDefaultAudio
			curOut := snap.DefaultAudio.Render[0].FriendlyName
			curIn := snap.DefaultAudio.Capture[0].FriendlyName
			if curOut == "" {
				curOut = "未检测到"
			}
			if curIn == "" {
				curIn = "未检测到"
			}
			outAligned := snap.DefaultAudio.RenderAlignedToBanana
			inAligned := snap.DefaultAudio.CaptureAlignedToBanana

			ui.Row().Style(
				s.Direction(s.Horizontal),
				s.Align(s.Stretch),
				s.Gap(12),
				s.Width(s.Fill),
			).Children(func() {
				st.compareDeviceCard("默认播放设备 (Playback)", curOut, "VoiceMeeter Input (VAIO)", outAligned, alignEnabled)
				st.compareDeviceCard("默认录制设备 (Recording)", curIn, "VoiceMeeter Out B1", inAligned, alignEnabled)
			})
		})

		ui.Checkbox(st.quickAlign, "快速配置时默认对齐系统播放与录制设备").OnChange(func() {
			st.pushQuickOptions()
		})

		ui.Row().Style(stRowWrap).Children(func() {
			ui.PrimaryButton("对齐系统默认声音").Disabled(st.busy).OnClick(func() {
				st.RunAction(func() { _ = st.Coord.AlignDefaults() })
			})
			ui.Button("恢复原物理默认设备").Disabled(st.busy).OnClick(func() {
				st.RunAction(func() { _ = st.Coord.RestorePhysicalDefaults() })
			})
			ui.Button("复制诊断信息 (HRESULT)").OnClick(func() {
				st.copyWithToast(st.Coord.FormatAudioDiagnostics(), "已复制系统声音与 HRESULT 诊断信息")
			})
			ui.Button("打开声音控制面板").OnClick(func() {
				st.RunAction(func() { _ = st.Coord.OpenReviewItem(review.ItemSoundPlayback) })
			})
		})
	})

	card("系统声音保护与冗余通道清理", func() {
		ui.Dynamic(func() {
			snap := st.snap.Get()
			draft := st.draft.Get()

			exText := "未选择物理 A1 设备"
			exLvl := "neutral"
			if ex, ok := snap.ExclusiveStates[draft.SelectedA1ID]; ok {
				if ex.ProbeError != nil {
					exText = "独占状态探测异常"
					exLvl = "warn"
				} else if !ex.AllowExclusive {
					exText = fmt.Sprintf("%s · 独占模式已关闭", ex.FriendlyName)
					exLvl = "ok"
				} else {
					exText = fmt.Sprintf("%s · 独占模式当前开启", ex.FriendlyName)
					exLvl = "warn"
				}
			}
			ui.Row().Style(stRowBetween).Children(func() {
				ui.Column().Style(s.Gap(3), s.Grow(1), s.MinWidth(0)).Children(func() {
					ui.Text("仅针对所选 A1 物理设备的独占模式控制").Style(s.FontSize(13), s.FontWeight(s.Semibold))
					statusBadge(exText, exLvl)
				})
				ui.Row().Style(stRowCenter, s.NoShrink(true)).Children(func() {
					ui.Button("关闭 A1 独占").Disabled(draft.SelectedA1ID == "" || st.busy.Get()).OnClick(func() {
						st.RunAction(func() { _ = st.Coord.DisableA1Exclusive() })
					})
					ui.Button("恢复 A1 独占").Disabled(draft.SelectedA1ID == "" || st.busy.Get()).OnClick(func() {
						st.RunAction(func() { _ = st.Coord.RestoreA1Exclusive() })
					})
				})
			})

			ui.Divider()

			locked := st.Coord.IsPotatoLocked()
			if snap.Edition.PotatoSafeLock() {
				bannerBox("已触发 VoiceMeeter Potato 保护锁：禁止隐藏 B3/B4/B5/VAIO3 等虚拟端点。", "warn")
			} else if snap.Edition.PotatoDiskOnly() && !draft.PotatoConfirmedOnce {
				ui.Row().Style(stRowBetween).Children(func() {
					ui.Text("检测到磁盘残留 Potato 文件：若确认已改用纯 Banana，可解锁端点清理。").Style(stSmall, s.Grow(1), s.MinWidth(0))
					ui.Button("确认无需保护 Potato").Style(stCompactBtn).OnClick(func() { st.Coord.ConfirmPotatoDiskOnly() })
				})
			}

			ui.Row().Style(stRowBetween).Children(func() {
				ui.Column().Style(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
					ui.Text("Banana 不可达虚拟端点可逆隐藏").Style(s.FontSize(13), s.FontWeight(s.Semibold))
					ui.Textf("当前活跃可清理：%d 个  |  账本已隐藏：%d 个", len(snap.UnreachableEndpoints), len(snap.DisabledLedger.Items)).Style(stSmall)
				})
				ui.Row().Style(stRowCenter, s.NoShrink(true)).Children(func() {
					ui.Button("隐藏多余虚拟通道").Disabled(locked || len(snap.UnreachableEndpoints) == 0 || st.busy.Get()).OnClick(func() {
						st.RunAction(func() { _ = st.Coord.HideUnreachableEndpoints() })
					})
					ui.Button("一键恢复已隐藏端点").Disabled(len(snap.DisabledLedger.Items) == 0 || st.busy.Get()).OnClick(func() {
						st.RunAction(func() { _ = st.Coord.RestoreDisabledEndpoints() })
					})
				})
			})

			if len(snap.UnreachableEndpoints) == 0 && len(snap.DisabledLedger.Items) == 0 {
				ui.Text("当前未检测到活跃的多余虚拟端点。").Style(stSmall)
			} else {
				ui.Column().Style(s.Gap(5), s.Width(s.Fill)).Children(func() {
					for _, ep := range snap.UnreachableEndpoints {
						flowTag := "播放"
						if ep.Flow == audio.FlowCapture {
							flowTag = "录制"
						}
						ui.Row().Style(stSubtleRow, s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Padding(6, 10)).Children(func() {
							ui.Row().Style(stRowCenter, s.Grow(1), s.MinWidth(0)).Children(func() {
								statusBadge(flowTag, "neutral")
								ui.Text(ep.FriendlyName).Style(s.FontSize(12), s.SingleLine(true))
							})
							statusBadge("未改动", "neutral")
						})
					}
					for _, it := range snap.DisabledLedger.Items {
						ui.Row().Style(stSubtleRow, s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Padding(6, 10)).Children(func() {
							ui.Row().Style(stRowCenter, s.Grow(1), s.MinWidth(0)).Children(func() {
								statusBadge("账本", "ok")
								ui.Text(it.FriendlyName).Style(s.FontSize(12), s.SingleLine(true))
							})
							statusBadge("已隐藏", "ok")
						})
					}
				})
			}
		})
	})
}

func (st *UIState) compareDeviceCard(title, current, target string, aligned, alignEnabled bool) {
	lvl := "warn"
	badge := "待对齐"
	curColor := s.Palette.Warning
	if aligned {
		lvl = "ok"
		badge = "已对齐"
		curColor = s.Palette.Success
	} else if !alignEnabled {
		lvl = "neutral"
		badge = "保持原默认"
		curColor = s.Palette.Text
	}
	ui.Column().Style(stSubtleRow, s.Gap(6), s.Grow(1), s.Basis(0), s.MinWidth(0)).Children(func() {
		ui.Row().Style(stRowBetween).Children(func() {
			ui.Text(title).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.SingleLine(true))
			statusBadge(badge, lvl)
		})
		ui.Text("当前设备："+current).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(curColor), s.MaxLines(2))
		ui.Text("目标预设："+target).Style(stSmall, s.MaxLines(2))
	})
}
