# AGENTS.md — 立体音配置助手（StereoKit / `stereo-kit`）工作区指南

> **用途**：AI 助手或开发者打开本工作区时，先阅读本文件即可掌握项目定位、技术栈、性能红线、安全不变量与文档索引。

---

## 1. 项目定位

- **项目名称**：立体音配置助手（**StereoKit**，模块名 `stereo-kit`，当前版本 `v1.0.0`）。
- **设计定位**：从零面向 Windows 平台打造的纯 Go 原生工具，由程序按内置规则与自建配置完成音频路由与浏览器环境准备（不依赖第三方预置配置文件）。
- **目标平台**：**100% Windows x64 专属**（不支持 macOS / Linux），单文件可执行程序 `StereoKit.exe`。
- **核心受众**：
  1. **不太懂电脑的新手用户**：双击即开，按“快速配置” 3 步向导完成 VoiceMeeter Banana 环境安装、自建立体音配置与系统声音对齐、多浏览器 Profile 生成（默认直接放入各浏览器 `User Data` 目录），并在完成后通过“统一复查”面板一键打开各项系统窗口逐项核对。
  2. **制作者 / 运维人员**：使用高级配置器调整自建 Banana XML、排查核心音频与不可达端点清理、制作/瘦身/导出单浏览器或合集 Profile 模板 ZIP 包，以及批量导入与独立目录克隆（交由外部 Profile 工具统一管理）。
- **发布与校验基线**：内置真实 Banana 配置样本 [banana_sample_real.xml](internal/voicemeeter/testdata/banana_sample_real.xml) 与全量单元测试/无头界面测试（`ui.NewTester`）；CI/CD 工作流位于 [.github/workflows/release.yml](.github/workflows/release.yml)。

---

## 2. 技术栈锁定（Tech Stack Lock-in）

- **Go 工具链**：Go `1.27.5+`（`CGO_ENABLED=0`，纯 Go 编译，无 GCC/MinGW 依赖）。
- **UI 框架**：`github.com/egoist/mygo` 的 **纯 Go 原生 `ui` 包**（Direct3D 11 GPU 渲染 + CPU 兜底绘制）：
  - **零 WebView2 运行时依赖**（不受精简版 Win10 缺少 WebView2 影响）。
  - **零 .NET 运行时依赖**。
  - **零 Node.js / Bun / 前端构建产物依赖**。
  - 视图模型采用保留式（Retained-mode）单次构建 + 信号驱动（`ui.NewSignal`，后台通过 `win.Update` 投递回主线程），支持 `ui.NewTester` 无头视图单元测试。
  - **远端 `go.mod` 约定**：`go.mod` 模块名为 `stereo-kit`；当前锁定 `github.com/egoist/mygo v1.0.0-beta.9`、`golang.org/x/sys v0.50.0`、`golang.org/x/net v0.64.0` 与 `golang.org/x/text v0.44.0`（见 `go.sum`）。
- **正式发布构建命令**：
  ```powershell
  go build -trimpath -tags mygo_noinspector -ldflags "-s -w -H=windowsgui -X github.com/egoist/mygo.production=1" -o dist/StereoKit.exe ./cmd/stereo-kit
  ```
  - 注：若修改 `cmd/stereo-kit/app.manifest` 或 `internal/ui/icon.svg`，须在仓库根目录运行 `go run cmd/stereo-kit/gen_syso.go` 重新生成 `cmd/stereo-kit/resource_windows.syso` 与 `cmd/stereo-kit/app.ico`（CI 仅在 `.syso` 缺失时自动执行）。

---

## 3. 性能红线（Performance Hard Rules）

1. **严禁在状态检测或刷新流程中拉起 `powershell.exe`**：
   - 检测 VB-CABLE 与 VAC Lite 驱动必须直接调用 Windows `setupapi.dll`（`SetupDiGetClassDevsW` + `GUID_DEVCLASS_MEDIA`）或 Core Audio 设备枚举，耗时控制在数毫秒内。
