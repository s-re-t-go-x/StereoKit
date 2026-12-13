# 05 · 数据模型与项目结构（SOLID 架构说明）

> 本文档记录 `StereoKit` 的模块解耦边界、SOLID 原则落地、核心数据模型与单向依赖结构。后续新增或调整跨包类型时，须保持与代码定义一致。

---

## 1. 模块解耦边界（无环 DAG 设计）

为保证全库保持严格单向无环依赖（DAG），结合 [02-technical-architecture.md](02-technical-architecture.md) 中的模块划分执行以下 4 项边界约束：

1. **共享安全 ZIP 收归基础层（`internal/filesafety/zip.go`）**：驱动安装（SEC-04）与浏览器模板导入（SEC-08）共用同一套 Zip Slip / 符号链接 / 保留设备名 / 压缩炸弹校验，避免 `browser` 反向依赖 `driver`。
2. **`audio` 与 `browser` 彻底解耦**：4 通道路由算法仅消费纯值类型 `audio.BrowserCandidate`（`ID` / `DisplayName` / `ExePath`），不 import `internal/browser`；自定义浏览器增删与通道绑定联动由 `internal/app` 协调。
3. **`voicemeeter` 与 `startup` 单向依赖**：`internal/startup` 保持底层注册表/Startup 文件夹纯扫描与写入，不 import `voicemeeter`；`voicemeeter/editions.go` 仅消费 `startup.Entry` 或只读扫描接口判断 Potato 自启痕迹。
4. **半就绪态 `InstalledPendingReboot` 由编排层合成**：`driver.Detect()` 仅报告 SetupAPI 驱动在位事实，`internal/app` 将其与 `audio` 枚举到的 Core Audio 端点列表在纯函数中合并为 `DriverReadiness`。

---

## 2. SOLID 五大原则落地映射

| 原则 | 在 StereoKit 中的具体落地 | 直接收益 |
| :--- | :--- | :--- |
| **S · 单一职责 (SRP)** | 严格拆分**纯领域逻辑**（XML 构建/线性扫描、4 通道自动分配/互斥对调、端点白名单分类、瘦身规则）与 **Win32/COM/FS 副作用**；拆分系统只读事实 `AppSnapshot` 与用户编辑态 `UserDraft`。 | 核心算法与安全不变量可完全脱离真实硬件独立单测；后台刷新不会冲掉用户正在编辑的表单。 |
| **O · 开闭原则 (OCP)** | 浏览器发现采用数据驱动 `browserSpec` 表（11 款内置 5 主+6 次级、`StartMenuInternet` 自动发现与自定义同构）；Profile 生成抽象为 `CloneStrategy`；驱动校验与安装按策略扩展；WinRT `IAudioPolicyConfigFactory` 通过有序 IID 表顺序探测。 | 新增 Chromium 浏览器、新 Windows 版本 IID 或新克隆模式无需改写主流程分支。 |
| **L · 里氏替换 (LSP)** | 真实 Win32/COM 适配器与测试 Fake 严格遵守统一 **Fail-Closed 契约**（探测出错必置 `ProbeError != nil`，绝不伪装为“未安装”或“可安全禁用”）；两种 `CloneStrategy` 均遵守跳过同名目录、不生成 `.lnk`、不杀用户主进程契约。 | 自动化单测行为与实机异常处理语义一致，Fake 不会掩盖真实故障分支。 |
| **I · 接口隔离 (ISP)** | 仅在**消费端**定义 1–4 个方法的窄接口：`audio` 拆为 `DeviceEnumerator`（只读）、`PolicyController`（可选提权写）、`AppAudioRouter`；`shortcut` 拆为 **`LinkReader`** 与 **`LinkWriter`**。 | `internal/browser` 仅能依赖 `shortcut.LinkReader`，**在编译期物理杜绝浏览器模块误生成 `.lnk` 快捷方式**。 |
| **D · 依赖倒置 (DIP)** | `internal/app` 与各领域包的核心编排仅依赖窄接口；Win32/COM 系统 DLL 封装收敛于各底层适配器文件（`app`/`audio`/`driver`/`filesafety`/`voicemeeter`），真实实现与线程执行器在 `cmd/stereo-kit`（**Composition Root**）集中装配。 | 全量单测（含 `audio_test.go` 与 `ui.NewTester` 无头测试）零外部依赖、毫秒级运行。 |

