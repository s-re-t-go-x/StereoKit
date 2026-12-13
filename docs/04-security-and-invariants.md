# 04 · 安全基线与工程不变量契约（SEC-01 ~ SEC-11）

本文档定义 `StereoKit`（`stereo-kit`）全代码库必须严格遵守的安全、并发与系统操作底线，并对应自动化测试验收门槛。

---

## SEC-01 · 线性 XML 解析与内存上限
- 读取外部或自建 XML 强制使用 `io.LimitReader(f, MaxXMLBytes+1)` 执行有界读取，校验大小 `<= 8 MiB`（`8 * 1024 * 1024` 字节）。
- 必须使用**线性字符扫描器**解析标签内 `name="value"` / `name='value'` 属性，严禁跨标签回溯正则，确保面对畸形长属性保持 $O(N)$ 耗时。
- 兼容 VB-Audio 导出的重复 `<VoiceMeeterParameters>` 标签；仅在 `<VoiceMeeterBUSEQ` 之前截取主混音区参数，避免把 EQ 单元里的 `<Bus>` 误认作主总线增益。

## SEC-02 · 原子文件操作与非覆盖备份
- 所有关键配置文件写入（通过 `SHGetKnownFolderPath(FOLDERID_Documents)` 解析的 `<Documents>\Voicemeeter\立体音_YYYYMMDDHHMMSS.xml`、浏览器 `Local State` / `Preferences`、`disabled_endpoints.json`、`exclusive_mode_state.json`、`app_audio_routing.json`、`custom_browsers.json`）必须遵循：**同目录唯一临时文件 → 完整写入 → `Sync()` 刷盘 → 关闭句柄 → `os.Rename` 或 Win32 `ReplaceFileW` 原子替换**。
- 自建时间戳配置 `立体音_YYYYMMDDHHMMSS.xml` 若遇同秒文件名已存在，禁止静默覆盖（应顺延或附加无冲突序号）；且必须确认 XML 已完整写盘 `Sync()` 后，才可写入 `VMB_StartupFile` 与 `VMB_UseStartupFile = 1`。
- 写入自定义 XML 时，仅替自建模板填充当前用户的 `<Documents>\Voicemeeter` 作为 `<RecordDirectory>`，绝不擅自改写用户外部导入文件中的自定义录音路径；所有 XML 属性与设备名均执行转义并剥离 XML 1.0 非法控制字符，Remote 脚本回退路径（`VBVMR_SetParametersW`）严格拒绝含 `"`、`\r`、`\n`、`\x00` 的路径。
- 当 `User Data` 子 Profile 生成阶段在目标浏览器关闭时自动注册进 `Local State`，或用户显式勾选向默认浏览器 `User Data\Local State` 写入音频实验项时，写入前必须在同目录生成非覆盖备份 `Local State.stereokit-YYYYMMDDHHMMSS.bak`。

## SEC-03 · VBAN 网络配置风险展示与 SHA-256 确认绑定
- 扫描 `<VBAN>`、`<VBANStreamOut>`、`<VBANStreamIn>`、`<VBANCommandIn>`、`<VBANDataIn>`、`<VBANDataOut>`、`<VBANFrameOut>`；只要同一标签下任一 `status` 属性存在非 `"0"` 值（包括不可解析字符串，且禁止后续重复 `status="0"` 或空属性覆盖已识别的启用状态）即视为启用。
- 导入并应用启用 VBAN 的外部 XML 前，必须在确认弹窗中展示网络用途（收/发音频、网络控制、MIDI）及经过控制字符过滤的地址与端口，并绑定文件 **SHA-256**。
- 若确认后到关闭 VoiceMeeter 前文件 SHA-256 发生变化，立即中止并拒绝操作。不擅自删除用户的 VBAN 配置。

