# 02 · 技术架构与 Windows 底层接口映射

## 1. Go 模块与目录结构

模块名称：`stereo-kit`，要求 Go `1.27.5+`，全程 `CGO_ENABLED=0`（性能与体积目标：冷启动 `< 300 ms`、全量并发刷新 `< 50 ms`、单文件 EXE `< 20 MB`；完整 SOLID 数据模型与单向依赖见 [05-data-model-and-structure.md](05-data-model-and-structure.md)）。

```text
stereo-kit/
├── go.mod
├── go.sum
├── AGENTS.md
├── README.md
├── cmd/
│   └── stereo-kit/
│       ├── main.go                  # Composition Root：装配适配器、单实例互斥、启动 MyGo 主窗口
│       ├── elevate.go               # SEC-11 按需提权子进程入口（仅读 CLI 参数、跳过单实例、独立重验白名单、退出码 0/2..6 回传）
│       ├── app.manifest             # Windows PerMonitorV2 DPI 感知 + Common Controls v6 清单
│       ├── app.ico                  # gen_syso.go 生成的多尺寸应用图标
│       ├── gen_syso.go              # 从 icon.svg 与 app.manifest 生成 app.ico 与 resource_windows.syso
│       └── resource_windows.syso    # 编入 EXE 的图标与清单资源
├── internal/
│   ├── app/
│   │   ├── state.go                 # AppSnapshot / UserDraft / LogRing（300 条环形日志）
│   │   ├── elevate.go               # 普通权限试探 + 按需 UAC 命令行提权客户端封装（合并批处理）
│   │   ├── coordinator.go           # 全局互斥操作锁 (exclusiveOp)、状态汇总、后台异步编排与 XML 导出
│   │   ├── coordinator_test.go      # Coordinator 编排与状态流转单测
│   │   └── quicksetup.go            # 首页“3步快速配置”（AlignDefaultAudio、AutoRouteBrowsers 等选项）与就绪度计算
│   ├── ui/
│   │   ├── icon.svg                 # 应用矢量图标源文件（嵌入主题与 gen_syso.go）
│   │   ├── theme.go                 # 样式包 (s.Of)、状态色徽标、间距与字体规范
│   │   ├── state.go                 # MyGo ui.Signal 绑定层（通过 win.Update 投递 Snapshot）
│   │   ├── shell.go                 # 主窗口布局：38px 标题栏 + 216px 分组侧边栏 + VoiceMeeter 微控卡 + 30px 状态栏与 156px 日志抽屉
│   │   ├── page_quick.go            # 页面 1：快速配置（3 步手风琴向导，支持驱动待重启半就绪态）
│   │   ├── page_vm.go               # 页面 2：5 通道立体声摆位与总线配置预览、自启管理
│   │   ├── page_audio.go            # 页面 3：系统声音（分段切换：4 通道浏览器路由 | 设备对齐、A1 独占与端点清理）
│   │   ├── page_browser.go          # 页面 4：多浏览器清单表、User Data 子 Profile/独立目录生成、可选实验项/Flags 对照、ZIP 与母版工具
│   │   ├── page_drivers.go          # 页面 5：驱动安装与快捷目录
│   │   ├── page_review.go           # 页面 6：统一手动复查工作台（固定列宽 + 联动 4 通道状态）
│   │   ├── dialogs.go               # 确认框、添加自定义浏览器(.exe/.lnk)、User Data 路径覆盖与批量导入 ZIP 弹窗
│   │   └── shell_test.go            # 基于 ui.NewTester 的无头界面交互与 Untracked() 校验测试
│   ├── voicemeeter/
│   │   ├── testdata/
│   │   │   └── banana_sample_real.xml # 真实 Banana Save Settings XML 样本
│   │   ├── editions.go              # Banana / Potato 双版本共存检测（进程、安装/Uninstall、自启、XML）
│   │   ├── builder.go               # 自建 Banana 模板 XML 与参数生成器（MME 31 字符名 + KnownFolder + Strip 1 留空）
│   │   ├── xml.go                   # 线性属性扫描器、Preview 解析、VBAN 网络风险扫描、核心参数提取
│   │   ├── remote.go                # 仅 VoicemeeterRemote64.dll 封装、单次登录、Command.Load 读回核验与 ShowWindow
│   │   ├── process.go               # Toolhelp32 + SessionId + 同句柄全路径核验（仅限 Banana）
│   │   ├── workflow.go              # ApplyStereoConfig / ApplyExternalXML（含启动配置挂载、菜单默认项与重启回退）
│   │   ├── remote_workflow_test.go  # Remote DLL 与工作流闭环单测
│   │   └── voicemeeter_test.go      # XML 扫描、自建配置与共存保护单测
│   ├── audio/
│   │   ├── interfaces.go            # DeviceEnumerator / PolicyController / AppAudioRouter 窄接口
│   │   ├── com.go                   # Core Audio COM（MMDeviceEnumerator / IPropertyStore / IPolicyConfig 含 bFxStore）
│   │   ├── preset.go                # 物理播/录双预捕获、双端预检、同名歧义拦截、3 角色复核与失败回滚
│   │   ├── visibility.go            # IPolicyConfig::SetEndpointVisibility 禁用不可达端点与持久化恢复
│   │   ├── exclusive.go             # IPolicyConfig::Get/SetPropertyValue 关闭/恢复所选 A1 物理播放设备独占模式与持久化账本
│   │   ├── app_routing.go           # 4 通道成对独立路由（物理直出含物理麦、JobObject 无头静音探测 PID + WinRT 多 IID 探测与降级对照）
│   │   └── audio_test.go            # Fake COM 单测（覆盖歧义/回滚/Potato 锁止/端点保护白名单）
│   ├── driver/
│   │   ├── catalog.go               # Banana / VB-CABLE / VAC Lite 校验元数据与 DriverReadiness 合并函数
│   │   ├── detect.go                # SetupAPI 毫秒级驱动检测（零 PowerShell 调用）
│   │   ├── download.go              # 限域 HTTPS 重定向下载、128MiB/120s 限制、临时文件发布
│   │   ├── verify.go                # 固定 SHA-256 + Authenticode 证书校验（官网及本地包兜底）
│   │   ├── broker.go                # 受保护目录 UAC 提权代理 (SEC-04)
│   │   ├── winget.go                # VB-Audio.Voicemeeter.Banana 安装/升级决策与 0x8A15002B / 0x8A150014 清单回退
│   │   └── driver_test.go           # 驱动检测、校验与 WinGet 单测
│   ├── comthread/
│   │   ├── worker.go                # LockOSThread + CoInitializeEx(MTA / STA) 专用 COM 线程执行器
│   │   └── worker_test.go           # COM 专用线程执行器单测
│   ├── startup/
│   │   ├── startup.go               # Startup 文件夹 + Run 32/64 + StartupApproved + 8.3/扩展路径规范化
│   │   └── startup_test.go          # 自启扫描与 Banana -h 补齐单测
│   ├── shortcut/
│   │   ├── lnk.go                   # IShellLinkW + IPersistFile COM（LinkReader 只读解析 + LinkWriter 仅限 VoiceMeeter 自启）
│   │   └── lnk_test.go              # 快捷方式参数提取与读写契约单测
│   ├── browser/
│   │   ├── embed/                   # //go:embed 内置立体音基础模板（First Run / Local State / Default/{Bookmarks,Preferences}）
│   │   ├── embed_overrides/         # brave / edge / whale 厂商覆盖预设（母版初始化与独立目录克隆时深度合并）
│   │   ├── discover.go              # 11 内置(5 主+6 次级) + StartMenuInternet 自动发现 + .lnk 解析/防撞名 + custom_browsers.json 管理
│   │   ├── template.go              # 母版创建、Local State 注册与可选实验项合并、Flags 对照表、独立窗口启动、占用检查
│   │   ├── trim.go                  # 白名单瘦身 + JSON 深度脱敏与体积统计
│   │   ├── clone.go                 # 默认 User Data 子 Profile（Profile-Stereo01）+ 可选独立 --user-data-dir 批量克隆
│   │   ├── archive.go               # 单浏览器与多浏览器合集包 .zip 导出、多选安全导入与 browser_id 自动归位
│   │   └── browser_test.go          # 浏览器发现、瘦身脱敏、双模式克隆与 ZIP 单测
│   ├── review/
│   │   ├── launchpad.go             # 统一手动复查快捷唤起（Banana 窗口、mmsys.cpl、ms-settings 等）
│   │   └── launchpad_test.go        # 复查映射与路径解析单测
│   └── filesafety/
│       ├── paths.go                 # %LOCALAPPDATA%\StereoKit\ 与 KnownFolder Documents\Voicemeeter 路径解析
│       ├── atomic.go                # Temp+Sync+ReplaceFileW/Rename、非覆盖备份 (.bak)、XML 原子写盘
│       ├── peversion.go             # Win32 version.dll 读取可执行文件固定 PE FileVersion
│       ├── store.go                 # 泛型 JSONStore[T] 原子读写 4 份持久化账本
│       ├── zip.go                   # 共享安全 ZIP 预检与解压（SEC-04 & SEC-08 统一入口）
│       └── filesafety_test.go       # 原子写盘、JSONStore 与 ZIP 安全校验单测
└── .github/
    └── workflows/
        └── release.yml              # 仅手动触发（workflow_dispatch）的最小权限双作业流水线（含 govulncheck 门禁与 Releases 发布）
```