---

## 3. 设计模式选型（克制使用，拒绝过度封装）

只采用存在 **2 个以上真实变体** 或解决 **安全/并发/跨进程硬约束** 的模式：

1. **Composition Root + 构造注入**（`cmd/stereo-kit/main.go`、`elevate.go`）：集中装配真实 Win32/COM/COM 线程 worker 适配器。
2. **Facade + Single-Flight Coordinator**（`internal/app/coordinator.go`）：向 UI 暴露统一用例门面，内部用 `exclusiveOp` 互斥锁保证同一时刻仅执行一个变更型操作，并发读刷新（`< 50 ms`）独立无阻塞。
3. **Strategy（策略模式）**：
   - `browser.CloneStrategy`：`UserDataSubProfileStrategy`（默认，目标浏览器关闭且未锁定时安全注册进 `Local State` 并备份 `.bak`，运行中时不改 `Local State`，可选勾选安全合并音频实验项）与 `StandaloneDirStrategy`（`--user-data-dir`，清洗唯一标识）。
   - `driver.VerifyStrategy` / 安装策略：官网固定 SHA-256 + 证书校验、本地安装包证书 + 用户确认 SHA-256 兜底、WinGet Banana 安装/升级。
4. **Builder（不可变规格 → XML 构建器）**（`internal/voicemeeter/builder.go`）：由强类型 `StereoConfigSpec` 校验并生成标准 Banana XML，确保 `A1 / Strip 2 / Strip 3` 固定 `MME`（遵循 31 字符截断规则）、`Strip 1` 留空静音及 5 通道 Pan/Bus 矩阵不漂移。
5. **Memento / Transaction（变更前捕获 + 可逆账本 + 失败回滚）**：
   - `filesafety.JSONStore[T]` 统一承载 4 份原子持久化账本（`Temp -> Sync -> ReplaceFileW`）；
   - 3 角色默认设备切换失败时按变更前 Memento 自动回滚；可选写入浏览器 `Local State` 音频实验项前先生成同目录非覆盖 `.bak` 备份。
6. **Command / Elevation Broker**（`internal/app/elevate.go` + `cmd/stereo-kit/elevate.go`）：仅在普通权限尝试返回 `E_ACCESSDENIED (0x80070005)` 或驱动需写入 `%ProgramFiles%` 时按需触发 UAC；合并“隐藏不可达端点 + 关闭 A1 独占模式”为**单次提权命令行批处理**（符合 SEC-11，不信任用户可写文件，子进程独立重验白名单与 Potato 锁）。
7. **Unidirectional Snapshot → Reactive Signals**（`internal/app` → `internal/ui`）：后台 goroutine 产出不可变 `AppSnapshot`，经 `win.Update` 一次性推给 `internal/ui/state.go` 的 `ui.Signal`，UI 仅引用领域值类型与只读辅助函数，变更动作经 `internal/app` 发起。

> **设计原则**：不做通用 EventBus、不做抽象工厂家族、不为仅有一种实现的内聚逻辑强行抽接口（遵循深模块“一适配即伪接缝，两适配才成真接缝”原则）。

---

## 4. 核心数据模型定义

### 4.1 基础设施与 4 份持久化账本（`internal/filesafety`）

软件状态**唯一落盘根目录**：`%LOCALAPPDATA%\StereoKit\`（Documents 目录经 `SHGetKnownFolderPath(FOLDERID_Documents)` 解析，兼容 OneDrive 重定向），全部通过泛型 `JSONStore[T]` 保证 SEC-02 原子写盘：

```go
package filesafety

type Paths struct {
    AppDataDir            string // %LOCALAPPDATA%\StereoKit
    TemplatesDir          string // %LOCALAPPDATA%\StereoKit\templates
    DisabledEndpointsFile string // disabled_endpoints.json
    ExclusiveModeFile     string // exclusive_mode_state.json
    AppAudioRoutingFile   string // app_audio_routing.json
    CustomBrowsersFile    string // custom_browsers.json（含 user_data_overrides）
    VMDocumentsDir        string // SHGetKnownFolderPath(FOLDERID_Documents)\Voicemeeter
}

