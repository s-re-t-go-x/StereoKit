# 立体音配置助手（StereoKit）

免费、免安装的 Windows 桌面小工具（仅需一个 `StereoKit.exe`，双击即可使用），帮助你轻松完成 **VoiceMeeter Banana** 左右声道立体音设置、系统声音整理、多浏览器独立声音通道分配，以及独立浏览器配置目录生成。

> **适用系统**：Windows 10 / Windows 11（64 位 `x64`）。无需额外安装 .NET、WebView2 或任何运行库。

---

## 它能帮你做什么？

- **一键装齐驱动与工具**：自动检查 VoiceMeeter Banana、VB-CABLE、VAC Lite 4.71 是否已就位；缺哪项直接点安装，新装虚拟声卡需要重启电脑时还会明确提醒。
- **自动配好左右立体音**：一键生成并载入清晰的 5 通道左右声道配置（不再误把物理麦克风串进来，也不让多个软件互相抢占监听耳机）。
- **多浏览器各走各的声音通道**：自动把 Chrome、Edge、Brave、SRWare Iron（以及 Vivaldi 或你手动添加的浏览器）分别分配到 `虚拟 VAIO`、`虚拟 AUX`、`VB-CABLE`、`VAC Line 1` 四个互不干扰的通道，还能指定某个浏览器直接走物理耳机和物理麦克风。
- **生成干净独立的浏览器环境**：默认在浏览器原有资料目录里新建一个独立的 `Profile-Stereo01`（显示名 **“立体音 01”**），也可以按需输出到独立文件夹，完全不影响你平时登录的账号与日常记录。
- **自带一站式“统一复查”**：配完之后不用再到处翻找 Windows 控制面板，在一个页面里挨个点开窗口核对、打勾确认即可收尾。

---

## 快速上手（3 步完成）

### 下载与启动

1. 从本项目的 GitHub Releases 页面下载 `StereoKit.exe`（或下载压缩包后解压出 `StereoKit.exe`）。
2. 直接双击 `StereoKit.exe` 启动，**不需要手动“以管理员身份运行”**。
   - **关于安全提示**：因开源版本尚未购买商业数字签名证书，首次运行时 Windows Defender SmartScreen 可能会弹出提示，点击 **“更多信息” → “仍要运行”** 即可。操作过程中仅在修改系统音频设备保护或安装驱动时按需弹出系统权限确认框（UAC），确认内容无误后点“是”即可。

### 操作步骤

1. **第 1 步 · 安装软件与虚拟声卡**
   - 打开软件默认停留在 **“快速配置”** 页，检查 `VoiceMeeter Banana`、`VB-CABLE`、`VAC Lite 4.71` 三项的状态。
   - 若提示未安装，可点击对应的 **“WinGet 安装”**、**“官网校验安装”**，或点击 **“本地包...”** 选择你自己从官网下载好的 `.zip` / `.exe` 安装包。
   - **重要提示**：刚装完虚拟声卡或 VoiceMeeter 后，如果状态显示 **“已安装（需重启电脑生效）”**，请先保存手头工作并**重启一次电脑**，重启后再继续第 2 步。
2. **第 2 步 · 应用立体音配置并对齐系统声音**
   - 在下拉列表中确认你平时听声音的耳机或音箱（作为主监听输出 `Output A1`）。
   - 根据需要勾选或保留下方 3 个默认选项（对齐系统默认播放与录制设备、自动分配本机浏览器 4 通道路由、隐藏 Banana 界面用不到的多余虚拟通道），点击 **“一键应用配置”**。
3. **第 3 步 · 批量生成浏览器 Profile 目录（可选）**
   - 勾选需要使用的浏览器并选择每个浏览器生成的份数（默认 `1` 份，目录名 `Profile-Stereo01`，浏览器内显示名 `立体音 01`）；如有提前准备好的模板压缩包，可点击 **“导入模板 ZIP...”** 导入。
   - 点击生成按钮，即可在不改动日常主资料的前提下完成准备。
4. **收尾 · 进入“统一复查”核对**
   - 点击底部的 **“进入统一复查”**，依次点击右侧按钮打开 VoiceMeeter 主窗口、系统声音播放/录制页、应用音量设置、开机启动项和配置文件夹核对，确认无误后点击 **“标记已复核”**，全部显示 `已复核 6 / 6` 即配置完成。

---

## 软件 6 个页面一览

左侧导航栏分为“引导主线”与“进阶工作台”两组：