2. **严禁使用 `tasklist.exe` 轮询进程**：
   - 进程检查必须直接调用 Win32 `kernel32.dll` 的 `CreateToolhelp32Snapshot` + `Process32FirstW/NextW` + `QueryFullProcessImageNameW` + `ProcessIdToSessionId`。
3. **绝对不阻塞 UI 主线程**：
   - 窗口启动初始化、全部状态刷新、文件扫描、下载安装、XML 载入核验与浏览器克隆必须在后台 goroutine 中并发执行，通过 `win.Update(...)` 将状态安全投递回 UI 主线程。
   - 目标指标：冷启动首屏 `< 300ms`，单次全量状态并发刷新 `< 50ms`，单文件 EXE 体积 `< 20MB`。

---

## 4. 不可妥协的核心约束与业务不变量

所有代码实现必须严格遵守 `docs/04-security-and-invariants.md` 定义的全部底线，核心要点如下：

1. **Banana 专属 + Potato 共存保护（硬门禁）**：
   - 本工具仅针对 **VoiceMeeter Banana**。启动和执行音频操作前必须先检测 **VoiceMeeter Potato**（`voicemeeter8.exe` / `voicemeeter8x64.exe` 进程、自启项、`Documents\Voicemeeter\Voicemeeter8_*.xml`）。
   - 一旦检测到 Potato 在用，自动开启保护锁：禁止禁用 B3/B4/B5/VAIO3 等端点，绝不终止 Potato 进程，绝不覆写 Potato 配置或自启项。
2. **Banana 不可达虚拟端点可逆禁用**：
   - 仅在确认纯 Banana 环境（无 Potato 在用）且经用户触发/确认时，通过 `IPolicyConfig::SetEndpointVisibility`（按需 UAC 提权）禁用 Banana 界面不可达的虚拟端点（如 `Out B3/B4/B5`、`VAIO3`、`In 1..8`、`Out A1..A5` 等）。
   - **绝对禁止**禁用任何物理声卡、VB-CABLE、VAC Lite 或 Banana 可达的 4 个核心端点（`Input`、`Aux Input`、`Out B1`、`Out B2`）。
   - 禁用前必须持久化已禁用的端点 ID 清单至 `%LOCALAPPDATA%\StereoKit\disabled_endpoints.json`，支持随时一键恢复。
3. **自建立体音配置（MME 共享输出 + Strip 1 留空静音 + 左右立体声摆位矩阵）**：
   - 由 `internal/voicemeeter/builder.go` 自建 Banana 模板配置：
     - **物理输入 `Strip 1`**：默认留空并静音（`Mute = 1`、`A1..B2 = 0`、`Gain = 0.0 dB`）；
     - `Strip 2`：固定接入 `CABLE Output (VB-Audio Virtual Cable)`（`MME`），**极左声道**（`Pan_x = -0.5, Pan_y = 0.0`），仅点亮 **`A1 = 1`**（`Gain = 0.0 dB`）；
     - `Strip 3`：固定接入 `Line 1 (Virtual Audio Cable)`（`MME`），**极右声道**（`Pan_x = +0.5, Pan_y = 0.0`），仅点亮 **`A1 = 1`**（`Gain = 0.0 dB`）；
     - `Strip 4`（虚拟 VAIO）：**极左声道**（`Pan_x = -0.5, Pan_y = 0.5`），点亮 **`A1 = 1` + `B1 = 1`**（`Gain = 0.0 dB`）；
     - `Strip 5`（虚拟 AUX）：**极右声道**（`Pan_x = +0.5, Pan_y = 0.5`），点亮 **`A1 = 1` + `B2 = 1`**（`Gain = 0.0 dB`）；
     - **物理输出 `A1`（扬声器/耳机）**：固定使用 **`MME`** 驱动（共享模式，配合关闭独占防止多应用抢占）；切换系统默认音频前通过 Core Audio 预捕获当前物理默认播放设备（排除 Voicemeeter/VB-CABLE/VAC 虚拟设备），并在界面提供过滤后的物理播放设备下拉框供手动确认微调（若当前默认已为虚拟设备则回退至下拉列表首项）；
     - **配置落盘与启动挂载**：Documents 目录通过 `SHGetKnownFolderPath(FOLDERID_Documents)` 解析（兼容 OneDrive 重定向）；MME 设备名遵循 `MAXPNAMELEN`（31 字符）截断规则。自建 XML 原子写入 `<Documents>\Voicemeeter\立体音_YYYYMMDDHHMMSS.xml`（下划线拼接至秒，不静默覆盖），写入落盘后将路径挂载到 Banana 专属 `Load Settings on Startup`（`HKCU\VB-Audio\VoiceMeeter` 下 `VMB_StartupFile` + `VMB_UseStartupFile = 1`），绝不触碰 Potato 键值及 `install`/`nbLaunch`/`done` 等授权状态键。
