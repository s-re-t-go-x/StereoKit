package ui

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"stereo-kit/internal/browser"
)

func (st *UIState) allDialogs() {
	// 1. VBAN Risk Confirmation Modal (SEC-03)
	ui.Dialog(st.vbanOpen, func(panel ui.Element) {
		prev := st.vbanPreview.Peek()
		ui.Text("检测到外部 XML 已启用 VBAN 网络传输").Style(s.FontSize(16), s.FontWeight(s.Bold))
		ui.Text("应用该配置前，请核对下方经过过滤的目标地址、用途与文件 SHA-256 指纹：").Style(stMuted)
		for _, r := range prev.VBANRisks {
			ui.Textf("• [%s] %s | 目标: %s | 端口: %d | 状态: %s", r.Tag, r.Purpose, r.SanitizedHost, r.Port, r.RawStatus).Style(s.FontSize(12))
		}
		ui.Textf("SHA-256: %s", prev.SHA256).Style(s.FontSize(11), s.Font("monospace"), s.TextColor(s.Palette.TextMuted))
		ui.Row().Style(stRowWrap, s.Justify(s.End)).Children(func() {
			ui.Button("取消").OnClick(func() { st.vbanOpen.Set(false) })
			ui.PrimaryButton("确认风险并应用").OnClick(func() {
				st.vbanOpen.Set(false)
				st.RunAction(func() {
					_ = st.Coord.ApplyExternalXML(prev.SourcePath, prev.SHA256)
				})
			})
		})
	})

	// 2. Add Custom Browser (.exe / .lnk) Modal
	ui.Dialog(st.addBrowserOpen, func(panel ui.Element) {
		ui.Text("添加自定义 / 便携 Chromium 浏览器").Style(s.FontSize(16), s.FontWeight(s.Bold))
		ui.Text("可选择 .exe 可执行文件或桌面 .lnk 快捷方式（仅执行只读解析），自动防撞名并探测 User Data 目录。").Style(stMuted)
		ui.Row().Style(stRowCenter).Children(func() {
			ui.Button("选择 .exe / .lnk 文件...").OnClick(func() {
				st.pickFiles("选择自定义浏览器可执行文件或快捷方式", "浏览器程序或快捷方式", []string{"exe", "lnk"}, false, func(paths []string) {
					draft, rerr := st.Coord.ResolveCustomBrowserSelection(paths[0])
					st.dispatchToUI(func() {
						if rerr != nil {
							st.addErr.Set(rerr.Error())
							return
						}
						st.addErr.Set("")
						st.addName.Set(draft.Name)
						st.addExe.Set(draft.ExePath)
						st.addUD.Set(draft.UserDataDir)
						st.addFromLnk.Set(draft.AddedFromLnk)
					})
				})
			})
		})
		ui.Text("显示名称").Style(stSmall)
		ui.TextInput(st.addName).Placeholder("例如：Cent Browser")
		ui.Text("可执行文件路径 (.exe)").Style(stSmall)
		ui.TextInput(st.addExe).Placeholder(`C:\...\chrome.exe`)
		ui.Text("User Data 目录").Style(stSmall)
		ui.Row().Style(stRowCenter, s.Width(s.Fill)).Children(func() {
			ui.TextInput(st.addUD).Placeholder(`C:\...\User Data`).Style(s.Grow(1), s.MinWidth(0))
			ui.Button("浏览目录...").Style(stCompactBtn, s.NoShrink(true)).OnClick(func() {
				st.pickDirectory("选择浏览器 User Data 目录", false, func(dir string) {
					st.addUD.Set(dir)
				})
			})
		})
		ui.Dynamic(func() {
			if msg := st.addErr.Get(); msg != "" {
				bannerBox(msg, "error")
			}
		})
		ui.Row().Style(stRowWrap, s.Justify(s.End)).Children(func() {
			ui.Button("取消").OnClick(func() { st.addBrowserOpen.Set(false) })
			ui.PrimaryButton("确认添加").OnClick(func() {
				d := browser.CustomBrowserDraft{
					Name:         strings.TrimSpace(st.addName.Peek()),
					ExePath:      strings.TrimSpace(st.addExe.Peek()),
					UserDataDir:  strings.TrimSpace(st.addUD.Peek()),
					AddedFromLnk: st.addFromLnk.Peek(),
				}
				st.RunAction(func() {
					if _, err := st.Coord.AddCustomBrowser(d); err != nil {
						st.dispatchToUI(func() { st.addErr.Set(err.Error()) })
						return
					}
					st.dispatchToUI(func() { st.addBrowserOpen.Set(false) })
				})
			})
		})
	})

	// 3. Confirm Delete Bound Custom Browser
	ui.AlertDialog(
		st.delBrowserOpen,
		"移除自定义浏览器？",
		func() string {
			return fmt.Sprintf("浏览器「%s」当前已绑定到系统声音 4 通道或直出物理设备，移除后将同步解除该音频通道绑定（不会删除硬盘上的程序或 Profile 文件）。", st.delBrowserName.Get())
		},
		ui.AlertButton{Label: "取消"},
		ui.AlertButton{
			Label:       "确认移除并解绑",
			Destructive: true,
			OnClick: func() {
				id := st.delBrowserID.Peek()
				st.RunAction(func() { _ = st.Coord.RemoveCustomBrowser(id) })
			},
		},
	)

	// 4. Local Driver Package SHA-256 Confirmation (SEC-04 fallback)
	ui.Dialog(st.localPkgOpen, func(panel ui.Element) {
		chk := st.localPkgCheck.Peek()
		ui.Text("确认本地安装包信息").Style(s.FontSize(16), s.FontWeight(s.Bold))
		ui.Textf("驱动：%s | 文件：%s", chk.DriverID, chk.FilePath).Style(s.FontSize(12))
		if chk.CertValid && chk.ThumbprintMatch {
			ui.Textf("证书状态：已验证官方签名 (%s)", chk.CertThumbprint).Style(s.FontSize(12), s.TextColor(s.Palette.Success))
		} else {
			ui.Text("证书状态：ZIP 压缩包将在提权后于受保护目录解压并强制校验官方证书指纹（不匹配将中止）").Style(s.FontSize(12), s.TextColor(s.Palette.Warning))
		}
		ui.Textf("计算 SHA-256：%s", chk.ComputedSHA256).Style(s.FontSize(11), s.Font("monospace"))
		ui.Row().Style(stRowWrap, s.Justify(s.End)).Children(func() {
			ui.Button("取消").OnClick(func() { st.localPkgOpen.Set(false) })
			ui.PrimaryButton("核对无误，提权安装").OnClick(func() {
				st.localPkgOpen.Set(false)
				st.RunAction(func() {
					_ = st.Coord.InstallLocalDriver(chk.DriverID, chk.FilePath, chk.ComputedSHA256)
				})
			})
		})
	})

	// 5. Unassigned ZIP browser assignment
	ui.Dialog(st.assignZipOpen, func(panel ui.Element) {
		ui.Text("指派外部 ZIP 所属浏览器").Style(s.FontSize(16), s.FontWeight(s.Bold))
		ui.Text("以下模板包缺少 browser_id 字段，请选择目标浏览器后完成归位：").Style(stMuted)
		ui.Dynamic(func() {
			items := st.unassigned.Get()
			browsers := st.snap.Get().Browsers
			for _, u := range items {
				unassignedItem := u
				ui.Row().Style(stRowBetween).Children(func() {
					ui.Text(unassignedItem.ZipName).Style(s.FontSize(12))
					ui.Row().Style(stRowCenter).Children(func() {
						for _, b := range browsers {
							if !b.Installed && !b.IsCustom {
								continue
							}
							bid := b.ID
							ui.Button(b.ShortLabel).OnClick(func() {
								st.RunAction(func() {
									_ = st.Coord.AssignUnassignedTemplate(unassignedItem, bid)
									st.dispatchToUI(func() {
										cur := st.unassigned.Peek()
										var next []browser.UnassignedTemplate
										for _, x := range cur {
											if x.StageDir != unassignedItem.StageDir {
												next = append(next, x)
											}
										}
										st.unassigned.Set(next)
										if len(next) == 0 {
											st.assignZipOpen.Set(false)
										}
									})
								})
							})
						}
					})
				})
			}
		})
		ui.Row().Style(stRowWrap, s.Justify(s.End)).Children(func() {
			ui.Button("关闭").OnClick(func() {
				st.Coord.DiscardUnassignedTemplates(st.unassigned.Peek())
				st.unassigned.Set(nil)
				st.assignZipOpen.Set(false)
			})
		})
	})

	// 6. Per-browser User Data override dialog
	ui.Dialog(st.udOverrideOpen, func(panel ui.Element) {
		ui.Text("修改浏览器 User Data 目录").Style(s.FontSize(16), s.FontWeight(s.Bold))
		ui.Row().Style(stRowCenter, s.Width(s.Fill)).Children(func() {
			ui.TextInput(st.udOverridePath).Placeholder(`留空则恢复该浏览器默认 User Data 路径`).Style(s.Grow(1), s.MinWidth(0))
			ui.Button("浏览目录...").Style(stCompactBtn, s.NoShrink(true)).OnClick(func() {
				st.pickDirectory("选择浏览器 User Data 目录", false, func(dir string) {
					st.udOverridePath.Set(dir)
				})
			})
		})
		ui.Row().Style(stRowWrap, s.Justify(s.End)).Children(func() {
			ui.Button("恢复默认路径").OnClick(func() {
				id := st.udOverrideID.Peek()
				st.udOverrideOpen.Set(false)
				st.RunAction(func() { _ = st.Coord.SetUserDataOverride(id, "") })
			})
			ui.Button("取消").OnClick(func() { st.udOverrideOpen.Set(false) })
			ui.PrimaryButton("保存路径").OnClick(func() {
				id := st.udOverrideID.Peek()
				p := st.udOverridePath.Peek()
				st.udOverrideOpen.Set(false)
				st.RunAction(func() { _ = st.Coord.SetUserDataOverride(id, p) })
			})
		})
	})
}
