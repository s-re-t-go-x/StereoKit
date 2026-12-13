# 03 · 多浏览器 Profile 母版、瘦身与双模式批量生成规格

本模块针对多浏览器独立音频环境场景设计，支持 **全局批量导入多浏览器模板（单包多选 / 合集包）→ 统一清单表一键生成 Profile**（**默认直接放进各浏览器 `User Data` 作为子 Profile**：目标浏览器关闭且未加锁时先备份再自动注册进 `Local State`，运行中时保持 `Local State` 不变并提示首次拉起注册；同时支持切换为独立 `--user-data-dir` 目录**），并且**不生成任何 `.lnk` 桌面快捷方式**。

- **不污染日常配置**：`默认 User Data 子 Profile` 模式默认仅创建新子文件夹（如 `Profile-Stereo01`），强制禁止使用 `Default`/`Profile *` 等保留名称及覆盖已存在目录；目标浏览器关闭且未加锁时安全注册 `profile.info_cache` / `profiles_order`（写前生成 `.stereokit-YYYYMMDDHHMMSS.bak` 非覆盖备份），运行中时完全不改 `Local State`；可选“写入浏览器音频实验项”同样强制要求浏览器关闭与锁文件检测后合并；`独立目录` 模式绝不读写默认主配置目录。
- **不强杀主浏览器**：绝不终止用户正在运行的多开窗口或主浏览器进程；子 Profile 模式即使浏览器正在运行也可安全创建。

---

## 1. 支持的浏览器、默认 `User Data` 与自动发现机制

### 1.1 主展示内置浏览器（5 款，始终列于清单）

| 浏览器标识 | 显示名称 | 可执行文件名 | 常见默认安装路径（依次探测 + `App Paths`） | 默认 `User Data` 目录 |
| :--- | :--- | :--- | :--- | :--- |
| `chrome` | Google Chrome | `chrome.exe` | `%ProgramFiles%\Google\Chrome\Application\chrome.exe`<br>`%ProgramFiles(x86)%\Google\Chrome\Application\chrome.exe`<br>`%LOCALAPPDATA%\Google\Chrome\Application\chrome.exe` | `%LOCALAPPDATA%\Google\Chrome\User Data` |
| `edge` | Microsoft Edge | `msedge.exe` | `%ProgramFiles(x86)%\Microsoft\Edge\Application\msedge.exe`<br>`%ProgramFiles%\Microsoft\Edge\Application\msedge.exe`<br>`%LOCALAPPDATA%\Microsoft\Edge\Application\msedge.exe` | `%LOCALAPPDATA%\Microsoft\Edge\User Data` |
| `brave` | Brave Browser | `brave.exe` | `%ProgramFiles%\BraveSoftware\Brave-Browser\Application\brave.exe`<br>`%ProgramFiles(x86)%\BraveSoftware\Brave-Browser\Application\brave.exe`<br>`%LOCALAPPDATA%\BraveSoftware\Brave-Browser\Application\brave.exe` | `%LOCALAPPDATA%\BraveSoftware\Brave-Browser\User Data` |
| `iron` | SRWare Iron | `chrome.exe` / `iron.exe` | 8 条候选路径（覆盖 `%ProgramFiles%` / `%ProgramFiles(x86)%` / `%LOCALAPPDATA%` 下 `SRWare Iron` 与 `SRWare Iron (64-Bit)` 的 `chrome.exe` / `iron.exe`） | `%LOCALAPPDATA%\Chromium\User Data` |
| `vivaldi` | Vivaldi | `vivaldi.exe` | `%LOCALAPPDATA%\Vivaldi\Application\vivaldi.exe`<br>`%ProgramFiles%\Vivaldi\Application\vivaldi.exe`<br>`%ProgramFiles(x86)%\Vivaldi\Application\vivaldi.exe` | `%LOCALAPPDATA%\Vivaldi\User Data` |

### 1.2 次级内置浏览器（6 款，仅本机检测到已安装时显示）