4. **系统声音默认对齐可选、A1 独占模式关闭 + 按浏览器 4 通道成对独立路由**：
   - 快速配置阶段默认启用“对齐 Windows 全局默认播放（`Voicemeeter Input`）与录制（`Voicemeeter Out B1`）”选项（3 角色复核回滚）；若用户取消勾选，则跳过 `SetDefaultEndpoint`，完整保留原先的物理默认播放与录制设备；
   - 快速配置阶段默认自动关闭**仅当前所选 `A1` 物理播放设备**的 Windows 独占模式（`IPolicyConfig::SetPropertyValue` 设置 `{b3f8fa53-0004-438e-9003-51a46e139bfc}, pid=3/4 = 0`，不额外增加首页勾选项），防止多应用抢占物理耳机；修改前按 `EndpointID` 原子持久化原状态至 `%LOCALAPPDATA%\StereoKit\exclusive_mode_state.json`，并在 `系统声音` 页提供独立的关闭/恢复按钮；
   - 在主规划（`internal/audio/app_routing.go`）中实现**按浏览器 4 通道成对固定独立路由**：
     - 4 个成对固定槽位：`虚拟 VAIO`（`Voicemeeter Input` + `Out B1`，优先 Chrome）、`虚拟 AUX`（`Voicemeeter Aux Input` + `Out B2`，优先 Edge）、`VB-CABLE`（`CABLE Input` + `CABLE Output`，优先 Brave）、`VAC Line 1`（`Line 1` 播放 + `Line 1` 录制，优先 SRWare Iron）；（注：系统默认播放 `Voicemeeter Input` 与默认录制 `Out B1` 会与 `虚拟 VAIO` 槽位重合——未单独分配的应用声音进入 Strip 4 → A1+B1 并混入 VAIO 槽位麦克风，为已确认的预期效果）；
     - 支持“先排除独立使用物理设备的浏览器 → 第一轮理想匹配 → 第二轮由 Vivaldi / 自定义浏览器自动顺延补空槽 + 同 `.exe` 互斥自动对调”；
     - 标记为**“独立使用物理设备”**的浏览器显式将**播放端**绑定到所选物理 `A1`，并将**录制端**显式绑定到切换默认设备前预捕获的**物理默认录制设备**（排除虚拟声卡；若无可用物理麦则不绑定录制端并提示用户），绕开 Voicemeeter 全局默认虚拟设备并与 `A1 (MME)` 共享并存；
     - 写入采用 WinRT `IAudioPolicyConfigFactory::SetPersistedDefaultAudioEndpoint`（传运行时 PID，顺序探测已知 Win10/Win11 IID）：若目标浏览器正在运行则直接复用现有 PID（根进程优先）；若未运行则通过受 `JobObject`（`JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE`）托管的临时独立 `--user-data-dir` + `--headless=new` 静音 WebAudio 探测拉起（仅在挂载 Job 期间短暂停顿后 `ResumeThread`），读取 PID 并写入持久化规则（或恢复系统默认）后立即关闭 Job 并清理该临时目录。变更持久化至 `%LOCALAPPDATA%\StereoKit\app_audio_routing.json`（支持一键恢复系统默认）；若当前 Windows 版本不兼容该接口，则安全降级为输出 4 通道对照表 + 一键打开 `ms-settings:apps-volume`。快速配置第 2 步默认勾选自动执行 4 通道分配（可取消）。