---

## 2. 核心模块技术设计

### 2.1 VoiceMeeter Banana 与 Potato 共存检测（`internal/voicemeeter/editions.go`）

为了确保不误伤使用 **VoiceMeeter Potato** 的用户，必须同时检测以下 4 个信号源：
1. **安装路径**：
   - 探测标准 Program Files 目录及 HKLM(64/32)/HKCU `Uninstall` 注册表项：
   - Banana：`voicemeeterpro_x64.exe` / `voicemeeterpro.exe`
   - Potato：`voicemeeter8x64.exe` / `voicemeeter8.exe`
2. **活跃进程**（通过 `Toolhelp32` 枚举当前 Windows 会话）：
   - 检测 `voicemeeter8.exe` / `voicemeeter8x64.exe` 是否正在运行。
3. **开机自启动注册表与 Startup 文件夹**：
   - 检查是否存在指向 `voicemeeter8*.exe` 的有效自启项。
4. **Documents 配置痕迹**：
   - 检查 `<Documents>\Voicemeeter\Voicemeeter8_*.xml`（通过 `SHGetKnownFolderPath(FOLDERID_Documents)` 解析）是否存在。

**`EditionState` 保护决策**：
```go
type EditionState struct {
    BananaInstalled  bool
    BananaExe        string
    BananaRunning    bool
    BananaStartupXML string
    PotatoInstalled  bool
    PotatoRunning    bool
    PotatoAutostart  bool
    PotatoConfig     bool
    ProbeError       error // 探测失败时 Fail-Closed 默认开启安全锁
}

// PotatoSafeLock 在 Potato 正在运行、已配置开机自启或版本探测异常（Fail-Closed）时返回 true。
func (s EditionState) PotatoSafeLock() bool {
    return s.PotatoRunning || s.PotatoAutostart || s.ProbeError != nil
}
```
- 当 `PotatoSafeLock() == true` 时：
  - **锁定禁止禁用任何 Voicemeeter 虚拟端点**（防止把 Potato 依赖的 `B3` / `VAIO3` 禁掉）；
  - 若仅仅是磁盘上曾安装过 Potato（未运行、无自启），在 `系统声音` → `设备对齐与清理` 提供内联强提示与 `确认无需保护 Potato` 解锁按钮，确认后才允许清理 Banana 不可达端点；
  - 进程终止与自启修改模块**永久忽略** `voicemeeter8*.exe`，只操作 Banana。

