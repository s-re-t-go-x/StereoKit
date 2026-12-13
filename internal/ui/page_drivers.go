package ui

import (
	"fmt"
	"path/filepath"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"stereo-kit/internal/driver"
)

func (st *UIState) pageDrivers() {
	ui.Column().Style(s.Gap(2)).Children(func() {
		ui.Text("驱动与工具").Style(stPageTitle)
		ui.Text("安全校验安装 VoiceMeeter Banana、VB-CABLE 与 VAC Lite 4.71，支持本地官方安装包证书指纹兜底").Style(stMuted)
	})

	card("核心音频组件状态", func() {
		ui.Dynamic(func() {
			snap := st.snap.Get()
			for _, id := range []driver.DriverID{driver.DriverBanana, driver.DriverVBCable, driver.DriverVACLite} {
				did := id
				entry := driver.Catalog[did]
				dst := snap.Drivers[did]

				lvl := "warn"
				switch dst.Readiness {
				case driver.ReadinessReady:
					lvl = "ok"
				case driver.ReadinessMissing, driver.ReadinessUnknown:
					lvl = "error"
				}

				ui.Row().Style(stSubtleRow, s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(10)).Children(func() {
					ui.Column().Style(s.Gap(2), s.Width(240), s.NoShrink(true)).Children(func() {
						ui.Text(entry.DisplayName).Style(s.FontSize(13), s.FontWeight(s.Semibold))
						ui.Text(entry.OfficialPageURL).Style(stSmall, s.SingleLine(true))
					})
					ui.Box().Style(s.Width(165), s.NoShrink(true)).Children(func() {
						statusBadge(dst.Readiness.String(), lvl)
					})
					ui.Row().Style(stRowWrap).Children(func() {
						ready := dst.Readiness == driver.ReadinessReady
						if did == driver.DriverBanana {
							if ready {
								ui.Button("重新安装").Style(stCompactBtn).Disabled(st.busy.Get()).OnClick(func() {
									st.RunAction(func() { _ = st.Coord.ReinstallBanana() })
								})
								ui.Button("检查升级").Style(stCompactBtn).Disabled(st.busy.Get()).OnClick(func() {
									st.RunAction(func() { _ = st.Coord.InstallBananaWinGet(true) })
								})
							} else {
								ui.PrimaryButton("WinGet 安装").Disabled(st.busy.Get()).OnClick(func() {
									st.RunAction(func() { _ = st.Coord.InstallBananaWinGet(false) })
								})
								if dst.SetupAPIPresent {
									ui.Button("检查升级").Style(stCompactBtn).Disabled(st.busy.Get()).OnClick(func() {
										st.RunAction(func() { _ = st.Coord.InstallBananaWinGet(true) })
									})
								}
							}
						} else {
							if ready {
								ui.Button("重新安装").Style(stCompactBtn).Disabled(st.busy.Get()).OnClick(func() {
									st.RunAction(func() { _ = st.Coord.InstallOfficialDriver(did) })
								})
							} else {
								ui.PrimaryButton("官网校验安装").Disabled(st.busy.Get()).OnClick(func() {
									st.RunAction(func() { _ = st.Coord.InstallOfficialDriver(did) })
								})
							}
						}
						ui.Button("选择本地安装包...").Style(stCompactBtn).Disabled(st.busy.Get()).OnClick(func() {
							st.pickLocalDriverPackage(did)
						})
					})
				})
			}
		})
	})

	card("官方源地址与安全校验", func() {
		bannerBox("所有官网自动下载均校验 HTTPS 限域与固定 SHA-256 + Authenticode 发布者指纹；提权安装经 %ProgramFiles% 受保护 ACL 临时目录执行。首次安装虚拟声卡若显示「已安装（需重启电脑生效）」，请重启系统后再继续。", "accent")

		ui.Column().Style(stSubtleRow, s.Gap(4)).Children(func() {
			for _, id := range []driver.DriverID{driver.DriverBanana, driver.DriverVBCable, driver.DriverVACLite} {
				entry := driver.Catalog[id]
				ui.Text(fmt.Sprintf("%s: %s", entry.DisplayName, entry.OfficialPageURL)).Style(s.FontSize(11), s.Font("monospace"), s.TextColor(s.Palette.TextMuted))
			}
		})

		ui.Row().Style(stRowWrap).Children(func() {
			for _, id := range []driver.DriverID{driver.DriverBanana, driver.DriverVBCable, driver.DriverVACLite} {
				entry := driver.Catalog[id]
				ui.Button("打开 " + entry.DisplayName + " 官网").Style(stCompactBtn).OnClick(func() {
					if c := ui.Current(); c != nil {
						c.OpenURL(entry.OfficialPageURL)
					}
				})
			}
		})
	})

	card("常用目录快捷入口", func() {
		ui.Row().Style(stRowWrap).Children(func() {
			ui.Button("Voicemeeter 配置目录").Style(stCompactBtn).OnClick(func() {
				st.RunAction(func() { _ = st.Coord.OpenFolder(st.Coord.Paths().VMDocumentsDir) })
			})
			ui.Button("Banana 安装目录").Style(stCompactBtn).OnClick(func() {
				exe := st.snap.Peek().Edition.BananaExe
				if exe == "" {
					st.toast("未检测到 Banana 安装路径")
					return
				}
				st.RunAction(func() { _ = st.Coord.OpenFolder(filepath.Dir(exe)) })
			})
			ui.Button("浏览器模板目录").Style(stCompactBtn).OnClick(func() {
				st.RunAction(func() { _ = st.Coord.OpenFolder(st.Coord.Paths().TemplatesDir) })
			})
		})
	})
}

func (st *UIState) pickLocalDriverPackage(id driver.DriverID) {
	st.pickFiles("选择本地官方安装包 (.zip 或 .exe)", "安装包", []string{"zip", "exe"}, false, func(paths []string) {
		chk, cerr := st.Coord.CheckLocalDriver(id, paths[0])
		if cerr != nil {
			st.Coord.Logs().Add("error", "本地安装包安全校验未通过", cerr.Error())
			st.dispatchToUI(func() {
				st.SyncNow()
				st.toast("本地安装包安全校验未通过：" + cerr.Error())
			})
			return
		}
		st.dispatchToUI(func() {
			st.localPkgCheck.Set(chk)
			st.localPkgOpen.Set(true)
		})
	})
}