type JSONStore[T any] struct {
    Path string
}
// Load() (T, error) — 文件不存在返回零值与 nil；解析损坏直接返回 error（Fail-Closed）
// Save(T) error   — 同目录 Temp -> Sync -> Close -> ReplaceFileW/Rename
```

### 4.2 VoiceMeeter 领域模型（`internal/voicemeeter`）

```go
package voicemeeter

type EditionState struct {
    BananaInstalled  bool
    BananaExe        string
    BananaRunning    bool
    BananaStartupXML string
    PotatoInstalled  bool
    PotatoRunning    bool
    PotatoAutostart  bool
    PotatoConfig     bool
    ProbeError       error // 非空时 Fail-Closed 触发保护锁
}

func (s EditionState) PotatoSafeLock() bool {
    return s.PotatoRunning || s.PotatoAutostart || s.ProbeError != nil
}
func (s EditionState) PotatoDiskOnly() bool {
    return s.PotatoInstalled && !s.PotatoSafeLock()
}

// PhysicalOutputSelection：MME 设备名受 Windows MAXPNAMELEN(31 字符) 限制，MMEName 需按 31 UTF-16 字符截断规则匹配。
type PhysicalOutputSelection struct {
    EndpointID   string
    FriendlyName string
    MMEName      string // 固定 MME 共享模式（<= 31 字符截断名）
    Source       string // "pre_captured" | "fallback_first" | "user_selected"
}

type StripConfig struct {
    Index      int     // 1..5
    DeviceName string  // Strip 1 留空；Strip 2/3 使用 MME <= 31 字符名
    DriverType string  // "MME"（仅 Strip 2/3）
    PanX, PanY float64 // Strip 2/4: -0.5；Strip 3/5: +0.5
    GainDB     float64
    Mute       bool    // Strip 1 = true
    A1, A2, A3 bool
    B1, B2     bool
}

type StereoConfigSpec struct {
    OutputA1        PhysicalOutputSelection
    Strips          [5]StripConfig
    RecordDirectory string // 经 KnownFolder 获取，XML 转义
    GeneratedAt     time.Time
}

type VBANRisk struct {
    Tag, Purpose, SanitizedHost, RawStatus string
    Port                                   int
}

type XMLPreview struct {
    SourcePath  string
    SHA256      string // SEC-03 VBAN 二次校验绑定
    Strips      [5]StripConfig
    BusGainDB   [5]float64
    OutputA1    string
    OutputType  string
    RecordDir   string
    VBANRisks   []VBANRisk
    MixerParams map[string]float32
}
```

### 4.3 Core Audio 与 4 通道应用路由模型（`internal/audio`）

```go
package audio

type DataFlow uint32         // Render | Capture
type Role uint32             // Console | Multimedia | Communications
type EndpointCategory uint8  // Physical | VBCable | VACLine1 | VMBananaCore | VMBananaUnreachable | VMOther

type Endpoint struct {
    ID           string
    FriendlyName string
    Flow         DataFlow
    Active       bool // true=ACTIVE, false=DISABLED
    Category     EndpointCategory
}

type DefaultEndpoints struct {
    Render                 [3]Endpoint // Console / Multimedia / Communications
    Capture                [3]Endpoint
    PreCapturedPhysicalOut *Endpoint   // 切换前预捕获的物理默认播放设备
    PreCapturedPhysicalIn  *Endpoint   // 切换前预捕获的物理默认录制设备（供直出浏览器绑定）
    RenderAlignedToBanana  bool
    CaptureAlignedToBanana bool
    AlignedToBanana        bool
    ProbeError             error
}

// 持久化账本 1: disabled_endpoints.json
type DisabledEndpointRecord struct {
    EndpointID   string    `json:"endpoint_id"`
    FriendlyName string    `json:"friendly_name"`
    Flow         DataFlow  `json:"flow"`
    DisabledAt   time.Time `json:"disabled_at"`
}
type DisabledEndpointsLedger struct {
    SchemaVersion int                      `json:"schema_version"`
    Items         []DisabledEndpointRecord `json:"items"`
}