---

### 2.2 Banana 不可达虚拟端点禁用与可逆恢复（`internal/audio/visibility.go`）

Banana 的虚拟声卡驱动安装包或同机驱动往往会在系统声音面板里暴露超过 Banana 界面自身支持的通道（如 `B3`、`B4`、`B5`、`VAIO3` 等），导致小白选设备时眼花缭乱。

- **底层 COM 接口**：
  - 使用 `CLSID_PolicyConfigClient` (`870af99c-171d-4f9e-af0d-e63df40c2bc9`) 与 `IID_IPolicyConfig` (`f8679f50-850a-41cf-9c72-430f290290c8`)；
  - 调用 vtable 槽位 **`[14] SetEndpointVisibility(wszDeviceId *uint16, bVisible int32)`**（`0 = 禁用/隐藏`，`1 = 启用`）。
  - **权限说明与普通权限试探**：先以当前普通权限直接调用一次 `SetEndpointVisibility`，仅当返回 `E_ACCESSDENIED (0x80070005)` 时才通过 `ShellExecuteExW("runas")` 拉起按需提权子进程（遵守 **SEC-11**，父进程预先写好恢复账本、仅经 CLI 传递参数、子进程对禁用列表与恢复列表均独立重验白名单并校验 Potato 锁）。
- **严格白名单/目标分类规则**（先枚举 `DEVICE_STATE_ACTIVE | DEVICE_STATE_DISABLED` 全量端点）：
  1. **非 Voicemeeter 设备（永久禁止触碰）**：所有物理扬声器、耳机、麦克风、显卡音频、`VB-Audio Virtual Cable (CABLE)`、`Virtual Audio Cable (Line 1)`。
  2. **Banana 界面可达核心端点（永久禁止禁用）**：
     - 播放端：`VoiceMeeter Input`（VAIO）、`VoiceMeeter Aux Input`（AUX）
     - 录制端：`VoiceMeeter Out B1`（或旧命名 `VoiceMeeter Output`）、`VoiceMeeter Out B2`（或旧命名 `VoiceMeeter Aux Output`）
  3. **Banana 不可达候选端点（仅在 `!PotatoSafeLock()` 时允许禁用）**：
     - 明确属于 VB-Audio Voicemeeter 系列但不属于上述 4 个核心端点的虚拟端点，例如：`VoiceMeeter Out B3`、`VoiceMeeter Out B4`、`VoiceMeeter Out B5`、`VoiceMeeter VAIO3 Input`、`VoiceMeeter VAIO3 Output`、`VoiceMeeter In 1..8`、`VoiceMeeter Out A1..A5` 等。
- **可逆持久化账本**：
  - 执行禁用前，将本次禁用的 `{EndpointID, FriendlyName, Flow, DisabledAt}` 写入 `%LOCALAPPDATA%\StereoKit\disabled_endpoints.json`。
  - 任何时候点击“一键恢复已禁用端点”，按该文件调用 `SetEndpointVisibility(id, 1)` 还原并触发全量 `Refresh()` 更新状态。

### 2.2.1 所选 `A1` 物理播放设备独占模式关闭与恢复（`internal/audio/exclusive.go`）

为配合 `A1` 使用 `MME` 共享模式并防止多个应用抢占物理耳机，在应用配置阶段默认关闭独占模式，同时在 `系统声音` 页提供独立控制：

