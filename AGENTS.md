# AGENTS.md

## 隐私与脱敏要求

- 本仓库为公开开源项目。**禁止**在源码、UI 占位符、默认配置、注释、测试样例、文档或提交信息中写入任何真实公司域名、内部地址、仓库/集群/账号 ID、真实用户名、Token 或本机路径（如 `C:\Users\<真实用户名>`）。
- 占位符统一使用通用示例：`https://vault.example.com`、`https://gitlab.example.com`、`your-username`。
- 用户的凭据与个人配置只存放在其本机配置目录，永不入库、永不回显原始 Token 或密码。
- 提交前运行脱敏扫描（通用规则 + 私有词表；词表放在 `~/.config/hmck/privacy-denylist.txt`，**不要入库**）：

  ```powershell
  node ..\harness-core\v2\privacy-scan.cjs .                      # 全部已跟踪文件
  node ..\harness-core\v2\privacy-scan.cjs . --diff origin/main   # 仅本次新增行
  ```

- 测试里需要的假凭据，请写入仓库根目录 `.privacy-allow`（`text:<片段>`），不要放宽扫描规则。

## 安全体检规则

- IOC 与高危规则只描述特征（域名模式、关键字、文件名），不得内置任何真实样本载荷。
- 区分“可执行脚本中的危险调用”与“Markdown 文档中的安装示例”，后者降级为提示。

## 插件契约（HD v2）

- 前端 `window.desk.invoke('x')` 调用的每个方法，必须同时出现在 `v2/plugin.json` 的 `methods`，并在后端有真实实现（Rust 服务 `native/src/rpc.rs` 按 `"x" =>` 分发）。三者不一致会被 `preflight` 拦截。
- 插件 GUI 运行在无 `allow-forms` 的 iframe 沙箱中：**禁止** `<form>` / `type="submit"`，统一用 `type="button"` + `onClick`。
- 发版前先跑静态预检：`node ..\harness-core\v2\preflight.cjs --root ..`。