5. **浏览器模板与双模式 Profile 生成（禁止生成快捷方式）**：
   - 支持 **5 款主展示内置浏览器**（Google Chrome、Microsoft Edge、Brave、SRWare Iron、Vivaldi）与 **6 款按已安装自动显现的次级内置浏览器**（Naver Whale、Opera GX、Opera、Cent Browser、Thorium、Chromium），加上 `StartMenuInternet` 自动发现与多个自定义/便携 Chromium 浏览器（软件自身配置固定保存在 `%LOCALAPPDATA%\StereoKit\`）。
   - **自定义浏览器添加与安全删除**：支持直接选择 `.exe` 或桌面 `.lnk` 快捷方式（`IShellLinkW` 只读解析目标 `.exe`、名称及 `--user-data-dir` 参数），选后自动防撞名（跳过 `chrome.exe` 等通用名取上层产品名）并探测同级/父级 `User Data` / `Profile` 目录（支持手动微调或按浏览器单独覆盖），按规范化完整 `.exe` 路径去重存至 `custom_browsers.json` 并三处同步；删除已被音频通道绑定的自定义浏览器时先弹窗确认同步解绑。
   - **全局批量导入与合集包**：支持一次多选多个单浏览器 `.zip` 或直接导入 1 个“多浏览器合集包 `.zip`”，经安全解压校验后按清洗边界校验的 `template.meta.json -> browser_id`（`ResolveTemplateDir` 限制于两级模板目录内）自动归类分发（缺失归属时内联指派），并通过统一的多浏览器清单表一次勾选多个浏览器批量生成（内置 `embed/` 模板含 `embed_overrides/{brave,edge,whale}/` 覆盖预设，或外部 ZIP；每浏览器上限 `3` 份、默认 `1` 份）；目录复制与 ZIP 打包自动跳过符号链接及非常规文件。
   - **双存放模式（默认直接放进各浏览器 `User Data`，可选独立目录）**：
     - **默认模式（`默认 User Data 子 Profile`）**：直接在各浏览器 `User Data` 下新建子 Profile 目录（默认每个勾选浏览器 **`1` 份**，目录名 **`Profile-Stereo01`**，浏览器内显示名 **`立体音 01`**）；当目标浏览器**已完全关闭且未加锁**时自动将其注册进 `Local State`（`profile.info_cache` / `profiles_order`，写入前在同目录生成非覆盖 `.stereokit-YYYYMMDDHHMMSS.bak` 备份），**当浏览器正在运行时**不修改现有 `Local State`、`Default/` 或已有日常 `Profile *` 并提示通过 `--profile-directory=...` 首次拉起注册（始终不强杀进程）；同时提供可选的**“写入浏览器音频实验项”**（默认不勾；勾选时必须检测目标浏览器已完全关闭、仅合并 `browser.enabled_labs_experiments` 且写前生成 `.bak` 备份，界面提示作用于该浏览器全部 Profile）以及分浏览器 **`flags` 手动对照表**（一键复制 `chrome://flags/...` 等 URL 与 Disabled 目标值）；
     - **可选模式（`独立目录 --user-data-dir`）**：弹窗选定根目录按浏览器分目录克隆完整独立 `User Data`（清洗 `client_id`），供外部 Profile 管理工具统一接管。
   - **绝不生成任何 `.lnk` 桌面快捷方式**；母版制作、瘦身脱敏与导出单浏览器/合集 `.zip` 作为附带快捷制作工具提供。
