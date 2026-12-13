package ui

import (
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"stereo-kit/internal/app"
	"stereo-kit/internal/browser"
)

func (st *UIState) pageBrowser() {
	ui.Row().Style(stRowBetween).Children(func() {
		ui.Column().Style(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
			ui.Text("浏览器模板与 Profile 生成").Style(stPageTitle)
			ui.Text("默认直接放进各浏览器 User Data 作为子 Profile（Profile-Stereo01），绝不生成桌面快捷方式").Style(stMuted)
		})
		ui.Segmented(st.browserTab, "批量克隆目录", "母版制作（附带工具）").Style(s.NoShrink(true)).OnChange(func() {
			st.Coord.SetBrowserSubTab(st.browserTab.Peek())
		})
	})

	ui.Dynamic(func() {
		if st.browserTab.Get() == 1 {
			st.pageBrowserMasterTab()
		} else {
			st.pageBrowserCloneTab()
		}
	})
}

func (st *UIState) pageBrowserCloneTab() {
	card("全局模板导入与存放模式", func() {
		ui.Row().Style(stRowBetween).Children(func() {
			ui.Row().Style(stRowWrap).Children(func() {
				ui.Button("导入模板 ZIP（可多选/合集）").Style(stCompactBtn).OnClick(func() {
					st.pickAndImportTemplateZips()
				})
				ui.Button("+ 添加自定义浏览器").Style(stCompactBtn).OnClick(func() {
					st.openAddBrowserModal()
				})
			})
			ui.Segmented(st.storageModeIdx, "默认 User Data（子 Profile）", "独立目录 (--user-data-dir)").OnChange(func() {
				if st.storageModeIdx.Peek() == 1 {
					st.Coord.SetBrowserStorageMode(browser.ModeStandalone)
				} else {
					st.Coord.SetBrowserStorageMode(browser.ModeUserData)
				}
			})
		})

		ui.Show(func() bool { return st.storageModeIdx.Get() == 1 }, func() {
			ui.Row().Style(stSubtleRow, s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
				ui.Text(func() string {
					if v := st.standaloneDir.Get(); v != "" {
						return "独立输出根目录：" + v
					}
					return "独立输出根目录：尚未选择输出目录"
				}).Style(s.FontSize(12), s.Grow(1), s.MinWidth(0))
				ui.Button("选择输出根目录...").Style(stCompactBtn).OnClick(func() {
					st.pickDirectory("选择独立 Profile 输出根目录", true, func(dir string) {
						st.Coord.SetStandaloneRootDir(dir)
					})
				})
			})
		})
	})

	card("", func() {
		ui.Row().Style(stRowBetween).Children(func() {
			ui.Column().Style(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
				ui.Text("多浏览器清单表（默认每浏览器生成 1 份 Profile-Stereo01 / 立体音 01）").Style(stCardTitle)
				ui.Text("冲突保护：默认跳过已存在同名目录，不覆盖日常配置。").Style(stSmall)
			})
			ui.PrimaryButton("批量生成 Profile").Disabled(st.busy).OnClick(func() {
				st.RunAction(func() { _, _ = st.Coord.GenerateProfiles() })
			})
		})

		ui.Dynamic(func() {
			snap := st.snap.Get()
			draft := st.draft.Get()

			allSelected := true
			installedCount := 0
			var missingNames []string
			for _, b := range snap.Browsers {
				if !b.Installed && !b.IsCustom {
					missingNames = append(missingNames, b.ShortLabel)
					continue
				}
				installedCount++
				if !draft.CloneItems[b.ID].Checked {
					allSelected = false
				}
			}
			if installedCount == 0 {
				allSelected = false
			}
			allSig := ui.NewSignal(allSelected)

			ui.Row().Style(
				stSubtleRow,
				s.Direction(s.Horizontal),
				s.Align(s.Center),
				s.Gap(8),
				s.Padding(6, 10),
			).Children(func() {
				ui.Box().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
					ui.Checkbox(allSig, "全选 · 目标浏览器").OnChange(func() {
						st.Coord.SetAllCloneChecked(allSig.Peek())
					})
				})
				ui.Text("目录 · 模板 · 数量 · 操作").Style(s.FontSize(11), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
			})

			for _, b := range snap.Browsers {
				if !b.Installed && !b.IsCustom {
					continue
				}
				entry := b
				it := draft.CloneItems[entry.ID]
				if it.Count <= 0 {
					it.Count = 1
				}
				checkedSig := ui.NewSignal(it.Checked)
				tpls := snap.ImportedTemplates[entry.ID]

				ui.Row().Style(stRowBetween, s.Padding(8, 10), s.Radius(7), s.BorderWidth(1), s.BorderColor(s.Palette.Border)).Children(func() {
					ui.Column().Style(s.Gap(3), s.Grow(1), s.MinWidth(0)).Children(func() {
						ui.Checkbox(checkedSig, entry.DisplayName).OnChange(func() {
							next := it
							next.BrowserID = entry.ID
							next.Checked = checkedSig.Peek()
							st.Coord.SetCloneItem(next)
						})
						udLabel := entry.EffectiveUserDataDir
						if strings.TrimSpace(udLabel) == "" {
							udLabel = "未自动识别（请点「改路径」指定）"
						}
						ui.Textf("User Data: %s", udLabel).Style(stSmall, s.MaxLines(1))
					})

					ui.Row().Style(stRowCenter, s.NoShrink(true)).Children(func() {
						ui.Button("改路径").Style(stCompactBtn).OnClick(func() {
							st.udOverrideID.Set(entry.ID)
							st.udOverridePath.Set(entry.EffectiveUserDataDir)
							st.udOverrideOpen.Set(true)
						})
						if len(tpls) > 0 {
							tplOpts := []string{"内置极简"}
							labelToTplID := map[string]string{"内置极简": ""}
							seenNames := map[string]int{}
							for _, tm := range tpls {
								base := strings.TrimSpace(tm.Name)
								if base == "" {
									base = tm.ID
								}
								seenNames[base]++
							}
							curLabel := "内置极简"
							for _, tm := range tpls {
								base := strings.TrimSpace(tm.Name)
								if base == "" {
									base = tm.ID
								}
								lbl := base
								if seenNames[base] > 1 {
									lbl = fmt.Sprintf("%s (%s)", base, tm.ID)
								}
								tplOpts = append(tplOpts, lbl)
								labelToTplID[lbl] = tm.ID
								if it.Source == browser.SourceImported && it.TemplateID == tm.ID {
									curLabel = lbl
								}
							}
							tplSel := ui.NewSignal(curLabel)
							ui.Select(tplSel, tplOpts).Style(s.MinWidth(130)).OnChange(func() {
								next := it
								next.BrowserID = entry.ID
								chosenID := labelToTplID[tplSel.Peek()]
								if chosenID == "" {
									next.Source = browser.SourceBuiltin
									next.TemplateID = ""
								} else {
									next.Source = browser.SourceImported
									next.TemplateID = chosenID
								}
								st.Coord.SetCloneItem(next)
							})
						} else {
							statusBadge("内置模板", "neutral")
						}

						ui.Button("−").Style(stCompactBtn).OnClick(func() {
							next := it
							next.BrowserID = entry.ID
							next.Count = max(1, next.Count-1)
							st.Coord.SetCloneItem(next)
						})
						ui.Textf("%d 份", it.Count).Style(s.FontSize(12), s.MinWidth(32), s.TextAlign(s.Center), s.NoShrink(true))
						ui.Button("+").Style(stCompactBtn).OnClick(func() {
							next := it
							next.BrowserID = entry.ID
							next.Count = min(browser.MaxCloneCountPerBrowser, next.Count+1)
							st.Coord.SetCloneItem(next)
						})

						if entry.IsCustom {
							ui.Button("删除").Style(stCompactBtn).OnClick(func() {
								if st.Coord.IsBrowserBoundToAudio(entry.ID) {
									st.delBrowserID.Set(entry.ID)
									st.delBrowserName.Set(entry.DisplayName)
									st.delBrowserOpen.Set(true)
								} else {
									st.RunAction(func() { _ = st.Coord.RemoveCustomBrowser(entry.ID) })
								}
							})
						}
					})
				})
			}

			if len(missingNames) > 0 {
				ui.Text("未在本机检测到：" + strings.Join(missingNames, "、")).Style(stSmall)
			}
		})

		ui.Divider()

		syncNaming := func() {
			dp := strings.TrimSpace(st.dirPrefix.Peek())
			disp := strings.TrimSpace(st.displayPrefix.Peek())
			idx := st.draft.Peek().StartIndex
			if parsed, err := strconv.Atoi(strings.TrimSpace(st.startIndexText.Peek())); err == nil && parsed >= 1 {
				idx = parsed
			}
			st.Coord.SetCloneNaming(dp, disp, idx)
		}

		ui.Row().Style(
			s.Direction(s.Horizontal),
			s.Align(s.Stretch),
			s.Gap(10),
			s.Width(s.Fill),
		).Children(func() {
			ui.Column().Style(s.Gap(4), s.Grow(1), s.Basis(0), s.MinWidth(0)).Children(func() {
				ui.Text("目录前缀").Style(stSmall)
				ui.TextInput(st.dirPrefix).Placeholder("Profile-Stereo").OnChange(func() { syncNaming() })
			})
			ui.Column().Style(s.Gap(4), s.Width(100), s.NoShrink(true)).Children(func() {
				ui.Text("起始编号").Style(stSmall)
				ui.TextInput(st.startIndexText).Placeholder("1").OnChange(func() { syncNaming() })
			})
			ui.Column().Style(s.Gap(4), s.Grow(1), s.Basis(0), s.MinWidth(0)).Children(func() {
				ui.Text("浏览器内显示名").Style(stSmall)
				ui.TextInput(st.displayPrefix).Placeholder("立体音").OnChange(func() { syncNaming() })
			})
		})

		ui.Row().Style(stSubtleRow, s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
			ui.Text(func() string {
				dirName, dispName := st.previewProfileNaming()
				return fmt.Sprintf("命名预览：%s → 浏览器内显示「%s」", dirName, dispName)
			}).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(s.Palette.Accent))
			statusBadge("无桌面快捷方式", "ok")
		})

		ui.Row().Style(stRowWrap, s.Gap(14)).Children(func() {
			ui.Checkbox(st.skipExisting, "跳过已存在同名目录（默认 User Data 模式始终禁止覆盖）").OnChange(func() {
				st.Coord.SetCloneOptions(st.skipExisting.Peek(), st.cleanClientID.Peek())
			})
			ui.Checkbox(st.cleanClientID, "独立目录清洗 client_id（防多开串号）").OnChange(func() {
				st.Coord.SetCloneOptions(st.skipExisting.Peek(), st.cleanClientID.Peek())
			})
		})

		ui.Checkbox(st.writeLocalState, "写入浏览器音频实验项到 Local State（默认不勾选；要求浏览器已完全关闭，将自动备份 .bak 并作用于该浏览器全部 Profile）").OnChange(func() {
			st.Coord.SetWriteLocalStateFlags(st.writeLocalState.Peek())
		})

		flagsOpen := ui.NewSignal(false)
		ui.Collapsible("展开分浏览器 flags 手动对照表（可一键复制链接）", flagsOpen, func() {
			ui.Dynamic(func() {
				for _, b := range st.snap.Get().Browsers {
					if !b.Installed {
						continue
					}
					guide := browser.BuildManualFlagsGuide(b.ID, b.DisplayName)
					ui.Column().Style(stSubtleRow, s.Gap(5)).Children(func() {
						ui.Row().Style(stRowBetween).Children(func() {
							ui.Text(b.DisplayName).Style(s.FontSize(12), s.FontWeight(s.Semibold))
							statusBadge("均设为 Disabled", "neutral")
						})
						for _, it := range guide.Items {
							item := it
							ui.Row().Style(stRowBetween).Children(func() {
								ui.Text(item.URL).Style(s.FontSize(11), s.Font("monospace"), s.TextColor(s.Palette.TextMuted), s.Grow(1), s.MinWidth(0))
								ui.Button("复制链接").Style(stCompactBtn, s.NoShrink(true)).OnClick(func() {
									st.copyWithToast(item.URL, "已复制链接："+item.URL)
								})
							})
						}
					})
				}
			})
		})
	})

	ui.Dynamic(func() {
		snap := st.snap.Get()
		results := st.Coord.LastCloneResults()
		if len(results) == 0 {
			return
		}
		plan := st.Coord.LastCloneLaunchPlan()
		card("", func() {
			ui.Row().Style(stRowBetween).Children(func() {
				ui.Text("生成结果与衔接操作（无快捷方式）").Style(stCardTitle)
				ui.Row().Style(stRowWrap).Children(func() {
					st.launchAllProfilesButton(plan)
					ui.Button("复制路径清单").Style(stCompactBtn).OnClick(func() {
						var lines []string
						for _, item := range results {
							if item.Err == nil && item.FullPath != "" {
								lines = append(lines, item.FullPath)
							}
						}
						if len(lines) > 0 {
							st.copyWithToast(strings.Join(lines, "\n"), "已复制路径清单")
						}
					})
					ui.Button("复制推荐音频参数").Style(stCompactBtn).OnClick(func() {
						st.copyWithToast("--disable-features=WebRtcAllowInputVolumeAdjustment,ChromeWideEchoCancellation", "已复制推荐音频启动参数")
					})
				})
			})
			if hint := cloneResultsHint(plan); hint != "" {
				ui.Text(hint).Style(stSmall)
			}
			st.renderCloneResultRows(snap, results, false)
		})
	})
}