// 持久化账本 2: exclusive_mode_state.json（按 EndpointID 独立记录）
type ExclusiveModeState struct {
    EndpointID        string
    FriendlyName      string
    AllowExclusive    bool
    ExclusivePriority bool
    ProbeError        error
}
type ExclusiveModeRecord struct {
    EndpointID            string    `json:"endpoint_id"`
    FriendlyName          string    `json:"friendly_name"`
    OrigAllowExclusive    bool      `json:"orig_allow_exclusive"`
    OrigExclusivePriority bool      `json:"orig_exclusive_priority"`
    ModifiedAt            time.Time `json:"modified_at"`
}
type ExclusiveModeLedger struct {
    SchemaVersion int                            `json:"schema_version"`
    Records       map[string]ExclusiveModeRecord `json:"records"`
}

// 4 通道成对路由 + 物理 A1 直出（默认对齐 Voicemeeter Input + Out B1 与 vaio 槽位重合为预期行为）
type ChannelSlot string // "vaio" | "aux" | "cable" | "line1" | "physical_a1"

type BrowserCandidate struct { // 解耦 internal/browser
    ID          string
    DisplayName string
    ExePath     string
}

type AppAudioRule struct {
    BrowserID   string      `json:"browser_id"`
    ExePath     string      `json:"exe_path"`
    Slot        ChannelSlot `json:"slot"`
    PlaybackID  string      `json:"playback_id"`
    RecordingID string      `json:"recording_id"` // physical_a1 时绑定 PreCapturedPhysicalIn（若存在）
}

type RoutingPlan struct {
    Slots            map[ChannelSlot]string // vaio/aux/cable/line1 -> browserID
    IsolatedPhysical []string               // 直出物理 A1 的 browserID
    Applied          bool
    Dirty            bool
}

// 持久化账本 3: app_audio_routing.json
type AppRoutingLedger struct {
    SchemaVersion int            `json:"schema_version"`
    AppliedAt     time.Time      `json:"applied_at"`
    Incomplete    bool           `json:"incomplete,omitempty"`
    Rules         []AppAudioRule `json:"rules"`
}

// ExclusiveChange / AudioPolicyBatch：经命令行参数传递给 SEC-11 提权子进程（不落用户可写临时文件）
type ExclusiveChange struct {
    EndpointID        string `json:"endpoint_id"`
    AllowExclusive    bool   `json:"allow_exclusive"`
    ExclusivePriority bool   `json:"exclusive_priority"`
}
type AudioPolicyBatch struct {
    DisableEndpointIDs []string          `json:"disable_ids,omitempty"`
    RestoreEndpointIDs []string          `json:"restore_ids,omitempty"`
    ExclusiveChanges   []ExclusiveChange `json:"exclusive_changes,omitempty"`
}
```

### 4.4 驱动、自启、快捷方式与 COM 线程模型

```go
// internal/driver
type DriverID string       // "banana" | "vbcable" | "vac_lite"
type DriverReadiness uint8 // Unknown | Missing | InstalledPendingReboot | Ready

type DriverStatus struct {
    ID              DriverID
    DisplayName     string
    Readiness       DriverReadiness
    SetupAPIPresent bool
    EndpointPresent bool
    Version         string
    ProbeError      error
}

type LocalPackageCheck struct {
    DriverID        DriverID
    FilePath        string
    ComputedSHA256  string
    CertValid       bool
    CertThumbprint  string
    ThumbprintMatch bool
}

// internal/shortcut（ISP：LinkReader 与 LinkWriter 接口严格分离）
type LinkInfo struct {
    TargetPath     string
    Arguments      string
    WorkingDir     string
    ShowCmd        int32
    UserDataDirArg string
}

// internal/startup
type Entry struct {
    Source           string // HKCU_Startup | HKLM_Startup | HKCU_Run64/32 | HKLM_Run64/32
    Name             string
    NormalizedExe    string // 展开环境变量 + 8.3 短路径解析 + 去 \\?\
    Args             string
    HasHideFlag      bool
    ApprovedDisabled bool
    Edition          string // "banana" | "potato" | "other"
}

