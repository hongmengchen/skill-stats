# Skill Stats

在 Windows 桌面查看 Codex 和 Claude Code 的 Skill 使用排行。选择一个 Skill，就能看到上次使用时间、各 Agent 的使用次数，以及它在哪个项目、什么时候被触发。

[下载 Windows x64 版](https://github.com/hongmengchen/skill-stats/releases/latest/download/skill-stats.exe) · [版本与 SHA256 校验文件](https://github.com/hongmengchen/skill-stats/releases/latest) · [MIT 许可](LICENSE)

![Skill Stats 桌面界面，展示合成数据](docs/preview.png)

## 开始使用

[下载安装包](https://github.com/hongmengchen/skill-stats/releases/download/v0.3.0/Skill-Stats-Setup-0.3.0.exe)，也可直接运行便携版 `skill-stats.exe`。在 [Harness Desk](https://github.com/hongmengchen/harness-desk) 中可直接打开内置插件。系统需要 [Microsoft Edge WebView2 Runtime](https://developer.microsoft.com/microsoft-edge/webview2/)。如果没有安装，请选择 Evergreen Runtime。

应用启动时读取本地 JSONL 日志。默认展示近 30 个自然日，包含今天。可以切换 Agent、选择日期范围，或输入关键词查找 Skill。日期按本机时区计算，起止日期都包含在内。搜索只筛选排行，顶部数字汇总所选 Agent 和日期范围内的全部记录。

点击 **刷新** 重新扫描。应用在内存中复用大小和修改时间都没有变化的文件，重新打开时会全量读取。

| Agent | 默认配置根目录 | 读取的子目录 | 环境变量 |
| --- | --- | --- | --- |
| Codex | `~/.codex` | `sessions`、`archived_sessions` | `CODEX_HOME` |
| Claude Code | `~/.claude` | `projects` | `CLAUDE_CONFIG_DIR` |

使用其他位置时，在 **设置** 里填写配置根目录的绝对路径，例如 `D:\Agents\.codex`。留空时先查环境变量，再使用默认目录。只有一个 Agent 时，另一侧缺少目录的提示不影响统计。

## 应用内更新

从 v0.1.1 开始，在 **设置 → 应用更新** 查看当前版本，点击 **检查更新**。有新正式版时，点击 **下载并重启**。使用 v0.1.0 的用户需要先手动下载一次新版。

更新程序从本仓库的 GitHub Releases 下载 Windows x64 程序，核对文件大小和 GitHub 提供的 SHA256 后原位替换。请把程序放在有写权限的目录中。更新后旧文件会保留在旁边，例如 `skill-stats.exe.v0.1.1.bak`。确认新版可用后可删除备份。如果需要恢复，请退出应用，将新版移到别处，再把备份改回原文件名。

## 一次使用怎么算

**同一轮里，同名 Skill 只计一次，保留最早的触发时间。** 例如你指定了 review，随后 Codex 又两次读取它的说明，本轮仍计 1 次。如果同轮又使用了 test，两个 Skill 分别计 1 次。相同名称跨 Agent 汇总，带命名空间的名称按原名保留。

- Codex 使用轮次 ID，识别用户消息中的结构化 Skill 注入，以及常见文件读取命令中的 `skills/<name>/SKILL.md`。支持 PowerShell、常见 Unix 命令和部分嵌套 exec 调用。
- Claude Code 以真实用户消息划分轮次，识别 Skill 工具调用、归属字段及带命令标记的斜杠命令。工具返回和内部提示不开始新一轮。
- 归档或复制的会话优先按相同的轮次、调用和消息标识去重。活跃天数按出现使用记录的本地日期去重。

这些数字反映日志里可识别的使用迹象。未保留的记录、动态拼接的命令、缺少轮次或归属信息的日志可能造成漏计。人工查阅 Skill 文件、读取失败的命令、带相同标记的普通斜杠命令也可能计入。超过 64 MiB 的单行和损坏的 JSON 会跳过，界面显示异常数量。

## 隐私

应用在本机解析会话，不上传日志，不安装 Agent 钩子。只有手动检查或下载更新时会访问 GitHub。自定义目录保存在 `~/.config/hmck/skill-stats/settings.json`，与插件共享。请先启动新版独立应用导入旧版 WebView 目录，已有新设置优先。插件包包含同一套 web 页面与 Go 统计进程，通过标准输入输出传输 JSON。统计结果保留在进程内存中，界面只展示 Skill 名称、项目目录名、Agent、时间和触发方式。截图使用合成数据。

## 本地构建

需要 Go 1.26.1 或更高版本和 WebView2。前端资源直接嵌入 Go 程序。

```powershell
go test ./...
go vet ./...
go build -trimpath -tags production -ldflags="-s -w -H windowsgui" -o skill-stats.exe .
.\skill-stats.exe
```

首版提供 Windows x64 可执行文件。使用 [Wails](https://wails.io/) 构建桌面窗口。

发布新版本时，将 `update.go` 中的 `appVersion` 更新为对应的 `v主版本.次版本.修订号`，按上面的命令构建，在同名 GitHub 正式版中上传 `skill-stats.exe` 和 `checksums.txt` 并标为 Latest。

## 参考项目

[Skilled](https://github.com/av/skilled) 的跨 Agent 排行、[skill-trace](https://github.com/Gamehu/skill-trace) 的逐次记录、[Skill Tracker](https://github.com/CcZzJiooo/skill-tracker) 的本地扫描与去重设计启发了这个项目。