func cloneResultsHint(plan app.CloneLaunchPlan) string {
	if plan.AllStandalone {
		if plan.DeferredByCap > 0 {
			return fmt.Sprintf("已生成独立目录 Profile（批量测试每浏览器最多 1 个，其余 %d 个可逐行启动）", plan.DeferredByCap)
		}
		return "已生成独立目录 Profile"
	}
	if len(plan.Targets) == 0 {
		if plan.RegisteredCount > 0 {
			return fmt.Sprintf("已直接注册到 Local State（共 %d 个），无需启动浏览器，外部工具可直接读取", plan.RegisteredCount)
		}
		return ""
	}
	pending := len(plan.Targets) + plan.DeferredByCap
	prefix := ""
	if plan.RegisteredCount > 0 {
		prefix = fmt.Sprintf("已直写 %d 个；", plan.RegisteredCount)
	}
	if plan.DeferredByCap > 0 {
		return prefix + fmt.Sprintf("有 %d 个未写入 Local State，可关闭对应浏览器后重新生成静默注册，或批量拉起（每浏览器最多 1 个，其余 %d 个可逐行启动）", pending, plan.DeferredByCap)
	}
	return prefix + fmt.Sprintf("有 %d 个未写入 Local State，可关闭对应浏览器后重新生成静默注册，或点右侧按钮拉起注册", pending)
}

