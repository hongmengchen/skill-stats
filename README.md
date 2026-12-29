<p align="center">
  <img src="assets/icon.svg" width="88" height="88" alt="Skill Stats Logo">
</p>

<h1 align="center">Skill Stats</h1>

<p align="center">查看 Codex、Claude Code 与 Antigravity 的技能排行、使用趋势、会话标题和本机技能文件。</p>

<p align="center">
  <a href="https://github.com/hongmengchen/skill-stats/releases/latest"><img alt="Latest release" src="https://img.shields.io/github/v/release/hongmengchen/skill-stats?color=2462b6&amp;label=release"></a>
  <a href="https://github.com/hongmengchen/skill-stats/actions/workflows/ci.yml"><img alt="Windows CI" src="https://github.com/hongmengchen/skill-stats/actions/workflows/ci.yml/badge.svg?branch=main"></a>
  <a href="LICENSE"><img alt="MIT License" src="https://img.shields.io/badge/license-MIT-2462b6"></a>
</p>

<p align="center">
  <a href="https://github.com/hongmengchen/skill-stats/releases/latest"><strong>下载 Windows x64 安装包</strong></a> · <a href="https://github.com/hongmengchen/skill-stats/releases/latest/download/skill-stats.exe">便携版</a> · <a href="https://github.com/hongmengchen/skill-stats/issues/new/choose">反馈问题</a> · <a href="CONTRIBUTING.md">参与贡献</a>
</p>

![Skill Stats 使用排行与会话记录](docs/screenshot.png)

*当前界面截图，展示隔离的示例数据。* · [品牌资产](docs/brand/README.md)

## 终端和脚本