## SEC-04 · 驱动下载、校验与 UAC 提权安装 Fail-Closed 链路
- **下载边界**：仅允许 `https://` 默认 443 端口、无内嵌凭证；重定向仅限原 Trusted Host；单包上限 `128 MiB`、超时 `120s`；先写临时文件校验完整长度再 `os.Rename` 发布。
- **系统 DLL 与本地模块边界**：全部 Windows 系统库（`version.dll`、`kernel32.dll`、`setupapi.dll`、`ole32.dll`、`combase.dll`、`shell32.dll`）一律通过 `windows.NewLazySystemDLL` 强制从 `System32` 加载，禁用 `syscall.NewLazyDLL`；加载 `VoicemeeterRemote64.dll` 前校验 `filepath.IsAbs`。`winget.exe` 优先通过 `FOLDERID_LocalAppData\Microsoft\WindowsApps\winget.exe` 解析。
- **ZIP 解压边界**：使用 `os.Lstat` 预检并在已有父目录下通过原子 `os.Mkdir` 新建空目录解压（绝不覆盖）；限制条目 `<= 4096`、总解压 `<= 256 MiB`；禁止绝对路径、`.`/`..`、结尾空格或点号、`0x7f`、Windows 非法字符与保留设备名（含 `CONIN$`/`CONOUT$`、`COM1-9`/`LPT1-9` 及去主名尾空格后的等价保留名）、链接/特殊文件、非 `Stored/Deflated` 压缩方式及大小写重复路径。
- **哈希与签名双重校验（Fail-Closed）**：
  - **VB-CABLE / VAC Lite 官网自动下载**：严格核验官方包固定 SHA-256 与 Authenticode 签名（`Valid`）及发布者证书指纹；离线、吊销检查失败或杀软拦截导致验证未通过时一律中止。
  - **VoiceMeeter Banana**：由于版本迭代频繁，不固定单一 SHA-256；通过 WinGet 官方清单校验（遇到 `0x8A150014` 且 Banana EXE 在位时回退至 WinGet 清单限域 `download.vb-audio.com` + SHA-256 下载安装）或本地官网安装包证书校验安装。
  - **三者通用本地安装包兜底**：当用户选择本地已下载的 Banana / VB-CABLE / VAC Lite 安装包（`.zip` / `.exe`）时，签名校验通过绑定同一打开句柄的 `WinVerifyTrustEx` 直接从已验签主签名及逐个验签通过的嵌套次签名提取签名者叶子证书指纹（不扫描未验签的嵌入式证书袋）：本地 `.exe` 强制校验证书有效（`Valid`）且匹配固定厂商证书指纹（VB-Audio / Muzychenko）；本地 `.zip` 先计算展示文件 **SHA-256** 交由用户确认，并在提权代理内复核源 SHA-256 后于受保护目录解压校验内嵌 `.exe` 的 Authenticode 签名与指纹。
- **受保护目录提权代理（Broker）**：绝不从用户可写缓存目录直接执行提权安装程序。通过 `ShellExecuteExW("runas")` 在经 `FOLDERID_ProgramFiles` 定位的 `%ProgramFiles%` 下创建**仅允许 `Administrators (S-1-5-32-544)` 与 `SYSTEM (S-1-5-18)` 完全控制**（并校验 Owner）的临时目录；强制校验命令行传入的 64 位十六进制源 `SHA-256`，仅接收常规文件且上限 `128 MiB`，暂存固定命名为 `payload<ext>`，并在受保护目录内再次复核 `expectedSourceSHA256` 及 `.exe` Authenticode 签名与指纹后，再启动可见官方向导（等待最长 15 分钟）；超时则保留缓存，结束时仅安全删除本次唯一目录。
- 严禁提供关闭杀毒软件、添加 Defender 排除项或修改安全设置的任何功能。