6. **统一手动复查工作台**：
   - 提供专门的 `统一复查` 页面，让用户在配置完成后可一站式快速打开 VoiceMeeter Banana 窗口、声音播放/录制选项卡、应用音量与设备首选项（实时联动 4 通道分配状态）、开机启动设置、配置与 Profile 输出目录，逐项打勾复查。
7. **线性 XML / 原子替换 / VBAN 确认 / 驱动校验 / 进程、COM 与提权边界**：
   - 线性 XML 解析（`<= 8 MiB`）与 XML 1.0 控制字符清洗；VBAN 风险展示（禁止重复 `status="0"` 覆盖已检出的启用态）+ SHA-256 绑定；仅使用校验绝对路径后的 `VoicemeeterRemote64.dll` 单次登录 + `Command.Load` 读回核验（脚本回退拒绝控制字符/引号）；全部 Windows 系统 DLL 一律通过 `windows.NewLazySystemDLL` 加载；`Toolhelp32` 同句柄核验仅结束当前会话 Banana；VB-CABLE / VAC Lite 官网自动下载采用固定 SHA-256 + 厂商证书双校验，Banana 采用 WinGet（优先解析 `FOLDERID_LocalAppData\Microsoft\WindowsApps\winget.exe`，含 `0x8A150014` 时回退至清单查询 + `download.vb-audio.com` 固定域名下载与 SHA-256 校验）/ VB-Audio 证书校验，且三者均支持“选择本地安装包”兜底（本地 `.exe` 提权前后均做 Authenticode 证书指纹校验，本地 `.zip` 提权前展示 SHA-256、强制校验 64 位源哈希并用 `FOLDERID_ProgramFiles` 定位受保护目录，经固定 `payload<ext>` 与 `128 MiB` 常规文件上限二次核验后解压并校验内嵌 `.exe` 证书指纹）；`internal/shortcut` 仅用于 VoiceMeeter 自启项读写与自定义浏览器 `.lnk` 只读解析，原生自启支持 8.3 短路径解析且绝不为本工具添加自启；Core Audio / WinRT（MTA）与 IShellLink（STA）通过专用 `internal/comthread` 锁定 OS 线程串行执行；按需提权子进程严格遵守 **SEC-11**（经 `windows.EscapeArg` 传参、批处理负载 `<= 64 KiB`、不触碰 HKCU/`%LOCALAPPDATA%`/Documents、对禁用与恢复列表均独立重验白名单并检查 Potato 锁、跳过单实例，经 `ShellExecuteExW("runas")` 通过进程退出码 `0 / 2..6` 回传状态）。

---

## 5. 文档阅读顺序

在新工作区接手时，建议按以下顺序阅读文档：

1. [README.md](README.md) — 面向用户的使用说明、开发者构建命令与目录索引
2. [docs/01-product-design.md](docs/01-product-design.md) — 产品定位、6 大页面设计、核心音频与浏览器路由设计
3. [docs/02-technical-architecture.md](docs/02-technical-architecture.md) — Go 包结构、Potato 共存保护、端点禁用/恢复、Windows 底层常量与 CI/CD 流水线
4. [docs/03-browser-profile-spec.md](docs/03-browser-profile-spec.md) — 多浏览器发现、母版瘦身与双模式 Profile 生成规格
5. [docs/04-security-and-invariants.md](docs/04-security-and-invariants.md) — 安全基线（SEC-01 ~ SEC-11）与边界契约
6. [docs/05-data-model-and-structure.md](docs/05-data-model-and-structure.md) — SOLID 数据模型、核心结构定义与单向依赖图（DAG）
7. [docs/security-audit-report.md](docs/security-audit-report.md) — 应用安全审计报告与验证记录