func (st *UIState) launchAllProfilesButton(plan app.CloneLaunchPlan) {
	if len(plan.Targets) == 0 {
		return
	}
	label := fmt.Sprintf("拉起待注册 (%d)", len(plan.Targets))
	if plan.AllStandalone {
		label = fmt.Sprintf("拉起测试 (%d)", len(plan.Targets))
	}
	ui.PrimaryButton(label).Style(stCompactBtn, s.NoShrink(true)).Disabled(st.busy).OnClick(func() {
		st.RunAction(func() {
			n, err := st.Coord.LaunchLastCloneResults()
			st.dispatchToUI(func() {
				if err != nil {
					st.toast(fmt.Sprintf("已启动 %d 个，部分启动失败（详见日志）", n))
				} else if plan.AllStandalone {
					st.toast(fmt.Sprintf("已启动 %d 个独立目录测试窗口", n))
				} else if plan.DeferredByCap > 0 {
					st.toast(fmt.Sprintf("已启动 %d 个（每浏览器最多 1 个），其余 %d 个可逐行启动或关闭浏览器后重新生成", n, plan.DeferredByCap))
				} else {
					st.toast(fmt.Sprintf("已启动 %d 个待注册 Profile，窗口加载后关闭即可写入 Local State", n))
				}
			})
		})
	})
}