- **作用范围硬限定**：**仅针对当前用户选作 `Output A1` 的那一个物理播放设备**（校验非 Voicemeeter / VB-CABLE / VAC 虚拟设备）；绝不批量改动其他物理麦克风/扬声器或虚拟端点。
- **底层 COM 调用（不修改 `TrustedInstaller` 注册表 ACL）**：
  - 复用 `CLSID_PolicyConfigClient` / `IID_IPolicyConfig` 的 `GetPropertyValue` 与 `SetPropertyValue` 读取并设置以下两个属性键（`VT_UI4`）：
    - `{b3f8fa53-0004-438e-9003-51a46e139bfc}, pid=3`（允许应用程序独占控制该设备，`0 = 关闭` / `1 = 开启`）
    - `{b3f8fa53-0004-438e-9003-51a46e139bfc}, pid=4`（给与独占模式应用程序优先，`0 = 关闭` / `1 = 开启`）
  - 读取时遇 `E_NOTFOUND (0x80070490)` 或 `VT_EMPTY` 默认视为 `true`；恢复时若 `exclusive_mode_state.json` 无对应记录，按 `(true, true)` 恢复。
- **权限试探与提权合并、可逆持久化**：
  - 先以当前普通权限直接调用 `SetPropertyValue` 试探一次，返回 `E_ACCESSDENIED (0x80070005)` 时再走按需 UAC 提权（遵守 **SEC-11**）。在首页“一键应用”同时勾选隐藏不可达端点且均需提权时，将两项操作**合并为单次按需 UAC 命令行批处理**，减少弹窗次数。
  - 写入 `0` 之前由父进程先读取并按 `EndpointID` 索引持久化原 `{EndpointID, FriendlyName, OrigAllowExclusive, OrigExclusivePriority, ModifiedAt}` 至 `%LOCALAPPDATA%\StereoKit\exclusive_mode_state.json`（多设备独立记录，切换不同 `A1` 后各自准确展示与恢复）。

---

### 2.3 自建 Banana 立体音配置生成（MME 固定输出 + Strip 1 留空）（`internal/voicemeeter/builder.go`）

由 Go 代码结构化生成标准 Banana XML：

- **固定通道与留空通道分配**：
  - Windows `MME` 接口设备名受 `MAXPNAMELEN`（最多 **31** 个 UTF-16 字符）限制，例如 `CABLE Output (VB-Audio Virtual Cable)` 在 MME 下截断为 `CABLE Output (VB-Audio Virtual `；`Strip 2 / 3` 的 `<InputDev>` 与 `Output A1` 的 `<OutputDev index='1'>` 固定写入 `type='1'`（MME）并按 31 字符截断规则写入（字段格式与 `internal/voicemeeter/testdata/banana_sample_real.xml` 保持一致）。
  - `Strip 1`（`Strip[0]`）：**默认留空且静音**（`Mute = 1`，`A1..B2 = 0`，`Gain = 0.0`）
  - `Strip 2`（`Strip[1]`）：`CABLE Output (VB-Audio Virtual `（`MME`，31 字符截断），`Pan_x = -0.5, Pan_y = 0.0`（极左），`A1 = 1`（其余 `0`），`Gain = 0.0`
  - `Strip 3`（`Strip[2]`）：`Line 1 (Virtual Audio Cable)`（`MME`），`Pan_x = +0.5, Pan_y = 0.0`（极右），`A1 = 1`（其余 `0`），`Gain = 0.0`
  - `Strip 4`（`Strip[3]`，虚拟 VAIO）：`Pan_x = -0.5, Pan_y = 0.5`（极左），`A1 = 1, B1 = 1`（其余 `0`），`Gain = 0.0`
  - `Strip 5`（`Strip[4]`，虚拟 AUX）：`Pan_x = +0.5, Pan_y = 0.5`（极右），`A1 = 1, B2 = 1`（其余 `0`），`Gain = 0.0`
  - 上述 5 个 Strip 各 `9` 项参数（`Mute / Gain / Pan_x / Pan_y / A1 / A2 / A3 / B1 / B2`）与 `Bus[0].Gain` 共 **46 项浮点参数**纳入 `Command.Load` 后的 Remote DLL 读回核验范围（容差 `<= 0.02`）。
- **物理输出 `A1` 选定（固定 `MME` + 预捕获/过滤下拉）**：
  - `OutputDev index='1'`（物理输出 `A1`，扬声器/耳机）驱动类型**固定为 `MME`**（共享模式，配合关闭 `A1` 独占模式），通过 `PhysicalOutputSelection` 结构体传入（`MMEName` 按 31 字符截断）；
  - 在将系统默认设备切至 Voicemeeter 之前，通过 Core Audio 同步预捕获当前物理默认播放与录制设备（过滤掉 Voicemeeter / VB-CABLE / VAC 虚拟设备）自动预填；若当前 Console 默认已是虚拟设备，则播放与录制端均回退至各自过滤后的首个活跃物理设备；
  - 在界面提供过滤虚拟声卡后的物理播放设备下拉列表供用户确认或微调。