| 浏览器标识 | 显示名称 | 可执行文件名 | 默认 `User Data` 目录 | Flags URL 前缀 |
| :--- | :--- | :--- | :--- | :--- |
| `whale` | Naver Whale | `whale.exe` | `%LOCALAPPDATA%\Naver\Naver Whale\User Data` | `whale://` |
| `opera-gx` | Opera GX | `opera.exe` / `launcher.exe` | `%APPDATA%\Opera Software\Opera GX Stable` | `opera://` |
| `opera` | Opera | `opera.exe` / `launcher.exe` | `%APPDATA%\Opera Software\Opera Stable` | `opera://` |
| `cent` | Cent Browser | `chrome.exe` | `%LOCALAPPDATA%\CentBrowser\User Data` | `chrome://` |
| `thorium` | Thorium | `thorium.exe` | `%LOCALAPPDATA%\Thorium\User Data` | `chrome://` |
| `chromium` | Chromium | `chrome.exe` | `%LOCALAPPDATA%\Chromium\User Data` | `chrome://` |

### 1.3 三轮自动发现与自定义浏览器

- **三轮发现机制**：① 扫描预置 11 款规格（候选路径、`App Paths`、`HKLM(64/32)/HKCU\Software\Clients\StartMenuInternet` 与 `Uninstall`，自动排除 `canary`/`beta`/`nightly`/`dev` 预览通道并用 `icudtl.dat` + pak/snapshot 校验过滤 Electron/CEF/NW/QtWebEngine）；② Pass B 将未命中内置规格的其余 `StartMenuInternet` Chromium 浏览器自动收录为 `auto-<sha256[:4]>` 并推测 `User Data`；③ Pass C 追加 `%LOCALAPPDATA%\StereoKit\custom_browsers.json` 中的 `custom-<sha256[:4]>` 自定义条目。
- **双入口统一配置**：在 **`浏览器模板`** 清单栏右上角与 **`系统声音` 4 通道路由卡片**内均提供 `+ 添加自定义浏览器` 入口；
- **`.exe` 与桌面 `.lnk` 快捷方式支持（选一次 → 核对确认）**：文件选择器同时允许选择 `.exe` 或 `.lnk`；选中 `.lnk` 时通过 `IShellLinkW` 只读解析出目标 `.exe`、快捷方式显示名与参数中的 `--user-data-dir`；
- **智能防撞名与 `User Data` 自动探测回填**：
  - 当可执行文件名是 `chrome.exe` / `msedge.exe` / `browser.exe` / `launcher.exe` 等通用名时，按 `快捷方式名 → 非通用 exe 名称 → 跳过 application/bin/app/program/chrome 后的上层目录名` 推导默认显示名（最多向上查 4 级，不读取 PE `ProductName`）；
  - 依次探测 `exeDir\User Data`、`exeDir\Data\profile`、`exeDir\Profile`、`parent\User Data`、`parent\Data\profile` 自动回填并展示识别状态徽章（未探测到时提示用户确认或手动指定，回退 `<exeDir>\User Data`）；此外支持针对任意浏览器单独修改/还原 `User Data` 路径；
- **校验、去重与三处同步**：校验目标为真实存在的常规 `.exe` 文件并读取版本号，按规范化**完整 `.exe` 路径**去重后连同 `userDataDir` 存至 `custom_browsers.json`，同步更新 **`浏览器模板`**、**`系统声音`** 与 **`快速配置` 第 3 步**；
- **绑定态删除防误删确认**：移除已被分配到 `系统声音` 4 通道或直出物理 `A1` 的自定义浏览器时，先弹窗确认并告知将同步解除对应的音频通道绑定（绝不删除本地程序或 Profile 文件）。

**版本号探测**：扫描可执行文件同级目录下的版本子目录（匹配 `^([0-9]+)\.([0-9]+)(?:\.[0-9]+)+$`，取首个匹配目录并结合 PE `VS_FIXEDFILEINFO` 读取版本号），用于动态生成匹配当前主版本的 `temporary-unexpire-flags-m*@1`（涵盖 `[max(145, major-4) .. major]`；当主版本未知或低于 `145`（如 Whale `3.x`）时回退按 `150` 生成 `m146..m150`）。

---

## 2. 目录布局、双存放模式与合集包结构