type AutostartState struct {
    Status        string // "enabled_hidden" | "enabled_visible" | "disabled_by_windows" | "hklm_visible" | "not_configured" | "probe_failed"
    BananaEntries []Entry
    PotatoEntries []Entry
    ProbeError    error
}
```

### 4.5 多浏览器与 Profile 模板模型（`internal/browser`）

```go
package browser

type StorageMode string        // "userdata" | "standalone"
type TemplateSourceKind string // "builtin" | "imported"

type BrowserEntry struct {
    ID                   string // chrome | edge | ... | auto-<hash> | custom-<hash>
    DisplayName          string
    ShortLabel           string
    ExePath              string
    NormalizedExePath    string
    Version              string
    MajorVersion         int // 用于生成 temporary-unexpire-flags-m*@1
    DefaultUserDataDir   string
    EffectiveUserDataDir string
    UserDataOverridden   bool
    Installed            bool
    IsCustom             bool
}

// 持久化账本 4: custom_browsers.json（含各浏览器 User Data 路径覆盖）
type CustomBrowserRecord struct {
    ID           string    `json:"id"`
    Name         string    `json:"name"`
    ExePath      string    `json:"exe_path"`
    UserDataDir  string    `json:"user_data_dir"`
    AddedFromLnk bool      `json:"added_from_lnk"`
    AddedAt      time.Time `json:"added_at"`
}
type BrowserRegistryFile struct {
    SchemaVersion     int                   `json:"schema_version"`
    CustomBrowsers    []CustomBrowserRecord `json:"custom_browsers"`
    UserDataOverrides map[string]string     `json:"user_data_overrides,omitempty"`
}

type TemplateMeta struct { // template.meta.json
    ID               string    `json:"id"`
    Name             string    `json:"name"`
    BrowserID        string    `json:"browser_id"`
    CreatedAt        time.Time `json:"created_at"`
    TrimmedAt        time.Time `json:"trimmed_at,omitempty"`
    SizeBeforeBytes  int64     `json:"size_before_bytes"`
    SizeAfterBytes   int64     `json:"size_after_bytes"`
    AudioFlagsSeeded bool      `json:"audio_flags_seeded"`
    Sanitized        bool      `json:"sanitized"`
    Notes            string    `json:"notes"`
}

type BrowserCloneItem struct {
    BrowserID                 string
    Checked                   bool
    Source                    TemplateSourceKind
    TemplateID                string
    Count                     int      // 默认 1，范围 1..MaxCloneCountPerBrowser (3)
    FallbackAudioInputRanking []string `json:"-"`
}

type CloneBatchRequest struct {
    Mode                        StorageMode
    Items                       []BrowserCloneItem
    DirPrefix                   string // 默认 "Profile-Stereo"
    DisplayPrefix               string // 默认 "立体音"
    StartIndex                  int    // 默认 1 -> Profile-Stereo01 / 立体音 01
    SkipExisting                bool   // 默认 true
    WriteAudioFlagsToLocalState bool   // 默认 false；为 true 时必须检测浏览器已完全关闭、只合并写入并先做 .bak 备份
    RegisterInLocalState        bool   // ModeUserData 下浏览器关闭且未锁定时注册进 Local State
    StandaloneRootDir           string // 仅 Mode=="standalone" 时必填
    CleanClientID               bool   // 仅 Mode=="standalone" 时有效
}

type CloneResultItem struct {
    BrowserID        string
    Mode             StorageMode
    ProfileDirName   string
    DisplayName      string
    FullPath         string
    LaunchArgs       string
    Skipped          bool
    LocalStateStatus LocalStateRegStatus
    LocalStateNote   string
    Err              error
}
```

### 4.6 统一复查与全局状态模型（`internal/review` & `internal/app`）

```go
// internal/review
type ReviewItemID string // "vm_window" | "sound_playback" | "sound_recording" | "apps_volume" | "startup_apps" | "output_dirs"
type ReviewItemState struct {
    ID              ReviewItemID
    Title           string
    Detail          string
    AutoStatusText  string
    AutoStatusLevel string // "ok" | "warn" | "neutral"
    Opened          bool
    Checked         bool
}

