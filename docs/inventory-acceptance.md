# Skill Stats 第一期验收报告

Windows x64 本地开发构建通过。技能库随 0.7.0 引入。下图使用合成数据，仓库、账户、路径和历史均为示例。

![技能库浅色模式，选中的套件入口引用了其他来源的成员](inventory.png)

[深色界面](inventory-dark.png) · [副本对照](inventory-compare.png) · [使用说明](../README.md#技能库)

## 自查路径

1. 打开程序，默认进入「使用排行」。切换到「技能库」，查看现有技能、物理副本、Agent 入口和历史技能名四项计数。无历史也可以预览。
2. 在设置中逐行填写项目或维护仓库根目录，刷新后按 Agent、项目、管理工具或「仅异常」筛选。选中条目，先看维护位置、更新工具和判断依据，再核对仓库内路径、别名和实际入口。
3. 从排行打开存在多个候选的技能，手动选一份。点击「对比副本」，左侧为基准，右侧可切换。核对新增、缺失和变更的文件，再并排查看两份正文。
4. 对外分享时使用「复制脱敏来源」或 CLI JSON。界面路径、预览内容和普通技能名仍可能透露隐私。

## 验收证据

| 场景 | 本地结果 | 主要用例 |
| --- | --- | --- |
| 无日志、损坏配置、目录缺失 | 能从磁盘发现并按 ID 预览。一个项目的锁损坏时保留其他项目结果，显示诊断 | `inventory_scope_test.go`、`tests/inventory.test.cjs` |
| 共享安装与独立副本 | Windows 真实 Junction 将两个 Agent 指向一个技能，得到 1 份内容、2 个入口且无重复警告。加入字节相同的共享目录副本后得到 2 份内容、3 个入口 | `TestInventoryJunctionsAndHistory` |
| 来源、管理器与作用范围 | SSH 和 HTTPS 可归一，主机、非默认端口、子组、仓库内路径保留区别。不同项目独立锁版本不报警。同一写入位置的冲突记录并列 | `inventory_sources_test.go`、`TestInventoryScope`、Node 集成测试 |
| 维护仓库与安装依赖共存 | 所选仓库的 `.agents/skills/` 可定位维护目录。项目锁中的依赖保留原管理器，Junction 不继承外层仓库。仓库与路径同时吻合时才提示匹配的本地维护位置 | `TestInventorySelectedSourceAlongsideDependencies`、`TestInventoryRepositoryAndPlugins` |
| 套件迁移 | `demo-use-team` 仍指向 `../demo-task/SKILL.md` 时，依次验证旧来源、来源不明、目标缺失。恢复同源原名后告警消失。同仓库不同套件路径也会提示 | `TestSuiteTransitions`、`TestInventoryRepositoryAndPlugins` |
| 本地差异与基线 | 配套文件单独变更可检出。未知算法、范围不一致、待拉取、缺文件或无法排除改名影响时显示未核验 | `inventory_diff_test.go`、`inventory_sources_test.go` |
| 只读与隐私 | 扫描和对比前后的样例目录、链接目标和文件摘要一致。断链、链接环、越界均不能预览。CLI 和错误输出检查了私有地址、凭据、路径及正文泄漏 | `inventory_test.go`、`inventory_scope_test.go`、`tests/inventory.test.cjs` |
| 排行、历史与跳转 | 保留同轮去重。路径明确时关联对应副本，只有名称且候选不唯一时提示归属不确定，不重复计数。会话跳转验证到宿主调用 | `tests/ranking.test.mjs`、`tests/ui.cjs`、`tests/inventory.test.cjs` |
| 页面与插件 | 浅色、深色、筛选、取消、空状态、错误提示、预览和对比通过。用模拟 Desk 桥接真实 Go worker，无外部页面请求。Wails 隔离用户目录也完成了打开技能库、对比及预览操作 | `tests/ui-inventory.cjs`、本地桌面冒烟测试 |

## 实现与取舍

- **发现与归属**　`inventory*.go` 将来源证据、物理安装、Agent 入口和诊断分开。先枚举，再读出各记录的归属，最后关联 Tracker 已有的去重历史。仅用本地 Git origin 作线索，不执行 Git、钩子或技能命令。单独指定维护仓库时，直接目录可能包含未跟踪文件，仍需确认是否已提交。
- **桌面与插件**　`tracker.go`、`config.go` 接入扫描状态与本产品目录设置。`web/` 沿用已有页面和主题。Wails 与 `plugin.json`、`backend.cjs`、`worker.go` 共用 `Inventory`、`CancelInventory`、`InventoryPreview`、`InventoryDiff`。预览和对比只接受最近一次完成扫描的实例 ID。取消不会覆盖已完成的结果。
- **终端与构建**　`cli.cjs`、`runtime/terminal.cjs` 以字段白名单生成 `schemaVersion: 1` 的 JSON。项目、来源和副本使用散列标识，普通技能名可见。Windows 工作流按 `plugin` 标签构建 worker，桌面更新代码和相关测试单独编译，避免新增扫描模块后遗漏源文件。
- **性能与后续扩展**　为使「仅异常」和 `--issues` 首次就能发现基线变化，扫描时检查正文引用和有可比证据的目录摘要。两份副本逐文件对比按需执行。后续可按规范化来源、路径和 ref 聚合远程查询，独立返回核验时间与结果。管理器写入、备份和恢复流程不在本版中。

### 参考项目

| 资料 | 本期采用的做法 |
| --- | --- |
| [Skillshare 状态与差异](https://github.com/runkids/skillshare/blob/main/skills/skillshare/references/status.md) | 将清单、异常诊断与文件差异分开，区分入口和真实副本 |
| [Skill Deck](https://github.com/Hccake/skill-deck) | 集中浏览全局与项目技能，保留来源未知的本地条目 |
| Magpie 的[别名](https://github.com/yetone/magpie/blob/main/internal/library/skill_beside.go)、[技能记录](https://github.com/yetone/magpie/blob/main/internal/library/skills.go)和[目录摘要](https://github.com/yetone/magpie/blob/main/internal/library/skillcheck.go) | 根据管理记录区分原名、安装名、待拉取和缺失。单独识别该工具的哈希范围 |
| Skills CLI 的[命令文档](https://github.com/vercel-labs/skills/blob/main/docs/commands.md)和[摘要实现](https://github.com/vercel-labs/skills/blob/main/src/skills/hash.ts) | 区分项目锁和全局锁，只用支持的 v2 整目录基线做对应比较 |

## 复验命令

需要 Windows x64、PowerShell 7、Go 1.26.1 或更高版本、Node.js 24 和 WebView2。UI 脚本使用本机可用的 Electron、Playwright 与 Chromium，不需要修改项目依赖或锁文件。以下为从仓库根目录复验的等效命令，开发产物也可以输出到 `dist/`。

```powershell
go vet -mod=readonly ./...
go vet -mod=readonly -tags plugin ./...
go test -mod=readonly ./...
go test -mod=readonly -tags plugin ./...
go run github.com/akavel/rsrc@v0.10.2 -arch amd64 -ico assets/icon.ico -o icon_windows_amd64.syso
go build -mod=readonly -trimpath -tags production -ldflags="-s -w -H windowsgui" -o skill-stats.exe .
go build -mod=readonly -tags plugin -trimpath -ldflags="-s -w" -o stats-worker.exe .
node --test tests/ranking.test.mjs tests/preview-backend.test.cjs tests/inventory.test.cjs
electron tests/ui.cjs
node tests/ui-inventory.cjs --worker
makensis /V2 installer.nsi
python -m zipfile -c skill-stats-plugin.zip plugin.json backend.cjs stats-worker.exe web runtime cli.cjs skill-stats.cmd
```

两种 Go 模式的测试和静态检查均通过。Node 测试覆盖排行、剪贴板与技能库。界面回归、桌面程序、worker、NSIS 安装包和插件压缩包本地验证通过。解压后比对 worker 摘要，并在隔离用户目录运行 `--version --json`、`--help` 和 `inventory --project . --issues --json`。若需按合成样例重建截图，运行 `node tests/ui-inventory.cjs --screenshots`。

## 边界和未验证项

- 扫描仅访问已知位置和所选范围，目录发现预算为 20,000 项，扫描超时 45 秒，对比超时 15 秒。每份来源文件限 8 MiB、10,000 条记录。单个目录摘要限 2,048 项、32 MiB、32 层。遇到不支持的链接、超限或读取不完整时不给出一致性结论。
- 正文支持 Markdown 预览与源码切换，最多读取前 256 KiB。检查最多 128 个不同的行内相对链接，目标为 `SKILL.md`。复杂 Markdown、引用式链接和动态拼接路径可能漏检。无远程版本或跨设备状态推断。
- 权限不足采用页面模拟，未修改本机 ACL。网络检查覆盖浏览器请求拦截和本地扫描代码审查，未做系统级抓包。没有使用真实技能库进行迁移。
- 本轮未在现用 Harness Desk 中安装插件，未在本机运行会安装或卸载程序的 CI 步骤。已验证本地会话程序版本读取，双应用实际跳转、安装与卸载仍需在隔离 Windows 环境运行 [CI 工作流](../.github/workflows/ci.yml)。