下载 [Windows x64 插件包](https://github.com/hongmengchen/skill-stats/releases/latest/download/skill-stats-plugin.zip)，对照 SHA256 校验后解压。后端与 CLI 已重构为纯 Rust 单一二进制 `skill-stats.exe`，**不再需要 Node.js 运行时**。

```powershell
.\skill-stats.exe --help
.\skill-stats.exe rank --project . --json
.\skill-stats.exe inventory --json
.\skill-stats.exe inventory --project . --issues --json
.\skill-stats.exe audit --json
```

支持 `rank`、`history --skill NAME`、`preview --skill NAME`、`inventory --json [--project DIR] [--issues]`、`audit --json [--project DIR]`、`--version [--json]`。按 `--agent codex`、`claude` 或 `antigravity`、`--start` 和 `--end` 日期、`--project` 目录筛选。

普通命令不提示输入，`--json` 只向 stdout 输出结果。错误写入 stderr，退出码 `0` 表示成功、`1` 表示执行失败、`2` 表示用法错误、`130` 表示取消。当前原生 CLI 暂不支持 `tui`（返回退出码 `2`）。

## 我的技能

切换到「我的技能」，输入公开 GitHub 仓库的 `owner/repo` 或仓库链接并绑定。应用读取默认分支的一个远程快照，列出仓库中的 `SKILL.md`，可按名称、说明或路径搜索并预览正文。页面显示读取时间和可识别的快照提交；点击刷新重新读取。切换仓库时只有读取成功才替换原绑定，刷新失败时保留当前快照并提示。

本版本仅支持公开 GitHub 仓库和 `SKILL.md`，不会读取本地未提交修改、安装或执行仓库内容，也不会修改本机技能。为了安全，快照大小、文件数量和技能文件大小有限制，链接不会跟随；图片和外部链接仅以文字提示。私有仓库、Git LFS 技能文件、编辑与发布暂不支持。

## 技能库

启动后默认显示「使用排行」。切换到「技能库」即可浏览尚未使用过的技能。也可以从某个排行条目进入技能库，遇到同名候选时选择要查看的那一份。按原名、安装名或仓库搜索，结合 Agent、项目、管理工具及「仅异常」缩小范围。刷新会重新检查本地目录，取消后保留上一次完成的结果。

![技能库中的安装来源和套件诊断，使用合成数据](docs/inventory.png)

- **现有技能**按可确认的仓库和仓库内路径归类。来源不完整的副本各自保留。**物理副本**按实际技能目录计数。**Agent 入口**统计发现的路径，多个链接可共用一份内容。缺失的管理记录仍会列出。**历史技能名**按本机已加载的全部历史去重，包括已移除的技能。
- **去哪里改**优先显示所选仓库中能精确匹配来源和相对路径的目录。只有锁文件时，先向维护者核实编辑位置。**通过谁更新**列出本机管理记录，多个工具同时指向该目录时先核实更新权。声明的 Agent 与实际发现的入口分别展示。
- **预览**支持切换所选副本的 Markdown 预览与源码，外部图片以文字占位。**对比副本**以左侧为基准，列出右侧新增、缺失和内容变更的相对路径，涵盖脚本和参考文件。查看[深色界面](docs/inventory-dark.png)和[并排对比](docs/inventory-compare.png)。
- **异常**区分套件成员缺失、来源不明、引用指向另一来源、重叠副本、别名、待拉取和基线变化。只读扫描不联系远端，也不写入技能、管理器配置或安装锁。它无法判断远端是否有更新或还原历史使用时的文件版本。

在设置中填写项目根目录或个人技能仓库目录，每行一个本机绝对路径。还可以指定包含 `library.json` 的 Magpie 配置目录。默认读取 Agent 技能目录、插件缓存、`~/.agents/skills` 和 `$XDG_CONFIG_HOME/magpie/library/skills`（未设置时使用 `~/.config/magpie` 下的技能库）。项目读取 `skills/`、`.agents/skills/` 和 Agent 专用目录。项目锁为 `skills-lock.json`，全局安装记录来自 `~/.agents/.skill-lock.json` 及已配置的 `$XDG_STATE_HOME/skills/.skill-lock.json`。越界链接仅提示，确认可信后可在设置中添加对应技能仓库。

如果你在仓库的 `.agents/skills/` 维护套件，请将仓库根目录填入「个人技能仓库」。技能库会读取该仓库的 Git origin 和相对路径，优先采用项目锁中的依赖记录。链接到库外的目录不会继承这个仓库的来源。此判断没有检查文件是否已提交。

`inventory --json` 返回 `schemaVersion: 1`，包含计数、`diagnostics` 和 `items`。指定 `--project` 临时替换项目列表，全局和个人库仍可见。`--issues` 只筛选条目，总计维持扫描范围。每项提供脱敏 ID、来源标识、范围、管理器、可用状态、入口、历史归属、基线和异常码。默认不导出绝对路径、主机、原始 URL、凭据、正文和会话内容。常规技能名仍可见，疑似敏感值与不符合安全格式的名称显示为 `null`。分享本机界面或预览前请检查隐私内容。

## 安全审计

`audit --json` 静态检查已发现的技能目录。自定义 IOC 规则使用 [security-rules.json](security-rules.json) 的结构。把文件放到 Skill Stats 的本机配置目录，与 `settings.json` 同级。HD v2 使用 `~/.config/hmck/v2/skill-stats`。再次审计会重新加载规则。同 ID 的自定义条目更新对应规则，新 ID 增加规则。文件无法解析时，该轮使用内置规则并在 `guidance` 中显示原因。

审计 JSON 包含本机路径和命中片段，适合本机排查。

## 开始使用

从 [最新版本](https://github.com/hongmengchen/skill-stats/releases/latest) 下载 `Skill-Stats-Setup-*.exe`，也可直接运行便携版 `skill-stats.exe`。在 [Harness Desk](https://github.com/hongmengchen/harness-desk) 中可直接打开内置插件。系统需要 [Microsoft Edge WebView2 Runtime](https://developer.microsoft.com/microsoft-edge/webview2/)。如果没有安装，请选择 Evergreen Runtime。

应用启动时读取本地 JSONL 日志。默认展示近 30 个自然日，包含今天。可以切换 Agent、选择日期范围，或输入关键词查找 Skill。日期按本机时区计算，起止日期都包含在内。搜索只筛选排行，顶部数字汇总所选 Agent 和日期范围内的全部记录。

选中技能后，右侧按时间显示各 Agent 的使用量，悬停或用左右键查看各时间段。下方默认按会话显示名称、项目、最近使用时间和次数。切换到「逐次记录」查看每次触发的来源。直接读取 Codex 和 Antigravity 的只读索引以及 Claude Code 日志中的标题，缺失时尝试显示首条用户消息的短摘要。无需安装 Harness Sessions。

技能列表可以按使用次数或最近使用时间排序。在 Harness Desk 中启用 Harness Sessions 后，可以点击会话名称跳转。Windows 独立版同时安装 Harness Sessions 1.8.4 或更新版时，也可以打开对应会话。尚未安装兼容版本时，会话名称仍可查看。

点击「预览 SKILL.md」按需查找所选记录对应的项目、Agent、插件缓存或共享技能目录，可切换 Markdown 渲染和源码，并通过复制按钮复制源码或代码块。预览支持技能目录内的常见小型图片；为避免自动访问外部资源，外部图片以文字占位，链接仅供查看。文件最多加载 256 KiB，超过时复制已加载的部分并显示提示。优先使用最近记录中命中的安装路径，同名文件可能有多份，核对目录后再使用。TUI 按 g 筛选 Antigravity，进入历史列表后可查看文件。

点击 **刷新** 重新扫描。应用在内存中复用大小和修改时间都没有变化的文件，重新打开时会全量读取。

| Agent | 默认配置根目录 | 读取的子目录 | 环境变量 |
| --- | --- | --- | --- |
| Codex | `~/.codex` | `sessions`、`archived_sessions` | `CODEX_HOME` |
| Claude Code | `~/.claude` | `projects` | `CLAUDE_CONFIG_DIR` |
| Antigravity | `~/.gemini` | `antigravity{,-cli,-insiders}/brain` | `GEMINI_CLI_HOME` 下的 `.gemini` |

使用其他位置时，在 **设置** 里填写配置根目录的绝对路径，例如 `D:\Agents\.codex`。留空时先查环境变量，再使用默认目录。只有一个 Agent 时，另一侧缺少目录的提示不影响统计。

## 应用内更新

从 v0.1.1 开始，在 **设置 → 应用更新** 查看当前版本，点击 **检查更新**。有新正式版时，点击 **下载并重启**。使用 v0.1.0 的用户需要先手动下载一次新版。

更新程序从本仓库的 GitHub Releases 下载 Windows x64 程序，核对文件大小和 GitHub 提供的 SHA256 后原位替换。请把程序放在有写权限的目录中。更新后旧文件会保留在旁边，例如 `skill-stats.exe.v0.1.1.bak`。确认新版可用后可删除备份。如果需要恢复，请退出应用，将新版移到别处，再把备份改回原文件名。

## 一次使用怎么算

**同一轮里，同名 Skill 只计一次，保留最早的触发时间。** 例如你指定了 review，随后 Codex 又两次读取它的说明，本轮仍计 1 次。如果同轮又使用了 test，两个 Skill 分别计 1 次。相同名称跨 Agent 汇总，带命名空间的名称按原名保留。

- Codex 使用轮次 ID，识别用户消息中的结构化 Skill 注入，以及常见文件读取命令中的 `skills/<name>/SKILL.md`。支持 PowerShell、常见 Unix 命令和部分嵌套 exec 调用。
- Claude Code 以真实用户消息划分轮次，识别 Skill 工具调用、归属字段及带命令标记的斜杠命令。工具返回和内部提示不开始新一轮。
- Antigravity 按 USER_INPUT 分轮，读取本地 transcript_full.jsonl，缺少完整日志时回退至 transcript.jsonl。统计 read_file、view_file 和可识别的 run_command 读取。仅有摘要、无工具调用日志的会话无法统计。
- 归档或复制的会话优先按相同的轮次、调用和消息标识去重。活跃天数按出现使用记录的本地日期去重。

这些数字反映日志里可识别的使用迹象。未保留的记录、动态拼接的命令、缺少轮次或归属信息的日志可能造成漏计。人工查阅 Skill 文件、读取失败的命令、带相同标记的普通斜杠命令也可能计入。超过 64 MiB 的单行和损坏的 JSON 会跳过，界面显示异常数量。

## 隐私

应用在本机解析会话，不上传日志，不安装 Agent 钩子。手动检查或下载更新时会访问 GitHub。绑定公开仓库、刷新「我的技能」，或在已绑定仓库后首次打开该视图时，也会向 GitHub 读取仓库快照。

- 旧版 Wails 桌面版和 v1 插件共享 `~/.config/hmck/skill-stats/` 下的仓库绑定和自定义目录。独立应用首次启动可导入旧版 WebView 目录，已有设置优先。压缩日志和至少 128 KiB 的日志使用系统用户缓存目录下的 `hmck/skill-stats/scan-v1.sqlite`。
- 设置 `HMCK_V2_ROOT` 为本机绝对路径后，设置、仓库绑定和 `scan-v2.sqlite` 仅保存在该目录的 `skill-stats/` 下。此模式不导入旧配置，非空小日志也会建立索引。数据源仍取自设置、Agent 环境变量或默认日志目录。

索引包含路径、技能记录和会话标题（可能取自首条消息的短摘要），不保存完整会话。重新扫描时核对文件身份、大小、写入时间和变更时间。无法获取可靠变更信息时回退到内容摘要校验，缓存不可用时直接解析。打开索引时清除写入已超过 30 天的记录。设置环境变量 `HMCK_DISABLE_STATS_INDEX=1` 可禁用磁盘索引，已有缓存可在关闭应用后手动移除。命令行查询不写入索引。预览查询还会显示本机路径和技能文件内容，请谨慎分享截图和 CLI 输出。截图使用合成数据。

Agent 图标仅用于识别数据源。Codex 图标来自 OpenAI.Codex Windows 包，另两个来自 [Claude](https://claude.com/icon.png) 和 [Google Antigravity](https://antigravity.google/assets/image/antigravity-logo.png)。标识归各自权利人所有，不适用本项目的 MIT 许可。

## 本地构建

后端与 CLI 为纯 Rust（`native/`），桌面外壳为 Tauri v2（`src-tauri/`）。旧 v1 Wails Go 实现已移除。

```powershell
cargo test --locked --manifest-path native/Cargo.toml
cargo build --release --locked --manifest-path native/Cargo.toml
New-Item -ItemType Directory -Force native/dist | Out-Null
Copy-Item -Force native/target/release/skill-stats-native.exe native/dist/skill-stats.exe
pnpm install --frozen-lockfile --ignore-scripts
pnpm run build
pnpm test
# 已配置 Playwright Chromium 时可验证桌面和插件界面
pnpm run test:ui
```

CLI 和插件测试默认使用 `native/dist/skill-stats.exe`。构建到其他位置时，可用 `SKILL_STATS_WORKER` 指定本机可信的构建产物。详见[技能库验收报告](docs/inventory-acceptance.md)。

v2 使用 `v2/plugin.json` 作为包根目录的清单，把 `web/` 复制为 `ui/`，打包产物仅含 `plugin.json`、`skill-stats.exe`、`ui/` 和 `LICENSE`。发布新版本时，同步更新 `v2/plugin.json`、`native/Cargo.toml`、`native/Cargo.lock`、`src-tauri/Cargo.toml`、`src-tauri/Cargo.lock` 和 `src-tauri/tauri.conf.json` 的版本号。

### 共享主题

`web/theme.css` 由 Harness Core 的 theme 包生成，独立版和 HD 插件共用该文件。

## 参考项目

[Skilled](https://github.com/av/skilled) 的跨 Agent 排行、[skill-trace](https://github.com/Gamehu/skill-trace) 的逐次记录、[Skill Tracker](https://github.com/CcZzJiooo/skill-tracker) 的本地扫描与去重设计启发了这个项目。

## 相关项目

[Harness Desk](https://github.com/hongmengchen/harness-desk) · [Git Branch Manager](https://github.com/hongmengchen/git-branch-manager) · [Harness Sessions](https://github.com/hongmengchen/harness-sessions)

## 开源许可

本项目采用 [MIT License](LICENSE)。第三方依赖遵循各自的许可证。

发布统一使用 [Release channels](.github/workflows/release.yml)。参见 [渠道和版本规则](https://github.com/hongmengchen/harness-desk/blob/main/distribution/README.md)。