## SEC-05 · 进程终止与浏览器并发保护边界
- 停止 Banana 必须先通过 Remote API 发送 `Command.Shutdown = 1.0` 等待正常退出；仅在手动停止/用户确认的一键应用超时后才允许强制结束（配置热加载失败后的重启回退不强杀）。
- 强制结束仅限当前 Windows 会话（通过 `ProcessIdToSessionId` 核验）且**在同一进程句柄上**通过 `QueryFullProcessImageNameW` 核验全路径属于已探测 Banana 主程序（`voicemeeterpro.exe` / `voicemeeterpro_x64.exe`）后才调用 `TerminateProcess`，防止 PID 复用误杀。
- **严禁结束任何 Potato 进程（`voicemeeter8*.exe`）或任何用户日常浏览器进程**；在执行按浏览器独立音频策略写入或恢复系统默认（`IAudioPolicyConfigFactory` 需运行时 PID）且目标浏览器当前未运行时，使用受 `JobObject`（`JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE`）托管的临时独立 `--user-data-dir` + `--headless=new` 静音 WebAudio 探测拉起取 PID 后立即终止并清理该自建临时子进程与目录（因为未恢复运行的挂起进程无法向 `AudioSrv` 注册音频会话），绝不触碰用户原配置与已开窗口。