软件自身的所有状态与工作文件（`disabled_endpoints.json`、`exclusive_mode_state.json`、`app_audio_routing.json`、`custom_browsers.json`、导入缓存 `templates\` 及驱动下载缓存 `cache\`）**固定存储在 `%LOCALAPPDATA%\StereoKit\`**（绝不在 `StereoKit.exe` 同级目录或桌面散落配置文件）。

### 2.1 双存放模式对比

| 模式 | 默认状态 | 写入目标位置 | 默认命名与数量 | 对 `Local State` 的影响 | 生成后衔接方式 |
| :--- | :--- | :--- | :--- | :--- | :--- |
| **`默认 User Data（子 Profile）`** | **默认启用** | 直接写入各浏览器 `User Data`（如 `%LOCALAPPDATA%\Google\Chrome\User Data\Profile-Stereo01\`） | 默认每浏览器 **`1` 份**（上限 `3`）；目录名 **`Profile-Stereo01`**；浏览器内 `Preferences` 显示名 **`立体音 01`**（可在浏览器内随时改名）；**始终禁止覆盖已存在目录与 `Default` / `Profile *`** | **浏览器关闭且未加锁时**自动注册 `profile.info_cache` / `profiles_order`（写前备份 `.stereokit-*.bak`）；**运行中时**不改 `Local State` 并提示拉起注册；可选勾选“写入音频实验项”（需关闭浏览器且无锁文件，作用于全 Profile） | 提供 **`打开目录`**、**`复制启动参数`**（`--profile-directory=Profile-Stereo01 ...`）、**`拉起待注册`** 与分浏览器 **`flags` 手动对照表** |
| **`独立目录 (--user-data-dir)`** | 可选切换 | 弹系统目录选择器指定根目录，按浏览器子目录输出完整独立 `User Data`（如 `<OutputRoot>\Chrome\Profile-Stereo01\`） | 默认 **`1` 份**（上限 `3`）；目录名 **`Profile-Stereo01`** | 复制完整独立 `Local State` + `Default/`、清洗唯一标识并对非导入模板合并音频实验项 | 提供复制路径清单、复制音频参数、`打开目录` 与单条 **`拉起测试`**，供外部 Profile 工具接管 |

### 2.2 工作目录与多浏览器合集包结构

```text
%LOCALAPPDATA%\StereoKit\
└── templates\
    └── <browser-id>\
        └── <template-slug>\
            ├── template.meta.json     # 母版元数据（browser_id 供批量导入自动归类）
            └── user-data\             # 标准模板内容（含 Local State / First Run / Default\）