func (st *UIState) renderCloneResultRows(snap app.AppSnapshot, results []browser.CloneResultItem, compact bool) {
	browserLabel := make(map[string]string, len(snap.Browsers))
	for _, b := range snap.Browsers {
		if strings.TrimSpace(b.ShortLabel) != "" {
			browserLabel[b.ID] = b.ShortLabel
		} else if strings.TrimSpace(b.DisplayName) != "" {
			browserLabel[b.ID] = b.DisplayName
		}
	}
	for _, r := range results {
		resItem := r
		bName := browserLabel[resItem.BrowserID]
		if bName == "" {
			bName = resItem.BrowserID
		}
		ui.Row().Style(stSubtleRow, s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
			if resItem.Err != nil {
				ui.Textf("%s / %s: 失败 (%v)", bName, resItem.ProfileDirName, resItem.Err).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
				return
			}
			tag := "已生成"
			lvl := "ok"
			if resItem.Skipped {
				tag = "已跳过（目录已存在）"
				lvl = "neutral"
			}
			ui.Column().Style(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
				ui.Row().Style(stRowCenter).Children(func() {
					ui.Textf("%s · %s", bName, resItem.ProfileDirName).Style(s.FontSize(12), s.FontWeight(s.Semibold))
					statusBadge(tag, lvl)
					switch resItem.LocalStateStatus {
					case browser.LocalStateRegWritten:
						statusBadge("已注册到 Local State", "ok")
					case browser.LocalStateRegExisting:
						statusBadge("已在 Local State", "ok")
					case browser.LocalStateRegNeedsLaunch:
						statusBadge("运行中 · 待拉起注册", "warn")
					case browser.LocalStateRegFailed:
						statusBadge("未注册 · 可拉起注册", "warn")
					}
				})
				if !compact {
					ui.Text(resItem.FullPath).Style(stSmall, s.MaxLines(1))
				}
			})
			ui.Row().Style(stRowCenter, s.NoShrink(true)).Children(func() {
				if !compact {
					ui.Button("打开目录").Style(stCompactBtn).OnClick(func() {
						st.RunAction(func() { _ = st.Coord.OpenFolder(resItem.FullPath) })
					})
				}
				showLaunch := !compact || resItem.Mode == browser.ModeStandalone ||
					(resItem.LocalStateStatus != browser.LocalStateRegWritten && resItem.LocalStateStatus != browser.LocalStateRegExisting)
				if showLaunch {
					launchLabel := "首次拉起注册"
					if resItem.Mode == browser.ModeStandalone {
						launchLabel = "临时测试"
					}
					ui.Button(launchLabel).Style(stCompactBtn).Disabled(st.busy).OnClick(func() {
						st.RunAction(func() {
							if err := st.Coord.LaunchProfileResult(resItem); err != nil {
								st.dispatchToUI(func() { st.toast("启动失败：" + err.Error()) })
							}
						})
					})
				}
				if !compact {
					ui.Button("复制启动参数").Style(stCompactBtn).OnClick(func() {
						st.copyWithToast(resItem.LaunchArgs, "已复制启动参数")
					})
				}
			})
		})
	}
}