- **RecordDirectory 与文件落盘挂载**：
  - Documents 目录统一通过 `SHGetKnownFolderPath(FOLDERID_Documents)` 解析（兼容 OneDrive 重定向，后文 `<Documents>` 均指该真实目录）。
  - `<RecordDirectory>` 使用当前用户的 `<Documents>\Voicemeeter`（XML 转义并过滤非法控制字符），绝不硬编码其他机器路径。
  - 自建配置原子写入 `<Documents>\Voicemeeter\立体音_YYYYMMDDHHMMSS.xml`（下划线拼接至秒；若同秒冲突自动附加 `_1.._999` 序号，绝不静默覆盖）。
  - 写入落盘且 `Sync()` 完成后，在同一应用闭环内更新 `HKCU\VB-Audio\VoiceMeeter` 下 Banana 专属启动加载键 `VMB_StartupFile`（`REG_SZ` = 该 XML 绝对路径）与 `VMB_UseStartupFile`（`REG_DWORD = 1`）挂载到 `Load Settings on Startup`，并顺手写入 6 项菜单默认项（`AutoRestart=1`、`AutoRestartAll=1`、`SysTray=1`、`DelayedStartS=5`、`SysTrayShowOnRun=0`、`HideMode=1`），随后经 Remote DLL `Command.Load` 载入并读回核验（若 Banana 正在运行先执行 `5s` 热加载，失败时温和停止不强杀、`Logout()`、重写启动默认键、`-h` 隐藏重启并等待最多 `8s`，再执行 `12s` `LoadAndVerify`）。

---

### 2.4 按浏览器 4 通道成对独立音频路由（`internal/audio/app_routing.go`）

采用 **“4 个成对固定通道槽位 + 偏好优先自动顺延 + 物理设备直出隔离”** 模型：

1. **4 个成对固定通道定义（`ChannelSlot`）**：（注：系统默认播放 `Voicemeeter Input` 与默认录制 `Out B1` 会与 `vaio` 槽位重合，未单独路由的应用声音将进入 Strip 4 → A1+B1 并混入 VAIO 槽位麦克风，为设计预期行为）

| Slot ID | 通道名 | 对应 Banana | 固定播放端点 (Render) | 固定录制端点 (Capture) | 偏好浏览器 |
| :--- | :--- | :--- | :--- | :--- | :--- |
| `vaio` | 虚拟 VAIO | Strip 4 | `Voicemeeter Input` | `Voicemeeter Out B1` | `chrome` |
| `aux` | 虚拟 AUX | Strip 5 | `Voicemeeter Aux Input` | `Voicemeeter Out B2` | `edge` |
| `cable` | VB-CABLE | Strip 2 | `CABLE Input` | `CABLE Output` | `brave` |
| `line1` | VAC Line 1 | Strip 3 | `Line 1 (Virtual Audio Cable)` | `Line 1 (Virtual Audio Cable)` | `iron` |

2. **自动分配与互斥算法（`AutoAssignBrowsers`）**：
   - 输入本机已探测浏览器列表（含 5 主内置、6 次级内置、`StartMenuInternet` 自动发现与 `custom_browsers.json` 中注册的自定义/便携 `.exe`）与用户标记的 `IsolatedPhysicalBrowsers`；
   - 从 `系统声音` 或 `浏览器模板` 任一入口添加/移除自定义浏览器后，均立即同步参与 4 通道下拉选项、第 2 轮空槽顺延补位与 `IsolatedPhysicalBrowsers`；
   - 第一轮：排除已标记独立物理直出的浏览器后，按 `chrome -> vaio`、`edge -> aux`、`brave -> cable`、`iron -> line1` 填入对应槽位；
   - 第二轮：收集未入槽的其余已安装浏览器（如 `vivaldi`、次级内置浏览器、`auto-*` 与自定义 `.exe`），按顺序依次填入仍为空的槽位；
   - 手动调整时按 `.exe` 绝对路径做**互斥校验**（若目标浏览器已在其他位置，自动对调/移出原槽）。

3. **独立直出物理设备（`IsolatedPhysicalBrowsers`）**：
   - 标记为独立使用物理设备的浏览器不仅退出 4 个虚拟槽位，还会显式调用应用音频策略将其**播放端**绑定到当前所选物理 `A1` 设备，并将**录制端**显式绑定到切换默认设备前预捕获的**物理默认录制设备**（排除虚拟声卡；若无可用物理麦则不绑定录制端并提示用户），防止当全局默认设备为 `Voicemeeter Input` / `Out B1` 时该浏览器被意外卷入虚拟通道。