## SEC-06 · 自启动检测准确性与不越权原则
- 完整扫描 `HKCU` & `HKLM` Startup 文件夹 `.lnk` + `HKCU` & `HKLM` 下 `64位/32位` `Run` 注册表项 + `StartupApproved` 禁用状态。
- 比较路径前统一展开环境变量、解析 8.3 短路径（如 `RUNNER~1`）并规范化 `\\?\` / `\\?\UNC\` 扩展路径前缀。
- 任意查询异常时显示“无法检测”并禁用设置按钮；Windows 禁用时提示手动开启，绝不新增重复项绕过禁用；`HKLM` 所有用户项未隐藏时提示用户自行调整，工具不为此请求管理员权限。
- 本工具自身**永不**设置开机自启动；`-h` 仅隐藏 Banana 主窗口，不写试用计数，不跳过厂商授权提示。
- 写入 `HKCU\VB-Audio\VoiceMeeter` 严格限定于 Banana 菜单默认项（`AutoRestart`、`AutoRestartAll`、`SysTray`、`DelayedStartS`、`SysTrayShowOnRun`、`HideMode`）及 Banana 启动配置挂载键（`VMB_StartupFile`、`VMB_UseStartupFile`），严禁修改 `install`、`nbLaunch`、`done` 或任何 Potato 相关键值。

## SEC-07 · WinGet 安装与升级决策边界
- 严格使用包标识 `VB-Audio.Voicemeeter.Banana`，禁用 `--force` 等忽略校验参数。
- 首次安装使用 `install ... --no-upgrade`；检测到已安装 Banana 时默认保留，仅在界面明确确认后才用 `upgrade --include-unknown`。
- 将退出码按 `uint32` 识别 `0x8A15002B`（及 `0x8A150014` 无已登记包时按需触发清单限域下载回退），退出后复检 Banana 主程序文件是否真实在位。

## SEC-08 · 多浏览器母版、双模式 Profile 生成与自定义浏览器安全边界
- 母版瘦身与生成前必须检测母版目录未处于锁占用或活跃运行状态。
- 所有状态与模板缓存文件固定存放于 `%LOCALAPPDATA%\StereoKit\`；内置模板通过 `//go:embed` 随程序内嵌（含 `embed_overrides/{brave,edge,whale}/`）；独立目录批量克隆和 `.zip` 导出通过系统原生文件夹/保存对话框由用户显式选择目标路径。
- **`默认 User Data` 子 Profile 生成边界**：仅在目标浏览器 `User Data` 下新建未冲突的单段目录名子文件夹（如 `Profile-Stereo01`），强制拒绝路径穿越（`..`、`/`/`\`）、控制字符（含 `0x7f`）、Windows 保留设备名（含 `CONIN$`/`CONOUT$` 及主名尾空格变体）、`Default` / `System Profile` / `Guest Profile` / `Profile *` 等保留或日常目录名，始终禁止覆盖已存在同名目录（`os.Lstat` 判定，即使取消勾选 `跳过同名目录` 也 Fail-Closed 中止），绝不生成浏览器 `.lnk` 快捷方式。关于 `Local State`：当目标浏览器**已完全关闭且未加锁**时安全注册 `profile.info_cache` / `profiles_order`（写前先生成 `.stereokit-YYYYMMDDHHMMSS.bak` 非覆盖备份）；**当浏览器正在运行时**保持 `Local State` 不变并提示通过 `--profile-directory=...` 首次拉起注册（绝不强杀）；可选勾选“写入浏览器音频实验项”时同样强制要求 `runningCheck` 校验同一完整 `.exe` 路径进程未运行并联合校验 `User Data` 锁文件（`SingletonLock` 等），备份 `.bak` 后仅结构化合并 `browser.enabled_labs_experiments`。
- **独立目录克隆与打开入口边界**：仅输出纯净独立 `--user-data-dir` 目录，清洗克隆体 `Local State` 唯一标识，复制与打包自动跳过符号链接及非常规文件，绝不生成 `.lnk` 快捷方式且默认跳过已存在目录；复查/模板页 `OpenFolder` 严格拒绝开关前缀并校验目标确为目录后再拉起资源管理器。
- **单包多选与合集包 `.zip` 导入**：严格复用 SEC-04 的安全 ZIP 解压规则（限条目数、防路径穿越、防符号链接、防压缩炸弹），清洗并固化 `template.meta.json` 的 `browser_id` 后通过 `ResolveTemplateDir` 校验两级目录边界（100 次冲突耗尽直接失败不覆盖）。
- 默认勾选脱敏清理（清理 Cookie、保存密码、历史记录）防止批量克隆串号，并明确提示 Windows DPAPI 加密限制。
- **自定义浏览器注册与安全删除**：选择 `.lnk` 快捷方式时必须通过 `IShellLinkW` 执行**只读解析**；无论直接选 `.exe` 还是由 `.lnk` 解析所得，均必须校验为真实存在的常规 `.exe` 文件，按规范化完整 `.exe` 路径去重后连同 `userDataDir` 写入 `%LOCALAPPDATA%\StereoKit\custom_browsers.json`；当移除已被 `app_audio_routing.json` 规则绑定的自定义浏览器时，须先弹二次确认框告知解除对应通道绑定，且绝不删除本地硬盘上的浏览器程序或 Profile 目录。

## SEC-09 · 发布供应链与透明声明
- GitHub Actions 全部第三方 Action 固定 Commit SHA，顶层默认权限收紧为 `contents: read`（`actions/checkout` 配置 `persist-credentials: false`），并在 `build` 作业接入 `govulncheck` 门禁；`release` 作业不检出源码，独立申请 `contents: write` 并通过固定 SHA 的 `download-artifact` 与 `gh api` tag 校验发布产物；编译采用锁定 `go.sum` 与 `-trimpath`。
- 发布产物附带 `StereoKit.exe`、便携 ZIP、`build-info.json` 与 `SHA256SUMS.txt`。
- 如实告知用户：无代码签名证书的构建产物仍可能触发安全软件误报；系统默认声音设置、端点隐藏及应用级音频路由依赖的 `IPolicyConfig` 与 WinRT `IAudioPolicyConfigFactory` 为 Windows 非公开稳定接口，若未来系统版本不兼容将如实反馈错误代码并降级提示手工对照设置。

## SEC-10 · VoiceMeeter Potato 共存保护与不可达端点可逆禁用
- 启动及任何音频操作前必须执行 `EditionState` 检测（Banana 与 Potato 安装/进程/自启/配置）；即使在普通权限执行隐藏端点前，也会再次实时重探 `EditionState` 并校验安全锁（防止刷新后才启动 Potato 导致漏锁）。
- 一旦检测到 Potato 正在运行、已配置开机自启或版本探测出现异常（`PotatoSafeLock() == true`），自动锁定**禁止**执行不可达端点禁用、禁止停止 Potato、禁止修改 Potato 自启或配置；仅磁盘存在残留 Potato 时也须经用户强确认后才可解锁。
- 端点禁用严格限定于明确属于 VB-Audio Voicemeeter 系列且不在 Banana 4 个可达核心端点（`Input`、`Aux Input`、`Out B1/Output`、`Out B2/Aux Output`）内的虚拟端点（如 `Out B3/B4/B5`、`VAIO3`），**永久禁止禁用任何物理声卡、VB-CABLE 或 VAC Lite**。
- 禁用操作仅按需通过 UAC 提权执行，执行前必须将 `{ID, FriendlyName, Flow}` 写入 `%LOCALAPPDATA%\StereoKit\disabled_endpoints.json`，确保随时可一键完整恢复。
- 关闭独占模式仅限**当前选作 `Output A1` 的单个物理播放设备**（校验排除任何虚拟设备及其他物理声卡），通过按需 UAC 调用 `IPolicyConfig::SetPropertyValue`（`[12]`）设置 `{b3f8fa53-0004-438e-9003-51a46e139bfc}, pid=3/4 = 0`（严禁篡改 `HKLM\...\MMDevices` 注册表 ACL / `TrustedInstaller` 权限）；执行前必须按 `EndpointID` 将原始状态写入 `%LOCALAPPDATA%\StereoKit\exclusive_mode_state.json`，支持随时单独恢复。
- 按浏览器 4 通道成对独立音频路由必须校验目标 `.exe` 存在、强制同 `.exe` 互斥（不可同时占两个虚拟槽位或兼任物理直出），绝不强杀浏览器进程；标记为“独立使用物理设备”的浏览器除绑定播放端至所选物理 `A1` 外，录制端必须显式绑定到切换默认设备前预捕获的物理默认录制设备（无物理麦时留空并提示，绝不意外落入 `Out B1`）；写入新规则前先将旧账本与新规则按 `.exe` 合并落盘至 `%LOCALAPPDATA%\StereoKit\app_audio_routing.json`（保障中途失败亦可回滚），全部应用成功后再对本次移出路由的旧 `.exe` 调用 `ResetRoutingPlan` 并收敛账本，支持随时一键恢复系统默认；若当前 Windows 版本 `IAudioPolicyConfigFactory` 不兼容，Fail-Closed 中止写入并提供手工对照表与 `ms-settings:apps-volume` 快捷入口。

## SEC-11 · 按需提权子进程边界
- 日常主进程以普通权限运行；仅当普通权限调用 `IPolicyConfig::SetEndpointVisibility` / `SetPropertyValue` 返回 `E_ACCESSDENIED (0x80070005)` 或驱动安装需写入 `%ProgramFiles%` 时，才按需触发 `ShellExecuteExW("runas")`。
- **用户上下文隔离**：在标准用户账户通过 UAC 输入另一管理员凭证提权时，提权子进程的 `HKCU`、`%LOCALAPPDATA%` 与 `Documents` 属于该管理员而非当前桌面用户。因此提权子进程**严禁读写 HKCU、`%LOCALAPPDATA%`、Documents，也严禁执行应用级音频路由**；一切可逆恢复账本（`disabled_endpoints.json`、`exclusive_mode_state.json`）必须由父进程在发起提权**之前**持久化落盘。
- **命令行参数传递与独立重验**：所有批处理动作均通过 `windows.EscapeArg` 转义命令行参数传递给提权子进程（批处理负载限制 `<= 64 KiB`），绝不读取用户可写目录下的作业文件；提权子进程必须跳过单实例互斥，对 `DisableEndpointIDs` 与 `RestoreEndpointIDs` 均自行重新执行端点分类白名单校验（拦截非 Banana 不可达虚拟端点返回退出码 `4`）与当前会话运行中的 Potato 进程检查（`voicemeeter8*.exe`，不触碰 HKCU，不信任调用方输入），父进程通过 `ShellExecuteExW("runas")` 的进程退出码（`0` 或 `2..6`）判定结果（子进程虽向 stdout 输出 JSON 但不会被 UAC 拉起进程捕获）。