func (st *UIState) pageBrowserMasterTab() {
	card("新建独立母版窗口", func() {
		ui.Text("新建独立母版窗口可自由安装扩展与调整设置；完成后关闭母版窗口，并在下方选中该母版执行瘦身与导出分享。").Style(stMuted)

		ui.Dynamic(func() {
			snap := st.snap.Get()
			var opts []string
			labelToID := map[string]string{}
			idToLabel := map[string]string{}
			for _, b := range snap.Browsers {
				if b.Installed {
					opts = append(opts, b.DisplayName)
					labelToID[b.DisplayName] = b.ID
					idToLabel[b.ID] = b.DisplayName
				}
			}
			if len(opts) == 0 {
				ui.Text("未检测到已安装浏览器").Style(stMuted)
				return
			}
			curLabel := idToLabel[st.masterBrowserID.Get()]
			if curLabel == "" {
				curLabel = opts[0]
			}
			selLabel := ui.NewSignal(curLabel)
			ui.Column().Style(s.Gap(8), s.Width(s.Fill)).Children(func() {
				ui.Row().Style(stRowWrap).Children(func() {
					ui.Select(selLabel, opts).Style(s.MinWidth(210)).OnChange(func() {
						st.masterBrowserID.Set(labelToID[selLabel.Peek()])
					})
					ui.TextInput(st.masterTplName).Placeholder("模板名称（可选，默认“浏览器名 母版”）").Style(s.Grow(1), s.MinWidth(180))
				})
				ui.Checkbox(st.masterWriteFlags, "新建母版时预写入推荐音频优化参数")
				ui.Row().Style(stRowWrap).Children(func() {
					ui.PrimaryButton("新建并打开母版窗口").Disabled(st.busy).OnClick(func() {
						bid := st.masterBrowserID.Peek()
						if bid == "" {
							bid = labelToID[opts[0]]
						}
						name := st.masterTplName.Peek()
						writeFlags := st.masterWriteFlags.Peek()
						st.RunAction(func() {
							dir, err := st.Coord.CreateMasterTemplate(bid, name, writeFlags, true)
							st.dispatchToUI(func() {
								if err != nil {
									st.toast("新建母版失败：" + err.Error())
									return
								}
								st.selectedMasterKey.Set(bid + "/" + filepath.Base(dir))
								st.lastTrimErr.Set("")
							})
						})
					})
				})
			})
		})
	})

	card("已有母版管理、瘦身脱敏与 ZIP 分享", func() {
		ui.Text("提示：含已安装扩展的模板跨电脑导入后，受浏览器 Secure Preferences 机器绑定校验影响，部分扩展可能需要重新启用或安装。").Style(stSmall)
		ui.Dynamic(func() {
			snap := st.snap.Get()
			browserLabel := map[string]string{}
			for _, b := range snap.Browsers {
				browserLabel[b.ID] = b.ShortLabel
			}

			type masterRow struct {
				Key       string
				BrowserID string
				Browser   string
				Meta      browser.TemplateMeta
				Dir       string
			}
			var rows []masterRow
			for bid, list := range snap.ImportedTemplates {
				bName := browserLabel[bid]
				if bName == "" {
					bName = bid
				}
				for _, m := range list {
					rows = append(rows, masterRow{
						Key:       bid + "/" + m.ID,
						BrowserID: bid,
						Browser:   bName,
						Meta:      m,
						Dir:       filepath.Join(st.Coord.Paths().TemplatesDir, bid, m.ID),
					})
				}
			}
			sort.Slice(rows, func(i, j int) bool {
				if !rows[i].Meta.CreatedAt.Equal(rows[j].Meta.CreatedAt) {
					return rows[i].Meta.CreatedAt.After(rows[j].Meta.CreatedAt)
				}
				if rows[i].BrowserID != rows[j].BrowserID {
					return rows[i].BrowserID < rows[j].BrowserID
				}
				return rows[i].Meta.ID < rows[j].Meta.ID
			})

			if len(rows) == 0 {
				bannerBox("当前还没有任何已创建或导入的母版，请先在上方点击「新建并打开母版窗口」或导入外部 ZIP。", "neutral")
				return
			}

			selKey := st.selectedMasterKey.Get()
			selIdx := 0
			for i, r := range rows {
				if r.Key == selKey {
					selIdx = i
					break
				}
			}
			cur := rows[selIdx]

			ui.Column().Style(s.Gap(6), s.Width(s.Fill)).Children(func() {
				for i, r := range rows {
					item := r
					selected := i == selIdx
					bg := colSubtleBg
					borderCol := s.Palette.Border
					mark := "○"
					if selected {
						bg = colAccentSoft
						borderCol = colAccentBorder
						mark = "●"
					}
					trimBadge := "未瘦身"
					trimLvl := "neutral"
					if !item.Meta.TrimmedAt.IsZero() {
						trimBadge = "已瘦身 · " + formatBytes(item.Meta.SizeAfterBytes)
						trimLvl = "ok"
					}
					title := strings.TrimSpace(item.Meta.Name)
					if title == "" {
						title = item.Meta.ID
					}

					ui.Row().Role(ui.RoleButton).Focusable().Label(fmt.Sprintf("%s %s %s", item.Browser, title, item.Meta.ID)).Style(
						s.Direction(s.Horizontal),
						s.Align(s.Center),
						s.Justify(s.SpaceBetween),
						s.Gap(8),
						s.Padding(8, 12),
						s.Radius(7),
						s.Background(bg),
						s.BorderWidth(1),
						s.BorderColor(borderCol),
						s.Cursor(s.CursorPointer),
						s.Width(s.Fill),
					).OnClick(func() {
						st.selectedMasterKey.Set(item.Key)
						st.lastTrimErr.Set("")
					}).Children(func() {
						ui.Row().Style(stRowCenter, s.Grow(1), s.MinWidth(0)).Children(func() {
							markCol := s.Palette.TextMuted
							if selected {
								markCol = s.Palette.Accent
							}
							ui.Text(mark).Style(s.FontSize(12), s.FontWeight(s.Bold), s.TextColor(markCol), s.NoShrink(true))
							statusBadge(item.Browser, "accent")
							ui.Text(title).Style(s.FontSize(13), s.FontWeight(s.Semibold), s.SingleLine(true))
							ui.Text(item.Meta.ID).Style(stSmall, s.SingleLine(true))
						})
						statusBadge(trimBadge, trimLvl)
					})
				}
			})

			curTitle := strings.TrimSpace(cur.Meta.Name)
			if curTitle == "" {
				curTitle = cur.Meta.ID
			}
			bannerBox(fmt.Sprintf("当前操作目标：%s · %s (%s)", cur.Browser, curTitle, cur.Meta.ID), "info")

			ui.Checkbox(st.masterSanitize, "脱敏防克隆串号（清理 Cookie、保存密码、历史记录与本地存储）")
			ui.Checkbox(st.masterWidevine, "保留 WidevineCdm 媒体 DRM 组件")

			ui.Row().Style(stRowWrap).Children(func() {
				ui.Button("打开母版窗口").Disabled(st.busy).OnClick(func() {
					st.RunAction(func() {
						if err := st.Coord.OpenExistingMasterWindow(cur.BrowserID, cur.Meta.ID); err != nil {
							st.dispatchToUI(func() { st.toast("打开母版窗口失败：" + err.Error()) })
						}
					})
				})
				ui.PrimaryButton("一键瘦身选中母版").Disabled(st.busy).OnClick(func() {
					san := st.masterSanitize.Peek()
					wv := st.masterWidevine.Peek()
					st.lastTrimmedLabel.Set(curTitle)
					st.lastTrimErr.Set("")
					st.RunAction(func() {
						rep, err := st.Coord.TrimMasterTemplate(cur.Dir, browser.TrimOptions{
							SanitizeIdentity: san,
							PreserveWidevine: wv,
						})
						st.dispatchToUI(func() {
							if err != nil {
								st.lastTrimErr.Set(err.Error())
								st.toast("母版瘦身失败：" + err.Error())
								return
							}
							st.toast(fmt.Sprintf("「%s」瘦身完成：节省 %.1f%%", curTitle, rep.SavedPercent))
						})
					})
				})
				ui.Button("导出选中单浏览器 ZIP...").Disabled(st.busy).OnClick(func() {
					st.exportSingleTemplateZip(cur.Dir, cur.BrowserID)
				})
				ui.Button("删除选中母版").Disabled(st.busy).OnClick(func() {
					st.RunAction(func() {
						err := st.Coord.DeleteMasterTemplate(cur.BrowserID, cur.Meta.ID)
						st.dispatchToUI(func() {
							if err != nil {
								st.toast("删除母版失败：" + err.Error())
								return
							}
							st.lastTrimErr.Set("")
							st.toast("已删除母版：" + curTitle)
						})
					})
				})
				ui.Button("导出多浏览器合集包 ZIP...").Disabled(st.busy).OnClick(func() {
					st.exportBundleZip()
				})
			})

			if trimErr := st.lastTrimErr.Get(); trimErr != "" {
				bannerBox("母版瘦身失败："+trimErr, "error")
			} else if rep := st.Coord.LastTrimReport(); rep != nil {
				lbl := st.lastTrimmedLabel.Get()
				prefix := "瘦身结果"
				if lbl != "" {
					prefix = fmt.Sprintf("「%s」瘦身结果", lbl)
				}
				bannerBox(fmt.Sprintf("%s：%s -> %s（节省 %.1f%%，清理 %d 项）",
					prefix, formatBytes(rep.BytesBefore), formatBytes(rep.BytesAfter), rep.SavedPercent, rep.RemovedCount), "ok")
			}
		})
	})
}