| 侧边栏页面 | 面向场景 | 主要用途 |
| :--- | :--- | :--- |
| **快速配置** | 新手默认首页 | 3 步向导一站式完成驱动检查与安装、立体音配置与系统声音对齐、浏览器 Profile 批量生成。 |
| **统一复查** | 配置完后的最终核对 | 提供 6 项一键快捷打开入口（Banana 窗口、播放/录制设备页、应用音量、开机自启、输出目录）并逐项打勾。 |
| **立体音配置** | 进阶音频微调与 XML 管理 | 查看 5 通道左右声道与 `A1 / B1 / B2` 路由预览，支持导出/导入自定义 XML、测试应用与设置 Banana `-h` 隐藏自启。 |
| **系统声音** | 分浏览器路由与系统清理 | 分为“浏览器 4 通道路由”（支持指定浏览器直出物理 `A1` 与物理麦）和“设备对齐与清理”（默认设备对比恢复、A1 独占模式开关、多余虚拟通道可逆隐藏）。 |
| **浏览器模板** | 批量模板生成与母版制作 | 一览本机检测到的全部浏览器及自定义浏览器（支持 `.exe` / `.lnk` 添加），批量导入单包或合集 `.zip`、切换子 Profile / 独立目录两种生成方式、查看 `flags` 手动对照表及制作/瘦身/导出模板。 |
| **驱动与工具** | 驱动检查、安装与快捷入口 | 查看组件版本与官方校验源、触发 WinGet 升级/官网重装或本地包校验安装，以及快速打开常用配置文件夹。 |

---

## 安全与可恢复保障