4. **底层接口、持久化与 Fail-Closed 降级**：
```go
type ChannelSlot string // "vaio" | "aux" | "cable" | "line1" | "physical_a1"

type AppAudioRule struct {
    BrowserID       string
    ExePath         string
    Slot            ChannelSlot
    PlaybackID      string
    RecordingID     string
}

type AppAudioRouter interface {
    GetAppAudioEndpoints(exePath string) (playbackID, recordID string, err error)
    ApplyRoutingPlan(plan []AppAudioRule) error
    ResetRoutingPlan(rules []AppAudioRule) error // 部分恢复失败时返回 PartialResetError 保留未清除规则
}
```
- **持久化账本与降级补充**：写入前先读取既有 `%LOCALAPPDATA%\StereoKit\app_audio_routing.json` 并按 `.exe` 合并新旧规则落盘，确保应用期间任意浏览器均留有恢复记录；全部写入成功后自动对此次被移出路由的旧 `.exe` 调用 `ResetRoutingPlan` 恢复默认并收敛账本为最新规则（支持随时一键恢复至系统默认）；当 OS 4 通道路由尚未应用或处于脏态时，由 `ResolveFallbackCaptureRanking` 向生成的浏览器 Profile `Preferences` 写入虚拟录制端点偏好排序。
- **WinRT 接口多 IID 顺序探测、PID 获取与降级兜底**：
  - 底层通过 `RoGetActivationFactory("Windows.Media.Internal.AudioPolicyConfig", &iid, &fac)` 按有序 IID 表顺序探测 Win11/Win10 `IAudioPolicyConfigFactory`：`Win11-22H2+`（`ab3d4648-e242-459f-b02f-541c70306324`，`Set` 槽位 `25` / `Get` 槽位 `26`）与 `Win10-1903+`（`2a59116d-6c4f-45e0-a74f-707e3fef9258`，`Set` 槽位 `22` / `Get` 槽位 `23`）；端点 ID 经 `\\?\SWD#MMDEVAPI#<id>#{e6327cad-dcec-4949-ae8a-991e976a79d2}`（播放）或 `{2eef81be-33fa-4800-9670-1cd474972c3f}`（录制）封装传递，写入全部 3 个 `Role`（查询读取 `RoleMultimedia`）；
  - **PID 获取规则**：若目标浏览器当前已有运行进程，直接复用首个被接口接受的现成 PID（`cmd/stereo-kit/main.go` 中根进程优先于子进程，绝不触碰用户窗口）；若当前未运行，则通过受 `JobObject`（`JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE`）托管的临时独立 `--user-data-dir`（`stereokit-audio-probe-*`）+ `--headless=new` 静音 WebAudio 探测页面拉起（先 `CREATE_SUSPENDED` 绑定 Job 后立即 `ResumeThread` 轮询 `queryJobPIDs` 至多 `4s`），写入或重置持久化策略后立即关闭 Job 并删除临时目录，绝不干扰用户日常浏览器进程与原 Profile；
  - 若所有已知 IID 在当前系统均不可用，**Fail-Closed** 明确报错、不破坏现有状态，并在界面生成可复制的 4 通道成对对照表与一键打开 `ms-settings:apps-volume` 引导手工微调。
- **与快速配置开关配合**：快速配置支持 `QuickSetupOptions.AlignDefaultAudio`（默认 `true`）与 `QuickSetupOptions.AutoRouteBrowsers`（默认 `true`）；当用户取消全局默认对齐时保留原先物理默认设备，仍可由本模块对 4 通道浏览器单独路由。

---

### 2.5 统一手动复查快捷打开映射（`internal/review/launchpad.go`）

| 复查项 | 打开方式（Win32 原生调用） | 人工核验要点 |
| :--- | :--- | :--- |
| **VoiceMeeter Banana 主窗口** | 若未运行则不带 `-h` 启动 `voicemeeterpro_x64.exe`；若已隐藏运行，通过 Remote API 或再次执行 EXE 前台唤出 | 确认 `A1` 扬声器/耳机、`Strip 2 (CABLE)`、`Strip 3 (Line 1)` 无红字报错（`Strip 1` 默认留空），且 Menu 已开启开机加载最新立体音配置 |
| **系统声音 · 播放选项卡** | `control.exe mmsys.cpl,,0` | 确认默认播放、`A1` 物理设备独占模式已关闭及不可达虚拟端点已按需隐藏 |
| **系统声音 · 录制选项卡** | `control.exe mmsys.cpl,,1` | 确认默认录制为 `Voicemeeter Out B1`，通道放音测试有绿色电平跳动 |
| **应用音量与设备首选项** | `ShellExecuteW("open", "ms-settings:apps-volume")` | 核对已应用的 4 通道成对浏览器分配（VAIO/AUX/CABLE/Line 1）及独立直出物理 `A1` 的浏览器 |
| **Windows 启动设置 & 目录** | `ShellExecuteW("open", "ms-settings:startupapps")` + `explorer.exe <shell:startup>` | 确认 Banana 已启用且带 `-h`，无本工具残留自启项 |
| **配置与浏览器 Profile 目录** | `explorer.exe <Documents\Voicemeeter>` & `explorer.exe <UserDataOrOutputDir>` | 核对立体音 XML 文件及生成的子 Profile（`User Data\Profile-Stereo01`）或独立克隆目录命名是否正确 |

> 注：`OpenFolder` 在拉起 `explorer.exe` 前拒绝空路径及 `/`、`-` 开头的命令行开关参数，并通过 `os.Stat` 验证目标确为存在的目录。

---

## 3. Windows 底层常量与接口精确参考表

所有 Windows 系统动态库（`version.dll`、`kernel32.dll`、`setupapi.dll`、`ole32.dll`、`combase.dll`、`shell32.dll`）均统一通过 `windows.NewLazySystemDLL` 强制从 `System32` 加载，禁用 `syscall.NewLazyDLL` 默认搜索路径。