// internal/app：系统事实（只读快照）与用户草稿严格分离
type AppSnapshot struct {
    RefreshedAt          time.Time
    RefreshDurationMs    int64
    Edition              voicemeeter.EditionState
    Drivers              map[driver.DriverID]driver.DriverStatus
    PhysicalOutputs      []audio.Endpoint
    DefaultAudio         audio.DefaultEndpoints
    ExclusiveStates      map[string]audio.ExclusiveModeState
    UnreachableEndpoints []audio.Endpoint
    DisabledLedger       audio.DisabledEndpointsLedger
    Startup              startup.AutostartState
    Browsers             []browser.BrowserEntry
    ImportedTemplates    map[string][]browser.TemplateMeta
    LastSavedXMLPath        string
    LastAppliedRules        []audio.AppAudioRule
    RoutingLedgerIncomplete bool
    AppRoutingSupported     bool
}

type QuickSetupOptions struct {
    AlignDefaultAudio        bool // 默认 true
    AutoRouteBrowsers        bool // 默认 true
    HideUnreachableEndpoints bool // 默认 true（Potato 锁止时自动跳过）
}

type UserDraft struct {
    SelectedA1ID        string
    QuickOptions        QuickSetupOptions
    RoutingPlan         audio.RoutingPlan
    StorageMode         browser.StorageMode // 默认 "userdata"
    CloneItems          map[string]browser.BrowserCloneItem
    WriteLocalState     bool
    StandaloneRootDir   string
    CleanClientID       bool
    DirPrefix           string
    DisplayPrefix       string
    StartIndex          int
    SkipExisting        bool
    CloneCount          int
    ReviewStates        [6]review.ReviewItemState
    ActivePage          string
    AudioSubTab         int // 0: routing, 1: device
    BrowserSubTab       int // 0: clone, 1: master
    DarkMode            bool
    LogDrawerOpen       bool
    PotatoConfirmedOnce bool
}

