# StereoKit 安全审计报告（Security Audit Report）

| 项目属性 | 详情 |
| :--- | :--- |
| **项目名称** | 立体音配置助手 · StereoKit（`stereo-kit`） |
| **目标版本** | `v1.0.0`（对照 [app.manifest](../cmd/stereo-kit/app.manifest#L3)） |
| **审计日期** | `2026-12-14` |
| **构建工具链** | Go `1.27.5`（`windows/amd64`，`CGO_ENABLED=0`，`-trimpath`） |
| **UI 框架** | `github.com/egoist/mygo`（纯 Go 原生 `ui` 包，无 WebView2 / Node.js / .NET 运行时依赖） |
| **总体结论** | 本轮审计共识别 15 项问题（含依赖、代码、CI/CD 与凭据卫生）。全部 High / Medium 风险项及可落地加固项均已直接修复，CI 已收紧为最小权限双作业并接入 `govulncheck` 门禁，发布二进制已重编覆盖；3 项需开发者取舍事项已按最终确认意见维持现状或交由本地清理。最终 `govulncheck` 报告 **0 漏洞**，全量静态检查、单元测试与无头界面测试全部通过。 |

---

## 1. 项目概况与审核范围

### 1.1 依赖清单与状态总览

| 模块路径 | 依赖类型 | 审计前版本 | 当前版本 | 编入主程序 | 漏洞与维护状态 |
| :--- | :--- | :--- | :--- | :--- | :--- |
| `github.com/egoist/mygo` | 直接依赖 | `v1.0.0-beta.9` | `v1.0.0-beta.9` | 是 | 无已知 CVE；处于 `beta` 预发布阶段（上游最新至 `v1.0.0-beta.12`，已确认暂保持） |
| `golang.org/x/sys` | 直接依赖 | `v0.48.0` | `v0.50.0` | 是 | 无已知 CVE；随 `x/net` 升级联动更新 |
| `github.com/ebitengine/purego` | 间接依赖 | `v0.11.1` | `v0.11.1` | 是 | 无已知 CVE；维护活跃 |
| `github.com/go-text/typesetting` | 间接依赖 | `v0.3.5` | `v0.3.5` | 是 | 无已知 CVE；维护活跃 |
| `golang.org/x/net` | 间接依赖 | `v0.59.0` | **`v0.64.0`** | 是（`publicsuffix`） | `v0.59.0` 存在 9 条 `GO-2026-*` 模块公告（调用路径未触发），已升级至 `v0.64.0` 清零 |
| `golang.org/x/text` | 间接依赖 | `v0.43.0` | **`v0.44.0`** | 是 | 无已知 CVE；随 `x/net` 升级联动更新 |
| `golang.org/x/image` | 间接依赖 | `v0.46.0` | `v0.46.0` | 仅测试编译链 | 无已知 CVE；未发现停更或仿冒风险 |
| `github.com/go-text/typesetting-utils` | 校验锁定（`go.sum`） | `v0.0.0-20260419141703-4ffe8874dabc` | `v0.0.0-20260419141703-4ffe8874dabc` | 间接模块图 | 无已知 CVE；`go-text` 官方配套仓 |

> **说明**：`go list -m all` 还会列出 `github.com/egoist/mygo` 自身模块图中的若干未选中传递模块，但经 `go list -deps ./cmd/stereo-kit` 与 `govulncheck` 实测确认，实际参与主程序编译与扫描的仅上述外部模块及 `go1.27.5` 标准库。

### 1.2 审核范围

- **Go 源码与资源**：`cmd/stereo-kit/` 与 `internal/` 全部 12 个包源码及对应单元测试 / 无头界面测试、[app.manifest](../cmd/stereo-kit/app.manifest)、[gen_syso.go](../cmd/stereo-kit/gen_syso.go)
- **构建、依赖与忽略配置**：[go.mod](../go.mod)、[go.sum](../go.sum)、[.gitignore](../.gitignore)、[.github/workflows/release.yml](../.github/workflows/release.yml)
- **内嵌资源、测试样本与本地构建物**：`internal/browser/embed/`、`internal/browser/embed_overrides/`、[banana_sample_real.xml](../internal/voicemeeter/testdata/banana_sample_real.xml)、原 `docs/preview/ui-preview.html`（已清理移除），以及本地工作区中被 `.gitignore` 忽略的 `dist/` 预打包归档

---

## 2. 问题汇总表

| 编号 | 类别 | 严重级别 | 位置 | 最终状态 |
| :--- | :--- | :--- | :--- | :--- |
| `DEP-01` | 依赖 | High（模块级存在，符号未触达） | [go.mod](../go.mod#L14)（`golang.org/x/net`） | **已修复**（`v0.59.0` → `v0.64.0`） |
| `DEP-02` | 依赖 | Low | [go.mod](../go.mod#L6)（`github.com/egoist/mygo`） | **已确认维持现状** |
| `CODE-01` | 代码 | High | 12 处系统 DLL 加载 + [remote.go](../internal/voicemeeter/remote.go#L81-L84) | **已修复** |
| `CODE-02` | 代码 | High | [broker.go](../internal/driver/broker.go#L37-L263)、[elevate.go](../internal/app/elevate.go#L62-L107) | **已修复** |
| `CODE-03` | 代码 | Medium | [elevate.go](../cmd/stereo-kit/elevate.go#L117-L131) | **已修复** |
| `CODE-04` | 代码 | Medium | [template.go](../internal/browser/template.go#L119-L311)、[archive.go](../internal/browser/archive.go#L98-L300)、[clone.go](../internal/browser/clone.go#L276-L694)、[coordinator.go](../internal/app/coordinator.go#L2346-L2352) | **已修复** |
| `CODE-05` | 代码 | Medium | [xml.go](../internal/voicemeeter/xml.go#L301-L313)、[remote.go](../internal/voicemeeter/remote.go#L176-L184)、[builder.go](../internal/voicemeeter/builder.go#L268-L285) | **已修复** |
| `CODE-06` | 代码 | Medium | [zip.go](../internal/filesafety/zip.go#L25-L163) | **已修复** |
| `CI-01` | 代码 | Medium | [release.yml](../.github/workflows/release.yml) | **已修复**（含 `govulncheck` 门禁） |
| `CODE-07` | 代码 | Low | [winget.go](../internal/driver/winget.go#L96-L111) | **已修复** |
| `CODE-08` | 代码 | Low | [launchpad.go](../internal/review/launchpad.go#L221-L240) | **已修复** |
| `CODE-09` | 代码 | Low | [catalog.go](../internal/driver/catalog.go#L73-L76)、[verify.go](../internal/driver/verify.go#L177) | **已确认维持现状** |
| `CODE-10` | 代码 | Low | 原 `docs/preview/ui-preview.html#L4376`（离线原型，已移除） | **已清理（原文件已移除）** |
| `SEC-01` | 密钥 | Low | [.gitignore](../.gitignore#L8-L14) | **已修复** |
| `SEC-02` | 密钥 | Medium | 本地忽略产物 `dist/*-template*.zip`（`chrome4`、`edge`、`whale`） | **已确认由开发者本地清理** |

---

## 3. 已修复项明细与改动说明

### 3.1 `DEP-01` · 升级 `golang.org/x/net` 消除 9 个模块级公告
- **位置**：[go.mod](../go.mod#L7-L15)、[go.sum](../go.sum#L11-L16)
- **风险与利用条件**：`govulncheck` 检测到 `golang.org/x/net@v0.59.0` 存在 9 条 `GO-2026-*` 公告（`GO-2026-6603`、`GO-2026-6610`、`GO-2026-6611`、`GO-2026-6612`、`GO-2026-6617`、`GO-2026-6860`、`GO-2026-6866`、`GO-2026-7051`、`GO-2026-7052`，覆盖 `http2`、`html`、`idna`、`httputil`）。本项目仅经 `mygo` 间接调用 `golang.org/x/net/publicsuffix`，符号与包路径均未命中；但为消除供应链告警与潜在误触风险，需升级至修复版本。
- **修复内容**：执行 `go get golang.org/x/net@v0.64.0 && go mod tidy`，将 `golang.org/x/net` 升至 `v0.64.0`（同步升级 `golang.org/x/sys` `v0.48.0` → `v0.50.0`、`golang.org/x/text` `v0.43.0` → `v0.44.0`）。

### 3.2 `CODE-01` · 修复 Windows 系统 DLL 搜索路径劫持（High）
- **位置**：
  - [peversion.go](../internal/filesafety/peversion.go#L14-L15)（`version.dll`、`kernel32.dll`）
  - [atomic.go](../internal/filesafety/atomic.go#L16)（`kernel32.dll`）
  - [detect.go](../internal/driver/detect.go#L22)（`setupapi.dll`）
  - [com.go](../internal/audio/com.go#L44-L45)（`ole32.dll`、`kernel32.dll`）
  - [app_routing.go](../internal/audio/app_routing.go#L450)（`combase.dll`）
  - [worker.go](../internal/comthread/worker.go#L24)、[worker_test.go](../internal/comthread/worker_test.go#L13)（`ole32.dll`、`kernel32.dll`）
  - [launchpad.go](../internal/review/launchpad.go#L187)（`shell32.dll`）
  - [lnk.go](../internal/shortcut/lnk.go#L46)（`ole32.dll`）
  - [startup.go](../internal/startup/startup.go#L406)（`kernel32.dll`）
  - [process.go](../internal/voicemeeter/process.go#L24)（`kernel32.dll`）
  - [elevate.go](../internal/app/elevate.go#L112)（`shell32.dll`）
  - [remote.go](../internal/voicemeeter/remote.go#L81-L84)（`VoicemeeterRemote64.dll` 绝对路径校验）
- **风险与利用条件**：`syscall.NewLazyDLL` 对非 KnownDLL 系统库（如 `version.dll`、`setupapi.dll`、`combase.dll`）会按默认搜索顺序优先加载程序所在目录（例如用户的下载目录）下的同名 DLL；若同目录存在恶意 DLL，用户启动或按需 UAC 提权时将触发任意代码执行。
- **修复内容**：上述 12 处系统库加载全部替换为 `windows.NewLazySystemDLL(...)`，强制仅从 `System32` 加载；`Remote64.ensureLoaded` 在加载第三方 `VoicemeeterRemote64.dll` 前强制校验 `filepath.IsAbs(r.dllPath)`。

### 3.3 `CODE-02` · 加固 SEC-11 提权驱动安装代理与 CLI 参数转义（High）
- **位置**：[broker.go](../internal/driver/broker.go#L37-L263)、[elevate.go](../internal/app/elevate.go#L62-L107)
- **风险与利用条件**：
  1. 原 `RunProtectedElevatedInstall` 将读取源文件后自算的 `gotSrcSHA` 传入 `PrepareLocalInstallPayload`，且 `.exe` 分支未向 `VerifyExecutableSignature` 传入 `expectedSourceSHA256`，若命令行传入空哈希或在复制前发生源文件替换（TOCTOU），提权阶段可能安装非预期的已签名可执行文件；
  2. 原实现依赖 `os.Getenv("ProgramFiles")` 定位受保护目录并直接沿用 `filepath.Base(sourceFile)` 命名暂存文件，`copyFileSync` 亦缺少常规文件类型与体积上限校验；
  3. 原 `RunElevatedDriverInstallSelf` 手工引号拼接参数，`DecodeAudioPolicyBatch` 未限制编码负载长度。
- **修复内容**：
  1. `RunProtectedElevatedInstall` 强制校验 `expectedSourceSHA256` 为 64 位合法十六进制字符串、扩展名仅限 `.zip`/`.exe`，并改用 `windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0)` 解析受保护根目录；
  2. 暂存文件名统一固定为 `payload<ext>`，并对 `.zip` 与 `.exe` 均在 `%ProgramFiles%` 受保护目录内按传入的 `expectedSourceSHA256` 重新核验；`copyFileSync` 增加 `info.Mode().IsRegular()`、`128 MiB` 体积上限与失败清理；
  3. `RunElevatedDriverInstallSelf` 增加非空参数校验并使用 `windows.EscapeArg` 构造参数；`DecodeAudioPolicyBatch` 增加 `64 KiB` 负载上限；已在 [driver_test.go](../internal/driver/driver_test.go#L150-L173) 补充对应测试。

### 3.4 `CODE-03` · SEC-11 提权恢复端点强制白名单校验（Medium）
- **位置**：[elevate.go](../cmd/stereo-kit/elevate.go#L75-L131)
- **风险与利用条件**：提权子进程仅对 `DisableEndpointIDs` 校验了 `audio.ValidateDisableIDs`，未对 `RestoreEndpointIDs` 做白名单拦截，普通权限进程若伪造提权参数传入任意设备 ID，可启用非 Banana 不可达虚拟端点。
- **修复内容**：提取共享枚举逻辑 `loadAllEndpoints()`，对 `batch.RestoreEndpointIDs` 同样强制执行 `audio.ValidateDisableIDs` 校验，拦截时返回 `app.ElevatedExitWhitelistBlocked`（退出码 `4`）。

### 3.5 `CODE-04` · 修复浏览器模板路径穿越、符号链接跟随与保留名边界（Medium）
- **位置**：[template.go](../internal/browser/template.go#L119-L311)、[archive.go](../internal/browser/archive.go#L98-L300)、[clone.go](../internal/browser/clone.go#L276-L694)、[coordinator.go](../internal/app/coordinator.go#L2346-L2352)
- **风险与利用条件**：
  1. 导入含恶意 `template.meta.json` 的 ZIP 时，落盘元信息曾保留未经清洗的 `meta.BrowserID`（如 `../../escape`），后续拼接母版路径或打包导出时存在目录穿越风险；
  2. `placeImportedTemplate` 在 100 个冲突后缀耗尽后仍会覆写 `-99`；`writeDirToZip` 与 `copyDirRecursive` 未显式过滤符号链接及非常规文件；
  3. `validateCloneDirName` 与 `sanitizeFolderTitle` 对 `CON .01`（扩展名前带尾随空格）与 `CONIN$`/`CONOUT$` 拦截不完整。
- **修复内容**：
  1. 抽象导出 `ResolveTemplateDir`，由 `DeleteTemplate`、`InitMasterTemplate`、`resolveTemplateUserData` 及 `Coordinator.OpenExistingMasterWindow` 统一校验两级路径必须严格位于 `templatesRoot` 内；
  2. `placeImportedTemplate` 先固化清洗 `meta.BrowserID = sanitizeSlug(meta.BrowserID)` 再寻址与落盘，且 100 次冲突耗尽时失败返回；`ExportBundleZip` 校验并去重目录前缀；
  3. `writeDirToZip` 与 `copyDirRecursive` 跳过符号链接与非常规文件；`validateCloneDirName` / `sanitizeFolderTitle` 拦截 `0x7f`、去尾随空格后的设备名与 `CONIN$`/`CONOUT$`；已在 [browser_test.go](../internal/browser/browser_test.go#L1848-L1902) 新增回归测试。

### 3.6 `CODE-05` · 修复 VBAN 重复属性绕过、XML 控制字符与脚本注入边界（Medium）
- **位置**：[xml.go](../internal/voicemeeter/xml.go#L301-L313)、[remote.go](../internal/voicemeeter/remote.go#L176-L184)、[builder.go](../internal/voicemeeter/builder.go#L268-L285)
- **风险与利用条件**：外部 XML 在同标签下构造 `<VBANStreamOut status='1' status='0' .../>` 时，后值 `0` 会覆盖前值 `1` 从而绕过 SEC-03 VBAN 风险弹窗；`SetStringW` 的 `VBVMR_SetParametersW` 脚本回退分支未拦截 `"` / `\r` / `\n` / `\x00`；`escapeXMLAttr` 未过滤 XML 1.0 非法控制字符。
- **修复内容**：`scanTags` 对 `status` 属性禁止空值或 `"0"` 覆盖已识别的非零状态；`SetStringW` 脚本回退前拒绝含 `"\r\n\x00` 的路径；`escapeXMLAttr` 剥离 XML 1.0 非法控制字符；已在 [voicemeeter_test.go](../internal/voicemeeter/voicemeeter_test.go#L149-L161) 新增回归测试。

### 3.7 `CODE-06` · 加固安全 ZIP 解压的保留设备名与并发创建边界（Medium）
- **位置**：[zip.go](../internal/filesafety/zip.go#L25-L163)
- **风险与利用条件**：补充 Windows `CONIN$`/`CONOUT$`、`0x7f` 字符及扩展名前带尾随空格的保留名（如 `CON .txt`）；原 `os.Stat` + `os.MkdirAll(destDir)` 在极端并发下存在失败分支 `os.RemoveAll(destDir)` 误清理已有目录的理论风险。
- **修复内容**：扩展 `winReservedNames` 与 `validatePathSegment` 校验规则；`ExtractZipSafe` 改用 `os.Lstat` 预检并以 `os.MkdirAll(filepath.Dir(destDir))` + 原子 `os.Mkdir(destDir)` 创建目标根目录；已在 [filesafety_test.go](../internal/filesafety/filesafety_test.go#L126-L198) 补充测试。

### 3.8 `CI-01` · 收紧 GitHub Actions 最小权限并接入 `govulncheck` 门禁（Medium）
- **位置**：[release.yml](../.github/workflows/release.yml)
- **风险与利用条件**：原单作业流程在顶层声明 `permissions: contents: write`，且 `actions/checkout` 未显式设置 `persist-credentials: false`，致使仅做构建与测试的上下文也持有写仓权限与持久化 Git 凭据，且流水线缺少自动化依赖漏洞拦截。
- **修复内容**：
  1. 顶层默认权限收紧为 `contents: read`，`actions/checkout@11bd71901bbe5b1630ceea73d27597364c9af683`（`v4.2.2`）显式配置 `persist-credentials: false`；
  2. 在 `build` 作业的 `go vet` 之后增加 `Vulnerability check (govulncheck)` 步骤，运行 `go run golang.org/x/vuln/cmd/govulncheck@v1.10.0 ./...`；
  3. 拆出独立 `release` 作业（`needs: build`、`if: needs.build.outputs.publish == 'true'`），仅在该作业授予 `permissions: { contents: write }`，不执行代码检出，通过固定 Commit SHA 的 `actions/download-artifact@d3f86a106a0bac45b974a628896c90dbdf5c8093`（`v4.3.0`）获取产物，并改用 `gh api` 校验远端 tag（支持最多 5 层附注 tag 解引用）后通过 `--repo` 发布。

### 3.9 `CODE-07`、`CODE-08` 与 `SEC-01` · 纵深防御与忽略规则补全（Low）
- `CODE-07`（[winget.go](../internal/driver/winget.go#L96-L111)）：`resolveWinGetExe` 优先解析 `windows.KnownFolderPath(windows.FOLDERID_LocalAppData, 0)` 下的官方 `Microsoft\WindowsApps\winget.exe`，再回退 `exec.LookPath`。
- `CODE-08`（[launchpad.go](../internal/review/launchpad.go#L221-L240)）：`OpenFolder` 拦截空路径及 `/`、`-` 开关前缀，并通过 `os.Stat` 验证目标确为目录后再拉起 `explorer.exe`；已在 [launchpad_test.go](../internal/review/launchpad_test.go#L65-L75) 补充测试。
- `SEC-01`（[.gitignore](../.gitignore#L8-L14)）：补充 `.env`、`.env.*`、`!.env.example`、`*.pem`、`*.key`、`*.pfx`、`*.p12`。另经全库正则检索，源码、测试、配置与文档中均未发现任何硬编码真实密钥、令牌、口令或私钥。

### 3.10 正式发布产物重编
- 已使用正式发布命令重新构建并覆盖 `dist/StereoKit.exe`（注：`dist/` 已被 `.gitignore` 忽略，本地保留作验收产物）：
  - 构建参数：`go build -trimpath -tags mygo_noinspector -ldflags "-s -w -H=windowsgui -X github.com/egoist/mygo.production=1" -o dist/StereoKit.exe ./cmd/stereo-kit`
  - 产物体积：**`16,000,512` 字节**（约 `15.26 MiB`，符合 `< 20 MB` 要求）
  - `SHA-256`：`4a45acb39da801be260123c78c3aa5e48739deef8c8f56e74a159ef9d7dc68f8`

---

## 4. 开发者已确认的取舍项

| 编号 | 事项 | 开发者决定与依据 |
| :--- | :--- | :--- |
| `SEC-02` | 本地 `dist/chrome-stereo-template4.zip`、`edge-stereo-template.zip`、`whale-stereo-template.zip` 的 `Secure Preferences` 中含有本机路径（`C:\Users\<user>\...`）与 `enterprise_signin.policy_recovery_token` | **本地清理，无需改动脱敏逻辑**：开发者确认上述本地忽略文件从未对外泄露，将自行直接删除，不修改现有 `trim.go` 脱敏范围。 |
| `CODE-09` | 驱动官方证书固定指纹校验（[catalog.go](../internal/driver/catalog.go#L73-L76)、[verify.go](../internal/driver/verify.go#L177)）当前采用叶子证书 SHA-1 指纹 | **暂维持现状**：当前已叠加操作系统 `WinVerifyTrustEx` 完整证书链验签、整链吊销检查及官网安装包固定 SHA-256 校验，短期风险可控，后续按需演进至 SHA-256 证书指纹。 |
| `DEP-02` | `github.com/egoist/mygo` 当前锁定 `v1.0.0-beta.9`（上游最新为 `v1.0.0-beta.12`，均无已知漏洞） | **暂维持现状**：保持 `v1.0.0-beta.9` 确保 `v1.0.0` 发布窗口渲染与布局稳定，后续独立安排升级回归。 |

---

## 5. 验证记录与产物指纹

所有修复及 CI 调整完成后，在 `stereo-kit` 根目录实测以下检查：

| 检查项 | 执行命令 / 方法 | 实测结果 |
| :--- | :--- | :--- |
| 系统 DLL 搜索检查 | `rg -n "syscall\.NewLazyDLL" cmd internal` | 仅剩已增加 `filepath.IsAbs` 校验的 `internal/voicemeeter/remote.go:84` |
| 依赖漏洞扫描（本地） | `govulncheck -show verbose ./...` | `No vulnerabilities found.`（覆盖 7 个模块与 `go1.27.5` 标准库） |
| 依赖漏洞扫描（与 CI 同命令） | `go run golang.org/x/vuln/cmd/govulncheck@v1.10.0 ./...` | `No vulnerabilities found.` |
| Go 静态检查 | `go vet ./...` 与 `go vet -tags mygo_noinspector ./...` | 均通过（退出码 `0`） |
| 全量测试与无头 UI 测试 | `go test -count=1 ./...` | 全部 11 个含测试包 PASS（`app`、`audio`、`browser`、`comthread`、`driver`、`filesafety`、`review`、`shortcut`、`startup`、`ui`、`voicemeeter`；`cmd/stereo-kit` 无测试文件） |
| CI PowerShell 脚本块语法检查 | 对 `release.yml` 全部 7 个 `run:` 块运行 `System.Management.Automation.Language.Parser::ParseInput` | 7/7 块全部解析通过（注：本机未安装 `PyYAML`，YAML 结构通过全文逐行审查确认） |
| 发布二进制构建与校验 | `go build -trimpath -tags mygo_noinspector ... -o dist/StereoKit.exe ./cmd/stereo-kit` | 成功；体积 `16,000,512` 字节；`SHA-256` 为 `4a45acb39da801be260123c78c3aa5e48739deef8c8f56e74a159ef9d7dc68f8` |

---

## 6. 剩余风险与后续建议

1. **已清理的离线原型（`CODE-10`）**：原 `docs/preview/ui-preview.html` 仅作早期视觉参考且不编入二进制；审计指出的 `innerHTML` 拼接本地模拟列表项问题已随该中间文件在文档整理阶段一并清理移除（若未来衍生任何 Web 页面，仍需统一使用 `textContent`）。
2. **清理本地遗留归档**：按你的计划删除本地 `dist/*-template*.zip` 旧模板包；若仍需发布 `7z` 归档，请用重编后的 `dist/StereoKit.exe` 重新打包替换现有 `dist/StereoKit-0.1.7z`。
3. **首轮 CI 发布验证**：[release.yml](../.github/workflows/release.yml) 已按最小权限拆分为 `build` 与 `release` 两阶段，建议首次在 GitHub 触发发布时先以 `workflow_dispatch`（`publish_release: false` 验证构建与 `govulncheck`，再以测试预发布版本验证 `release` 作业中 `gh api` 的权限表现）。
4. **Windows 运行环境固有边界（同 SEC-09）**：未配置代码签名证书时 Windows SmartScreen 与杀毒软件仍可能提示未知发布者；应用级音频路由与端点隐藏依赖 `IPolicyConfig` 及 WinRT `IAudioPolicyConfigFactory` 非公开稳定接口，若未来 Windows 更新导致接口变更，将按既有设计触发 Fail-Closed 并降级至手工对照表。