# 多浏览器合集包 .zip 结构：
立体音全套合集.zip
├── chrome\
│   ├── template.meta.json
│   └── user-data\...
├── edge\
│   ├── template.meta.json
│   └── user-data\...
└── brave\...
```

`template.meta.json` 字段设计：
```json
{
  "id": "chrome-audio-clean-v1",
  "name": "Chrome 立体音标准母版",
  "browser_id": "chrome",
  "created_at": "2026-01-01T12:00:00Z",
  "trimmed_at": "2026-01-01T12:08:00Z",
  "size_before_bytes": 358612992,
  "size_after_bytes": 15309209,
  "audio_flags_seeded": true,
  "sanitized": true,
  "notes": "已禁用 WebRTC 自动调音量与全局回声消除，含基础扩展"
}
```

---

## 3. 完整三步闭环设计

### 模板来源与主流程定位
1. **全局批量导入（单包多选 / 合集包自动归类）**：
   - 软件编译时通过 `//go:embed` 内嵌基础模板 **`embed/`**（含 `First Run`、`Local State` 预置 2 项音频旗标与 `intl.app_locale: "zh-TW"`、`Default/Bookmarks` 默认书签及 `Default/Preferences` 预置语言/弹窗/禁用后台驻留与自动填充等）及 **`embed_overrides/{brave,edge,whale}/`** 厂商覆盖预设（母版初始化与独立目录克隆时按 `browser_id` 深度合并），开箱即用；
   - 点击顶部 **`导入模板 ZIP（可多选/合集）`** 时，支持一次多选多个单浏览器 `.zip` 或选择 1 个多浏览器合集包 `.zip`，经 SEC-04 安全 ZIP 校验（含 `CONIN$`/`CONOUT$`、`0x7f`、主名尾空格设备名拦截与 `os.Lstat` + 原子 `os.Mkdir`）后按清洗校验后的 `template.meta.json -> browser_id` 自动归类存放到 `%LOCALAPPDATA%\StereoKit\templates\`（`ResolveTemplateDir` 强制校验两级目录不出界；100 次冲突后缀耗尽时 Fail-Closed 中止而不覆写），并自动为对应浏览器切换为“外部 ZIP”；对缺失 `browser_id` 的单包在弹窗中提供下拉手动指派。
2. **统一多浏览器清单表批量生成**：
   - 清单表一屏列出所有已装/自动发现及自定义浏览器，可全选或单独勾选多个目标浏览器、逐行切换内置/外部模板、调整生成数量（默认 **`1` 份**、上限 **`3` 份**）并单独覆写某浏览器的 `User Data` 目录，一次点击生成全部所选浏览器的 Profile。
3. **附带快捷制作工具（面向模板制作人）**：
   - `母版制作（附带工具）` 保留在分段切换次页，支持选择目标浏览器独立启动编辑、一键瘦身脱敏，并支持 **`导出单浏览器 ZIP...`** 与 **`导出多浏览器合集包 ZIP...`**。

### 第一步：新建母版与编辑（附带工具）

1. **新建母版初始化**：
   - 复制内置 `embed/`（及匹配的 `embed_overrides/<browser_id>/`）到 `user-data/`、`user-data/Default/`，含 `First Run`、`Local State`、`Default/Preferences` 等预设。
   - 若勾选“预注入立体音优化配置”（默认勾选）：
     - 在 `Local State` 写入：
       ```json
       {
         "browser": {
           "enabled_labs_experiments": [
             "temporary-unexpire-flags-m150@1",
             "...",
             "enable-webrtc-allow-input-volume-adjustment@2",
             "chrome-wide-echo-cancellation@2"
           ]
         }
       }
       ```
     同时确保 `Default/Preferences` 中 `background_mode.enabled = false`（防止关掉母版窗口后后台进程继续锁死目录）。
2. **启动母版进行可视化配置**：
   - 运行：
     `"<browser.exe>" --user-data-dir="<template>/user-data" --no-first-run --no-default-browser-check --disable-features=WebRtcAllowInputVolumeAdjustment,ChromeWideEchoCancellation`
   - 用户可在该独立窗口中安装扩展、调整设置、收藏书签、配置站点权限，完成后**关闭该母版窗口**。

---

### 第二步：一键瘦身与脱敏（Trim & Sanitize）

#### 2.1 占用检查（前置硬门禁）
瘦身、导包与删除前必须确认目标母版未被锁文件占用：
1. 检查 `user-data/SingletonLock`、`SingletonSocket`、`SingletonCookie` 与 `lockfile` 是否存在或拒绝读写打开；
2. 若检测到母版仍被占用，明确提示用户关闭该母版窗口，**绝不强杀进程**。

#### 2.2 瘦身规则（严格白名单 + 深度 JSON 脱敏）

**A. 顶层与扩展/缓存清理规则**：
- 顶层仅保留 `First Run`、`Local State`、`Default` / `Profile *` 目录及（勾选“保留媒体 DRM 组件”时的）`WidevineCdm/`；其余运行态锁文件、崩溃转储、着色器缓存、组件缓存与安全浏览模型目录全部删除；
- Profile 目录内采用**严格白名单**：保留 `Preferences`、`Secure Preferences`、`Bookmarks`、`Extensions/`（剔除 `Temp/`、`nmmhkkegccagdldgiimedpiccmgmieda` 及 `location == 5/10` 内置组件扩展，检测并报告 `location == 4` 未打包开发扩展）、`Local Extension Settings/`、`Sync Extension Settings/`、`Managed Extension Settings/`、`Extension Rules/`、`DNR Extension Rules/`、`Extension Scripts/`、`Extension State/`（清理仅剩 `CURRENT`/`MANIFEST-*` 的空 LevelDB 目录）及 `IndexedDB/` 中 `chrome-extension_*` 目录；清理 `*.tmp` 与非数字 LevelDB WAL（保留 `^[0-9]+\.log$`）及全部大体积网页缓存；
- 勾选 **脱敏防串号（`SanitizeIdentity`，默认开启）** 时：清理 `Cookies`、`Network/Cookies*`（非脱敏保留 `Cookies`、`Cookies-journal`、`Cookies-wal`、`Cookies-shm`）、`Login Data*`、`Web Data*`、`History*`、`Top Sites*`、`Visited Links`、`Favicons*`、`Local Storage/`；当无用户扩展时同时移除 `Secure Preferences`；并对 `Local State` 与 `Preferences` 执行深度字段脱敏（清洗 `os_crypt`、遥测/机器 ID、`savefile`、窗口位置、站点/媒体参与度等，并将 `media.audio_input.user_preference_ranking` 过滤至仅保留 `default` 及 Voicemeeter / VB-CABLE / VAC 项）。

#### 2.3 瘦身效果反馈
- 清理前后分别统计 `user-data` 体积并由 `Coordinator` 更新 `template.meta.json`，展示瘦身前后体积对比与已清理条目数。

---

### 第三步：批量生成与外部/首次注册衔接（无快捷方式）

1. **统一批量参数**：
   - 目标浏览器清单（默认勾选已安装的 Chrome、Edge 与自定义浏览器，按需多选 Brave / Iron / Vivaldi / 次级或自动发现浏览器；支持单行覆写 `User Data` 目录）。
   - 存放方式：**`默认 User Data（子 Profile）`**（默认）或 **`独立目录 (--user-data-dir)`**。
   - 目录前缀（默认 **`Profile-Stereo`**）、起始编号（默认 `1`，固定补零生成 **`Profile-Stereo01`**）、浏览器内显示名（默认 **`立体音`** → **`立体音 01`**，可在浏览器内自由改名）、每浏览器生成数量（默认 **`1`**，范围 **`1..3`**，`MaxCloneCountPerBrowser = 3`）。
   - **冲突保护**：`跳过同名目录（不覆盖）` 默认开启。
2. **生成动作**：
   - **`默认 User Data` 模式**：将内置/导入模板的 `Default/` 内容复制到 `<UserDataDir>\<Profile-Stereo01>\` 并写入 `Preferences -> profile.name`（如 `立体音 01`）；当 OS 4 通道路由尚未应用或处于脏态时按需预填 `media.audio_input.user_preference_ranking`。当目标浏览器**已完全关闭且未加锁**时自动将其注册进 `Local State`（`profile.info_cache` / `profiles_order`，写前先做 `.stereokit-YYYYMMDDHHMMSS.bak` 非覆盖备份）；**当浏览器正在运行时**不修改 `Local State` 或其他已有 Profile，标为 `needs_launch` 待首次拉起注册；绝不创建任何 `.lnk` 快捷方式。
   - **`独立目录` 模式**：弹窗选定输出根目录，将模板 `user-data/` 复制到 `<OutputRoot>\<BrowserSubdir>\<Profile-Stereo01>\`，清洗 `Local State` 中的唯一/遥测/加密标识（`client_id`、`install_date`、`machine_id`、`os_crypt` 等），对非导入模板自动合并音频实验项，不创建 `.lnk`。
3. **生成后操作入口**：
   - **`默认 User Data` 模式**：每行提供 **`打开目录`**、**`复制启动参数`**（`--profile-directory=Profile-Stereo01 --disable-features=WebRtcAllowInputVolumeAdjustment,ChromeWideEchoCancellation`）、**`拉起待注册`** 与 **`flags` 手动对照表**；
   - **`独立目录` 模式**：提供复制路径清单、复制推荐音频参数、打开输出目录及每行 **`拉起测试`**。
4. **音频实验项生效途径（默认子 Profile 模式的三种等价方式）**：
   - **途径 1 · 复制启动参数启动（默认推荐）**：由外部 Profile 工具或命令行带上 `--disable-features=WebRtcAllowInputVolumeAdjustment,ChromeWideEchoCancellation` 启动对应子 Profile，无需改动浏览器全局 `Local State` 实验项。
   - **途径 2 · 可选项“写入浏览器音频实验项”（默认不勾选）**：
     - 勾选后执行前必须通过 `Toolhelp32` 检查同一规范化完整 `.exe` 路径的浏览器进程；若仍在运行则**拒绝执行并提示关闭，绝不强杀进程**。
     - 读取目标 `User Data\Local State` 时仅做结构化合并（保留其余全部字段），仅向 `browser.enabled_labs_experiments` 合并写入 `enable-webrtc-allow-input-volume-adjustment@2`、`chrome-wide-echo-cancellation@2` 与按当前版本生成的 `temporary-unexpire-flags-m*@1`。
     - 写入前必须在同目录生成非覆盖备份 `Local State.stereokit-YYYYMMDDHHMMSS.bak`，随后原子替换。界面必须明确提示：**该实验项会作用于该浏览器的全部 Profile**。
   - **途径 3 · `flags` 手动对照表（可一键复制）**：按当前所选浏览器生成两项实验旗标说明，方便用户在浏览器地址栏手动设置：
     - Google Chrome / SRWare Iron / Cent / Thorium / Chromium / 自动或自定义浏览器：`chrome://flags/#enable-webrtc-allow-input-volume-adjustment` → **Disabled**，`chrome://flags/#chrome-wide-echo-cancellation` → **Disabled**；
     - Microsoft Edge：`edge://flags/#enable-webrtc-allow-input-volume-adjustment` → **Disabled**，`edge://flags/#chrome-wide-echo-cancellation` → **Disabled**；
     - Brave：`brave://flags/#enable-webrtc-allow-input-volume-adjustment` → **Disabled**，`brave://flags/#chrome-wide-echo-cancellation` → **Disabled**；
     - Vivaldi：`vivaldi://flags/#enable-webrtc-allow-input-volume-adjustment` → **Disabled**，`vivaldi://flags/#chrome-wide-echo-cancellation` → **Disabled**；
     - Naver Whale：`whale://flags/...` → **Disabled**；Opera / Opera GX：`opera://flags/...` → **Disabled**。