### 3.1 Core Audio COM 常量
- `CLSID_MMDeviceEnumerator`：`bcde0395-e52f-467c-8e3d-c4579291692e`
- `IID_IMMDeviceEnumerator`：`a95664d2-9614-4f35-a746-de8db63617e6`（`[3] EnumAudioEndpoints`, `[4] GetDefaultAudioEndpoint`）
- `IMMDeviceCollection`：`[3] GetCount`, `[4] Item`
- `IMMDevice`：`[4] OpenPropertyStore`, `[5] GetId`, `[6] GetState`
- `IPropertyStore`：`[5] GetValue`，`PKEY_Device_FriendlyName = {a45c254e-df1c-4efd-8020-67d146a850e0}, pid=14`（`VT_LPWSTR = 31`）
- `CLSID_PolicyConfigClient`：`870af99c-171d-4f9e-af0d-e63df40c2bc9`
- `IID_IPolicyConfig`：`f8679f50-850a-41cf-9c72-430f290290c8`（`[9] GetShareMode`, `[10] SetShareMode`, **`[11] GetPropertyValue(wszDeviceId, bFxStore, key, pv)`**, **`[12] SetPropertyValue(wszDeviceId, bFxStore, key, pv)`**, `[13] SetDefaultEndpoint`, `[14] SetEndpointVisibility`）
- 独占模式 `PROPERTYKEY`（`VT_UI4 = 19`）：`{b3f8fa53-0004-438e-9003-51a46e139bfc}`，`pid=3`（允许独占控制）、`pid=4`（独占模式优先）
- x64 `PROPVARIANT` 结构体总长固定 **24 字节**（单元测试必须断言 `unsafe.Sizeof == 24`）。
- 常见 HRESULT：`0x80070490`（`E_NOTFOUND`）、`0x80010106`（`RPC_E_CHANGED_MODE`）、`0x80070422`、`0x800706BA`、`0x80040154`、`0x80070005`。

### 3.2 Shell Link COM 常量（VoiceMeeter 自启项读写与自定义浏览器 `.lnk` 只读解析）
- `CLSID_ShellLink`：`00021401-0000-0000-c000-000000000046`
- `IID_IShellLinkW`：`000214f9-0000-0000-c000-000000000046`（`[3] GetPath`, `[9] SetWorkingDirectory`, `[10] GetArguments`, `[11] SetArguments`, `[15] SetShowCmd(7=SW_SHOWMINNOACTIVE)`, `[20] SetPath`）
- `IID_IPersistFile`：`0000010b-0000-0000-c000-000000000046`（`[5] Load`, `[6] Save`）

### 3.3 SetupAPI 驱动检测常量与“需重启生效”半就绪判定
- `setupapi.dll`：`SetupDiGetClassDevsW` + `SetupDiEnumDeviceInfo` + `SetupDiGetDeviceRegistryPropertyW` + `SetupDiDestroyDeviceInfoList`
- `GUID_DEVCLASS_MEDIA`：`4d36e96c-e325-11ce-bfc1-08002be10318`，标志 `DIGCF_PRESENT (0x2)`
- 读取 `SPDRP_FRIENDLYNAME (0x0C)` / `SPDRP_DEVICEDESC (0x00)` 匹配 `"vb-audio virtual cable"` 与 `"virtual audio cable"`。
- **半就绪判定（`InstalledPendingReboot`）**：当 SetupAPI（或 Banana EXE）已检测到安装，但 Core Audio 枚举不到对应虚拟端点（`CABLE Output` / `Line 1` / `Voicemeeter Input`）时，状态置为 `已安装（需重启电脑生效）` 而非“未安装”，并提示用户重启系统后再运行第 2 步。

### 3.4 VoiceMeeter Remote DLL（仅 64 位）与菜单注册表
- 本工具为 Windows x64 专属，加载 **`VoicemeeterRemote64.dll`** 前强制校验证实为绝对路径（不使用 32 位 DLL）；导出函数：`VBVMR_Login`、`VBVMR_Logout`、`VBVMR_IsParametersDirty`、`VBVMR_SetParameterFloat`、`VBVMR_SetParameterStringW`、`VBVMR_SetParametersW`（脚本回退前拒绝 `"`、`\r`、`\n`、`\x00` 控制字符）、`VBVMR_GetParameterFloat`。
- 单次登录策略，退出时注销；`Command.Shutdown = 1.0`、`Command.Restart = 1.0`、`Command.Show = 1.0`（`ShowWindow`）、`Command.Load = <abs xml path>`；`150ms` 稳定后每 `200ms` 轮询读回、每 `2500ms`（`2.5s`）重发直至核心 46 项参数读回误差 `<= 0.02`（应用时首次热加载 `5s`，重启回退与冷载入 `12s` 超时）。
- XML 解析约束：兼容重复 `<VoiceMeeterParameters>` 标签，在 `<VoiceMeeterBUSEQ` 前截断主混音区；VBAN 检测同一标签出现多个 `status` 属性时禁止后写 `"0"` 或空值覆盖已识别的非零状态。
- 菜单默认注册表：`HKCU\VB-Audio\VoiceMeeter` 下 `AutoRestart=1, AutoRestartAll=1, SysTray=1, DelayedStartS=5, SysTrayShowOnRun=0, HideMode=1`。
- **Banana `Load Settings on Startup` 注册表键（带 `VMB_` Banana 专属前缀，天然与 Potato 隔离）**：
  - `VMB_StartupFile` (`REG_SZ`)：`<Documents>\Voicemeeter\立体音_YYYYMMDDHHMMSS.xml` 的完整绝对路径；
  - `VMB_UseStartupFile` (`REG_DWORD`)：`1`（启用启动时自动加载）。
  - **严格禁区**：写入 `HKCU\VB-Audio\VoiceMeeter` 时绝不修改授权/试用计数相关键值（`install`、`nbLaunch`、`done` 等），也绝不修改任何 Potato 键值。