- **保护正在使用的 VoiceMeeter Potato**：只要检测到你的电脑正在运行或开机启动 VoiceMeeter Potato，软件会自动锁定通道清理功能，绝不隐藏 Potato 依赖的通道，也不关闭 Potato 进程或改动它的配置与自启。
- **不强关浏览器、不覆盖日常资料**：不会强行结束你正在打开的浏览器窗口；不会在桌面生成任何快捷方式；写入浏览器 `Local State` 前会自动在同目录生成带时间戳的 `.bak` 备份；默认跳过已存在的同名目录，防止覆盖原有日常资料。
- **所有系统设置都能一键还原**：在 **“系统声音”** 页面里，你可以随时恢复原来的默认播放/录制设备、恢复所选物理 `A1` 的独占模式设置、恢复被隐藏的虚拟声卡，或把浏览器声音分配还原回系统默认。
- **绝不触碰本机安全与自启**：本工具自身绝不写入任何开机自启项，也绝不提供关闭杀毒软件或添加安全软件排除项的功能；官方驱动下载强制通过 HTTPS 校验文件哈希与厂商数字签名。
- **生成的文件保存在哪里**：
  - 软件状态、记录账本与导入模板缓存：`%LOCALAPPDATA%\StereoKit\`
  - 自建 VoiceMeeter 配置文件：`文档\Voicemeeter\立体音_YYYYMMDDHHMMSS.xml`（自动兼容 OneDrive 文档重定向）

---

## 常见问题（FAQ）

<details>
<summary><b>1. 装完虚拟声卡后，为什么还是提示“已安装（需重启电脑生效）”？</b></summary>

Windows 安装虚拟声卡驱动后，很多时候需要重启一次系统才能完成新音频端点的初始化。在重启前强行运行第 2 步会导致找不到虚拟设备，因此软件会主动提醒并阻断，重启电脑后再重新打开本工具即可正常使用。

</details>

<details>
<summary><b>2. 为什么“隐藏多余虚拟通道”按钮点不了？</b></summary>

为了防止误伤同时使用 **VoiceMeeter Potato** 的电脑，只要检测到 Potato 正在运行或已设置开机自启，隐藏功能就会自动锁定。如果只是磁盘里曾经安装过 Potato 的残留文件且确认不需要保护，可以在 **“系统声音 → 设备对齐与清理”** 中按界面提示点击 **“确认无需保护 Potato”** 后再执行隐藏。

</details>

<details>
<summary><b>3. 某些 Windows 系统下提示“应用级浏览器路由不兼容”怎么办？</b></summary>

由于 Windows 针对单个应用的音频端点指定接口属于非公开接口，若未来系统版本变动导致接口不兼容，软件会安全停用自动写入，并在 **“系统声音 → 手工对照与系统音量入口”** 中提供 **4 通道对照表** 与 **“打开应用音量设置”** 按钮，照表在系统设置页面手动选择即可。

</details>

<details>
<summary><b>4. 不需要用了怎么清理或卸载？</b></summary>

本工具本身免安装、无后台服务。卸载前建议先到 **“系统声音”** 中恢复你不希望保留的修改（如还原隐藏通道、恢复默认设备或重置浏览器路由），随后直接删除 `StereoKit.exe` 以及 `%LOCALAPPDATA%\StereoKit\` 文件夹即可；`文档\Voicemeeter\` 下的 `.xml` 配置文件由你自行决定是否保留。

</details>

---

## 开发者与源码构建

本部分面向需要阅读源码、二次开发或自行编译的开发者。

- **技术栈与构建环境**：Windows x64（`windows/amd64`）、Go `1.27.5+`、`CGO_ENABLED=0`；界面基于纯 Go 原生 `github.com/egoist/mygo v1.0.0-beta.9`（Direct3D 11 渲染 + CPU 兜底，无 WebView2 / Node.js / .NET 依赖）。
- **常用开发与构建命令**（在仓库根目录执行）：
  - 静态检查：`go vet ./...` 与 `go vet -tags mygo_noinspector ./...`
  - 漏洞扫描：`go run golang.org/x/vuln/cmd/govulncheck@v1.10.0 ./...`
  - 全量单元测试与无头 UI 测试：`go test -count=1 ./...`
  - 重建图标与清单资源（仅当修改 [internal/ui/icon.svg](internal/ui/icon.svg) 或 [cmd/stereo-kit/app.manifest](cmd/stereo-kit/app.manifest) 时运行）：`go run cmd/stereo-kit/gen_syso.go`
  - 正式单文件打包：
    ```powershell
    go build -trimpath -tags mygo_noinspector -ldflags "-s -w -H=windowsgui -X github.com/egoist/mygo.production=1" -o dist/StereoKit.exe ./cmd/stereo-kit
    ```
- **CI / GitHub Release**：[.github/workflows/release.yml](.github/workflows/release.yml) 仅通过 `workflow_dispatch` 手动触发（不会在 `push` 或 `pull_request` 时自动运行），在 `windows-2025` Runner 上拆分为最小权限的 `build`（`contents: read` + `govulncheck` 门禁 + 全量测试 + 构建）与 `release`（`contents: write`，无代码检出）双作业，支持指定 `version`、`prerelease`、`notes`、`publish_release` 与 `overwrite_release`，版本号默认从 [cmd/stereo-kit/app.manifest](cmd/stereo-kit/app.manifest) 解析，产生产物：`StereoKit.exe`、`StereoKit-<ver>-windows-amd64.zip`、`build-info.json` 与 `SHA256SUMS.txt`。

### 目录结构与技术文档

```text
stereo-kit/
├── .github/workflows/release.yml     # 仅手动触发的测试、安全检查与双作业最小权限发布工作流
├── AGENTS.md                         # AI 助手与协作者工作区指南
├── README.md                         # 本文件：用户使用说明、开发命令与文档索引
├── go.mod / go.sum                   # module stereo-kit；Go 1.27.5；MyGo 与 x/sys 锁定
├── cmd/stereo-kit/                   # Composition Root、按需提权入口、清单与 .syso 资源生成
├── internal/
│   ├── app/                          # 单飞协调器、AppSnapshot/UserDraft 状态、按需 UAC 客户端
│   ├── audio/                        # Core Audio COM、默认设备对齐、A1 独占、端点隐藏、4 通道路由
│   ├── browser/                      # 11 内置 + 自动发现 + 自定义、内嵌模板、瘦身脱敏、克隆与 ZIP
│   ├── comthread/                    # LockOSThread + CoInitializeEx(MTA/STA) 专用 COM 线程执行器
│   ├── driver/                       # SetupAPI 检测、限域 HTTPS 下载、签名校验、提权代理与 WinGet
│   ├── filesafety/                   # KnownFolder 路径、原子写盘、JSONStore[T]、PE 版本与安全 ZIP
│   ├── review/                       # 统一手动复查快捷启动器（6 项核验映射）
│   ├── shortcut/                     # IShellLinkW + IPersistFile（LinkReader / LinkWriter 接口隔离）
│   ├── startup/                      # Startup 文件夹、Run 32/64、StartupApproved 与 Banana -h 自启
│   ├── ui/                           # MyGo 原生 6 大页面、主题图标与 ui.NewTester 无头测试
│   └── voicemeeter/                  # Banana/Potato 共存检测、自建 XML、线性解析、Remote64、进程控制
└── docs/
    ├── 01-product-design.md          # 产品定位、核心音频路由与六大页面交互设计
    ├── 02-technical-architecture.md  # Go 包设计、Potato 共存保护与 Windows 底层接口常量
    ├── 03-browser-profile-spec.md    # 多浏览器发现、母版瘦身与双模式 Profile 生成规格
    ├── 04-security-and-invariants.md # 安全基线与并发/权限边界契约（SEC-01 ~ SEC-11）
    ├── 05-data-model-and-structure.md# SOLID 数据模型、核心结构定义与单向依赖图（DAG）
    └── security-audit-report.md      # 安全审计报告与验证记录
```