5. **模板 ZIP 导入与导出（单包 / 合集包）**：
   - **导出**：在附带制作工具中支持 `导出单浏览器 ZIP...` 与 `导出多浏览器合集包 ZIP...`（弹系统 `GetSaveFileNameW` 对话框）；打包与目录克隆（`writeDirToZip` / `copyDirRecursive`）均自动跳过符号链接及非常规文件，且合集导出会校验并去重目录前缀。
   - **导入**：支持多选单包或合集包 `.zip`，严格执行安全 ZIP 校验后按清洗后的 `browser_id` 自动归位（缺失 `browser_id` 的单包弹窗手工指派）。

---

## 4. 已知技术边界与诚实提示

1. **同浏览器专用原则**：Chrome / Edge / Brave / Iron / Vivaldi 等浏览器的扩展签名校验与 `Preferences` 字段存在差异，跨浏览器硬套母版容易导致扩展失效或重置，界面默认按浏览器隔离筛选。
2. **Windows DPAPI / App-Bound Encryption 与 `Secure Preferences` MAC 限制**：Chromium 对 Cookie 和保存密码采用本机与可执行文件路径绑定加密，同时对扩展权限采用本机 `Secure Preferences` HMAC 校验。**母版不应保留敏感账号登录态**；外部含扩展模板跨机导入后若触发 MAC 校验失败，浏览器可能自动重置扩展状态（界面需如实提示）。
3. **启动参数有效性**：`--disable-features=...` 与 `Local State` 实验项的实际效果取决于目标浏览器的内核版本。
4. **子 Profile 显示名注册行为**：目标浏览器处于关闭状态生成时，工具已直接向 `Local State` 写入 `profile.info_cache`（含 `立体音 01` 显示名）；当浏览器正在运行时生成，需通过带 `--profile-directory=Profile-Stereo01` 的首次拉起触发浏览器自身将其登记进 `Local State`。