### 3.5 官方驱动校验清单、WinGet 参数与本地安装包兜底
- **VB-CABLE**（自动下载固定 SHA）：`https://download.vb-audio.com/Download_CABLE/VBCABLE_Driver_Pack45.zip`，SHA-256 `b950e39f01af1d04ea623c8f6d8eb9b6ea5c477c637295fabf20631c85116bfb`，证书指纹 `A77952D93229D0EC36E2543081EEA7D125732B9C`，入口 `VBCABLE_Setup_x64.exe` / `VBCABLE_Setup.exe`。
- **VAC Lite 4.71**（自动下载固定 SHA）：`https://software.muzychenko.net/freeware/vac471lite.zip`，SHA-256 `1ed42a7e763bf6237438fb62191ae88b2922f014b37658b29d7801d72c9d5357`，证书指纹 `618593B1A98D662C1FCF099FB7A4D51AE0F25D2C`，入口 `setup64.exe` / `setup.exe` / `setup64a.exe`。
- **VoiceMeeter Banana（不固定单一 SHA）**：由于 Banana 官网版本滚动更新较快，不硬编码单一 SHA-256；自动路径优先通过 `FOLDERID_LocalAppData\Microsoft\WindowsApps\winget.exe` 解析官方 WinGet，安装包 `VB-Audio.Voicemeeter.Banana`（`--source winget -e --silent`，首次 `--no-upgrade`，升级使用 `upgrade --include-unknown`，识别 `0x8A15002B` 并在遇到 `0x8A150014` 且 Banana EXE 在位时回退至 WinGet 清单解析 + PE 文件版本比对 + 限域 `download.vb-audio.com` 下载与清单 SHA-256 + 提权安装，安装后复查主程序存在性）。
- **三者通用“选择本地安装包”兜底**：若网络下载失败或官方更新压缩包导致固定 SHA 不匹配，Banana（含 VB-Audio 证书指纹 `A77952D93229D0EC36E2543081EEA7D125732B9C`）、VB-CABLE、VAC Lite 均支持选择用户本地下载的官网 `.zip`/`.exe`：验证过程通过同一打开文件句柄调用 `WinVerifyTrustEx` 并从已验证签名链状态（`WTHelperProvDataFromStateData` → 签名者叶子证书，含经独立验签通过的嵌套次签名）提取证书指纹，彻底绑定到真实签名者。本地 `.exe` 在提权前后均校验 Authenticode 有效（`Valid`）及厂商证书指纹；本地 `.zip` 先计算展示文件 **SHA-256** 交由用户确认，然后在通过 `FOLDERID_ProgramFiles` 定位的受保护提权代理目录内校验 64 位源 SHA-256（复制限制为常规文件、`<= 128 MiB` 且固定命名为 `payload<ext>`）后再解压并校验内嵌 `.exe` 的 Authenticode 签名与指纹。

---

## 4. MyGo 原生 UI 开发规范

1. **视图只运行一次**：视图函数在 `NewWindow` 时运行一次创建元素树；动态内容使用 `ui.Show`、`ui.For`、`ui.Dynamic`、`ui.Text(sig)`、`ui.Textf`。
2. **绝不阻塞主线程**：所有底层枚举、下载、克隆、音频操作在 goroutine 执行，通过 `win.Update(fn)` 将状态安全写回信号。
3. **视图单测门禁**：所有页面组件必须编写 `ui.NewTester` 测试，且末尾强断言 `tt.Untracked()` 为空。
4. **COM 专用线程纪律（`internal/comthread`）**：Core Audio / `IPolicyConfig` / WinRT `IAudioPolicyConfigFactory` 必须绑定到专用 `runtime.LockOSThread` + `CoInitializeEx(MTA)` worker goroutine；`IShellLinkW` / `IPersistFile` 绑定到专用 STA worker goroutine，所有调用经 channel 串行投递，禁止在普通 Go goroutine 直接散调 COM，消除 `RPC_E_CHANGED_MODE` 与线程漂移。UI 层可引用各领域包的值类型与只读格式化辅助函数（以及通过 `c.OpenURL` 打开官方页面链接），所有变更动作统一经过 `internal/app` 发起。

---

## 5. 发布流水线与供应链安全（`.github/workflows/release.yml`）

- **双作业最小权限隔离**：
  - `build` 作业运行于 `windows-2025`，仅通过 `workflow_dispatch` 手动触发（不随 `push` / `pull_request` 自动运行）；顶层仅授予 `permissions: contents: read`，检出代码配置 `persist-credentials: false`；依次执行 `.syso` 存在性校验、`go vet ./...` 与 `go vet -tags mygo_noinspector ./...`、`go run golang.org/x/vuln/cmd/govulncheck@v1.10.0 ./...` 依赖漏洞门禁、`go test -count=1 ./...` 及 `-trimpath` 单文件构建（校验 `StereoKit.exe < 20 MB`）后上传工作流构件。
  - `release` 作业仅在手动触发且勾选 `publish_release=true` 时运行，独立申请 `contents: write`，不检出仓库代码，支持自定义 `notes` 与 `prerelease` 标记，使用固定 Commit SHA 的 `actions/download-artifact` 下载构件并用 `gh api` 校对远端 tag 提交后创建 GitHub Release。