func (st *UIState) exportSingleTemplateZip(tplDir, browserID string) {
	if tplDir == "" {
		tpls := st.snap.Peek().ImportedTemplates[browserID]
		if len(tpls) > 0 {
			tplDir = filepath.Join(st.Coord.Paths().TemplatesDir, browserID, tpls[0].ID)
		}
	}
	if tplDir == "" {
		st.toast("当前没有可导出的母版目录")
		return
	}
	st.saveFile("导出单浏览器模板 ZIP", browserID+"-stereo-template.zip", "ZIP 文件", []string{"zip"}, func(out string) {
		if err := st.Coord.ExportSingleTemplateZip(tplDir, out); err != nil {
			st.dispatchToUI(func() { st.toast("导出失败：" + err.Error()) })
		} else {
			st.dispatchToUI(func() { st.toast("已导出单浏览器模板 ZIP") })
		}
	})
}

func (st *UIState) exportBundleZip() {
	snap := st.snap.Peek()
	draft := st.draft.Peek()
	byBrowser := make(map[string]string)
	for bid, list := range snap.ImportedTemplates {
		if len(list) == 0 {
			continue
		}
		chosenID := list[0].ID
		if it, ok := draft.CloneItems[bid]; ok && it.Source == browser.SourceImported && it.TemplateID != "" {
			for _, tm := range list {
				if tm.ID == it.TemplateID {
					chosenID = tm.ID
					break
				}
			}
		}
		byBrowser[bid] = filepath.Join(st.Coord.Paths().TemplatesDir, bid, chosenID)
	}
	if len(byBrowser) == 0 {
		st.toast("请先制作或导入至少 1 份浏览器模板")
		return
	}
	st.saveFile("导出多浏览器合集包 ZIP", "立体音全套合集.zip", "ZIP 文件", []string{"zip"}, func(out string) {
		if err := st.Coord.ExportBundleZip(byBrowser, out); err != nil {
			st.dispatchToUI(func() { st.toast("导出合集包失败：" + err.Error()) })
		} else {
			st.dispatchToUI(func() { st.toast("已导出多浏览器合集包 ZIP") })
		}
	})
}