type LogEntry struct {
    Timestamp    time.Time
    Level        string // "info" | "warn" | "error"
    ShortSummary string // 底部 30px 单行状态栏
    Detail       string // 日志抽屉完整技术明细（含路径/HRESULT）
}
```

---

## 5. 项目目录结构

```text
stereo-kit/
├── go.mod / go.sum             # module stereo-kit；锁定 github.com/egoist/mygo v1.0.0-beta.9、x/sys v0.50.0、x/net v0.64.0
├── AGENTS.md
├── README.md
├── cmd/
│   └── stereo-kit/
│       ├── main.go             # Composition Root：装配适配器、单实例互斥、启动 MyGo 主窗口
│       ├── elevate.go          # SEC-11 按需 UAC 子进程入口（跳过单实例、仅读 CLI 参数、重验白名单、退出码 0/2..6）
│       ├── app.manifest        # PerMonitorV2 DPI 感知 + Common Controls v6
│       ├── app.ico             # gen_syso.go 生成的应用图标
│       ├── gen_syso.go         # 从 icon.svg 与 app.manifest 生成 app.ico 与 resource_windows.syso
│       └── resource_windows.syso # 编入 EXE 的图标与清单资源
├── internal/
│   ├── filesafety/             # 【基础层】零业务依赖
│   │   ├── paths.go            # %LOCALAPPDATA%\StereoKit\ 与 KnownFolder Documents\Voicemeeter
│   │   ├── atomic.go           # Temp+Sync+ReplaceFileW、非覆盖备份 (.bak)、XML 原样写盘 (SEC-02)
│   │   ├── peversion.go        # Win32 version.dll 读取固定 PE FileVersion
│   │   ├── store.go            # 泛型 JSONStore[T] 原子读写 4 份账本
│   │   ├── zip.go              # 共享安全 ZIP 预检与解压（SEC-04 & SEC-08 统一入口）
│   │   └── filesafety_test.go  # 原子写盘、JSONStore 与安全 ZIP 单测
│   ├── comthread/              # 【基础层】专用 OS 线程 COM Worker
│   │   ├── worker.go           # LockOSThread + CoInitializeEx(MTA / STA) 串行执行器
│   │   └── worker_test.go      # COM 线程执行器单测
│   ├── shortcut/               # 【基础层】依赖 comthread(STA)，ISP 拆分接口
│   │   ├── lnk.go              # LinkReader (只读解析 .lnk) + LinkWriter (仅限 VoiceMeeter 自启)
│   │   └── lnk_test.go         # 快捷方式解析与读写单测
│   ├── startup/                # 【领域层】依赖 shortcut
│   │   ├── startup.go          # Startup/Run/StartupApproved 扫描、8.3/\\?\ 规范化、Banana 幂等补 -h
│   │   └── startup_test.go     # 自启状态与 -h 补齐单测
│   ├── voicemeeter/            # 【领域层】依赖 filesafety, startup(仅消费 Entry)
│   │   ├── testdata/
│   │   │   └── banana_sample_real.xml # 真实 Banana Save Settings XML 样本
│   │   ├── editions.go         # Banana/Potato 共存探测与 PotatoSafeLock()
│   │   ├── builder.go          # StereoConfigSpec -> 自建 Banana XML（MME 31 字符名 + KnownFolder）
│   │   ├── xml.go              # O(N) 线性属性扫描器、Preview 与 VBAN 风险/SHA-256 绑定 (SEC-01/03)
│   │   ├── remote.go           # 仅 VoicemeeterRemote64.dll 单次登录、Command.Load 读回核验与 ShowWindow
│   │   ├── process.go          # Toolhelp32 + SessionId + 同句柄全路径校验（仅限 Banana）
│   │   ├── workflow.go         # ApplyStereoConfig / ApplyExternalXML（落盘 + VMB_StartupFile + 6 项菜单默认项 + 重启回退）
│   │   ├── remote_workflow_test.go # Remote DLL 与工作流闭环单测
│   │   └── voicemeeter_test.go # XML 解析、自建配置与共存保护单测
│   ├── audio/                  # 【领域层】依赖 filesafety, comthread(MTA)
│   │   ├── interfaces.go       # DeviceEnumerator / PolicyController / AppAudioRouter 窄接口
│   │   ├── com.go              # Core Audio COM + IPolicyConfig(含 bFxStore) + PROPVARIANT(24B 断言)
│   │   ├── preset.go           # 物理播/录双预捕获、双端预检、同名歧义拦截、3 角色复核与回滚
│   │   ├── visibility.go       # 端点分类白名单、不可达虚拟端点禁用/恢复与 Potato 硬门禁
│   │   ├── exclusive.go        # 仅所选 A1 物理设备独占模式读/关/恢复与账本持久化
│   │   ├── app_routing.go      # 4 通道成对自动分配/互斥/物理直出(含物理麦)、JobObject 无头静音探测 PID + WinRT 多 IID 探测
│   │   └── audio_test.go       # Fake COM 单测
│   ├── driver/                 # 【领域层】依赖 filesafety
│   │   ├── catalog.go          # Banana / VB-CABLE / VAC Lite 校验元数据与 DriverReadiness 合并函数
│   │   ├── detect.go           # SetupAPI 毫秒级媒体驱动检测（零 PowerShell）
│   │   ├── download.go         # 限域 HTTPS + 128MiB/120s 下载与临时文件发布
│   │   ├── verify.go           # 固定 SHA-256 + WinVerifyTrust Authenticode 证书指纹校验
│   │   ├── broker.go           # %ProgramFiles% 受保护 ACL 临时目录二次复核安装代理 (SEC-04)
│   │   ├── winget.go           # VB-Audio.Voicemeeter.Banana 安装/升级与 0x8A15002B / 0x8A150014 清单回退
│   │   └── driver_test.go      # 驱动探测、校验与 WinGet 单测
│   ├── browser/                # 【领域层】依赖 filesafety, shortcut.LinkReader（无 LinkWriter）
│   │   ├── embed/              # //go:embed 立体音基础模板（First Run / Local State / Default/{Bookmarks,Preferences}）
│   │   ├── embed_overrides/    # brave / edge / whale 厂商覆盖预设
│   │   ├── discover.go         # 11 内置(5 主+6 次级) + StartMenuInternet 自动发现 + .lnk 只读解析/防撞名 + custom_browsers.json
│   │   ├── template.go         # 母版初始化、Local State 注册与可选实验项合并、Flags 对照表、独立窗口与占用检查
│   │   ├── trim.go             # 白名单瘦身 + JSON 深度脱敏防串号与体积统计
│   │   ├── clone.go            # CloneStrategy（默认 User Data 子 Profile / 独立 --user-data-dir）
│   │   ├── archive.go          # 单包多选 / 合集包 .zip 安全导入自动归位与导出
│   │   └── browser_test.go     # 发现、瘦身脱敏、双模式克隆与 ZIP 单测
│   ├── review/                 # 【领域层】零横向依赖
│   │   ├── launchpad.go        # 一键唤起 Banana、mmsys.cpl、ms-settings 与目标文件夹
│   │   └── launchpad_test.go   # 复查映射与路径单测
│   ├── app/                    # 【编排层】汇聚各领域层，向 UI 提供唯一调用入口
│   │   ├── state.go            # AppSnapshot / UserDraft / LogRing（300 条环形日志）
│   │   ├── elevate.go          # 普通权限试探 + 按需 UAC 命令行提权客户端封装（合并批处理）
│   │   ├── coordinator.go      # exclusiveOp 互斥锁、并发全量 Refresh (<50ms)、跨模块联动与 XML 导出
│   │   ├── coordinator_test.go # Coordinator 编排单测
│   │   └── quicksetup.go       # 3 步快速配置编排与就绪度状态机
│   └── ui/                     # 【表现层】可引用领域值类型与只读辅助函数，变更动作经 internal/app 发起
│       ├── icon.svg            # 应用矢量图标源文件
│       ├── theme.go            # 浅色/深色令牌、电蓝主 CTA、信号绿状态色、线性矢量图标
│       ├── state.go            # MyGo ui.Signal 绑定层（通过 win.Update 投递 Snapshot）
│       ├── shell.go            # 38px 标题栏 + 216px 侧边栏 + VoiceMeeter 微控卡 + 30px 状态栏与 156px 日志抽屉
│       ├── page_quick.go       # 页面 1：3 步手风琴向导
│       ├── page_vm.go          # 页面 2：5 通道 L/R 摆位微调音台预览
│       ├── page_audio.go       # 页面 3：分段切换（4 通道路由 | 设备对齐、A1 独占与端点清理）
│       ├── page_browser.go     # 页面 4：多浏览器清单表、双模式生成、可选实验项/Flags 对照表、批量 ZIP 与母版工具
│       ├── page_drivers.go     # 页面 5：驱动安装、半就绪态提示与本地包兜底
│       ├── page_review.go      # 页面 6：固定列宽核验表与 6/6 收尾条
│       ├── dialogs.go          # 通用确认框、VBAN 风险弹窗、添加自定义浏览器、User Data 覆盖、批量导入 ZIP
│       └── shell_test.go       # ui.NewTester 无头测试 + 强断言 tt.Untracked() == 0
└── .github/workflows/release.yml
```

### 严格单向依赖图（DAG）

```text
cmd/stereo-kit (Composition Root + UAC Entry)
      │
      ├──► internal/ui ──► internal/app
      │      │                   │
      │      │   ┌───────┬───────┼──────────┬──────────┬──────────┬──────────┐
      │      │   ▼       ▼       ▼          ▼          ▼          ▼          ▼
      │      │ voicemeeter  audio        driver     browser    startup    review
      │      │   │    │      │              │        │   │        │
      │      │   │    └──────┼──────────────┼────────┼───┼────────┘
      │      │   │           │              │        ▼   ▼
      │      │   │           │              │       shortcut (browser仅用LinkReader；app亦用LinkReader)
      │      │   │           ▼              │            │
      │      │   │        comthread ◄───────┼────────────┘
      │      │   ▼           ▼              ▼
      └──► internal/filesafety (原子写盘 / JSONStore / PE版本 / 安全ZIP / KnownFolder路径)
```

> 注：为保持简洁，图中省略了 `internal/ui` 对各领域包（`audio`、`browser`、`driver`、`review`、`startup`、`voicemeeter`）值类型与只读格式化辅助函数的引用；全库保持严格无环 DAG。
