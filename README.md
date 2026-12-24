<div align="center">
  <img src="resources/icon.png" alt="Pulse" width="88" />
  <h1>Pulse</h1>
  <p>Windows 桌面定时任务面板 · 内嵌 Lua 任务 · 毫秒级调度</p>

  <p>
    <img src="https://img.shields.io/badge/Go-1.27-00ADD8?style=flat-square&logo=go&logoColor=white" alt="Go" />
    <img src="https://img.shields.io/badge/UI-mygo%20%2F%20lobe--mygo-5B5BD6?style=flat-square" alt="mygo" />
    <img src="https://img.shields.io/badge/Platform-Windows-lightgrey?style=flat-square" alt="Platform" />
    <a href="LICENSE"><img src="https://img.shields.io/badge/License-MITNC--1.0-orange?style=flat-square" alt="License" /></a>
  </p>

  <p>
    <a href="#特性">特性</a> ·
    <a href="#快速开始">快速开始</a> ·
    <a href="#任务与脚本">任务与脚本</a> ·
    <a href="#数据目录">数据目录</a> ·
    <a href="#文档">文档</a> ·
    <a href="#从源码构建">从源码构建</a> ·
    <a href="#发版流程">发版流程</a>
  </p>
</div>

---

Pulse 是一个 Windows 桌面定时任务面板：任务由内嵌 Lua 脚本承担，脚本放在脚本库，任务目录只放 `task.json` 声明。面板进程内执行脚本，没有进程启动开销，支持 5/6 段 cron、毫秒级触发与 NTP 校时、两阶段配置生命周期（扫码登录、验证码表单）、运行历史与日志，并常驻系统托盘。

## 特性

- **毫秒级调度**：自写 5/6 段 cron 解析（按本机时区解释），调度器持有每个任务的下次触发时刻并用单个 timer 睡到最近时刻；触发前可插入 NTP 多轮采样校准，把触发偏差压到毫秒级。
- **内嵌 Lua 任务**：任务全部是 Lua 脚本，由面板进程内的 Lua 解释器直接执行；同一份脚本可被多个任务共用，克隆任务只复制声明与参数。
- **可视化调度编辑**：新建任务对话框与任务详情「调度」页签提供每分钟 / 每 N 分钟 / 每小时 / 每天 / 每周 / 每月 规则，实时显示可读描述、cron 表达式、下次触发时间与校验错误；也可切到「自定义 cron」手写 5 段或 6 段（秒级）表达式。
- **两阶段生命周期**：脚本头部加 `-- @setup` 即分为配置阶段与运行阶段，验证码、扫码登录等一次性动作只在配置阶段执行并写入加密凭据；定时运行只跑运行阶段。
- **交互式任务**：`pulse.input` 表单（含获取验证码按钮、冷却与错误文案）、`pulse.emit("qr", ...)` 扫码等待弹窗，执行中可暂停等待用户输入。
- **运行记录**：每次触发写单次日志与历史记录（`ok` / `failed` / `timeout` / `canceled`），同一任务串行执行，支持超时取消、并发上限与日志保留天数设置。
- **原生桌面体验**：mygo 原生 UI（lobe-mygo），关闭窗口收进系统托盘，可一键暂停调度。

## 快速开始

1. 从 [GitHub Releases](https://github.com/KonghuanSmart/pulse/releases) 下载最新安装包 `pulse-setup-<version>-amd64.exe` 并安装启动（或从源码构建，见下文）。
2. 面板启动后常驻系统托盘，关闭主窗口只是收进托盘；退出请用托盘菜单的「退出」。
3. 在「任务运控」页新建任务：填写任务名、可视化调度与启动参数，保存后自动生成 `task.json` 与 `app.lua` 模板并跑一次配置阶段（带 `-- @setup` 的脚本）。
4. 打开任务详情编辑 `app.lua` 脚本，手动「运行」一次或等 cron 触发，在日志与运行历史里查看结果。

## 任务与脚本

```
<数据目录>/
  scripts/
    t-3f9a1c/        脚本 id
      app.lua        入口脚本（名字固定）
  tasks/
    t-3f9a1c/        目录名就是任务 id
      task.json      任务声明与界面配置，唯一真源
    t-4b7d22/        同一脚本的克隆体，各自参数
      task.json
  logs/<task-id>/*.log
  runs.jsonl
  settings.json
  secrets
```

`task.json` 示例：

```json
{
  "id": "t-3f9a1c",
  "script": "t-3f9a1c",
  "name": "每日签到",
  "desc": "请求示例站点领取奖励",
  "cron": "0 1 0 * * *",
  "timeout_sec": 300,
  "params": [
    { "key": "token", "label": "Cookie", "type": "text", "required": true, "secret": true, "default": "" },
    { "key": "retry", "label": "重试次数", "type": "number", "default": "3" }
  ],
  "enabled": true,
  "values": { "token": "..." }
}
```

`app.lua` 头部注释（`-- @name` / `-- @desc` / `-- @cron` / `-- @timeout` / `-- @param` / `-- @setup`）可在没有 `task.json` 时导入生成声明；生成后以 `task.json` 为唯一真源，只有 `-- @setup` 始终按脚本头部注释判断。完整字段、`pulse.*` API 与示例见 [docs/lua-api.md](docs/lua-api.md) 和 [examples/lua](examples/lua)。

## 数据目录

数据目录由环境变量 `PULSE_HOME` 指定，未设置时使用 `%AppData%\pulse`。`secrets` 存放加密凭据，请勿提交或外传。

## 文档

- [docs/lua-api.md](docs/lua-api.md)：`task.json` 字段、cron 语法、`pulse.*` API 全表、`-- @setup` 两阶段生命周期与运行模型。
- [CHANGELOG.md](CHANGELOG.md)：版本更新日志，新版本更新窗口里的更新说明取自对应 `## <version>` 段落。
- [skills/pulse-script-author/SKILL.md](skills/pulse-script-author/SKILL.md)：给 AI Agent 用的 Pulse 脚本编写技能包，可整个目录复制到你的 agent skills 目录。
- [examples/lua](examples/lua)：可直接运行的 Lua 示例脚本。

## 从源码构建

需要 Go 1.27+（`mygo` 通过 `go.mod` 的 tool 依赖提供），Windows 与其他系统（如 CI 里的 `ubuntu-latest`）都能构建同一个 Windows 安装包。区别在 NSIS：Windows 上 `mygo build` 会自动下载 NSIS，其他系统要自己装好 NSIS（如 `sudo apt-get install -y nsis`）并让 `makensis` 在 `PATH` 里；找不到时只警告并跳过安装包，仍然产出 `pulse.exe`。

```sh
go tool mygo build -platform windows/amd64
```

产物在 `build/windows-amd64/`，包含 `pulse.exe` 与安装包 `pulse-setup-<version>-amd64.exe`。

提交前检查：

```sh
go build ./...
go vet ./...
go test ./internal/...
```

## 发版流程

1. 修改 `mygo.json` 的 `version`（并在 [CHANGELOG.md](CHANGELOG.md) 加上对应 `## <version>` 段落，它会成为更新窗口里的更新说明）。
2. 提交改动。
3. 打并推送 tag：

```sh
git tag v0.1.0
git push origin v0.1.0
```

4. GitHub Actions（[.github/workflows/release.yml](.github/workflows/release.yml)）自动在 `ubuntu-latest` 上构建 `windows/amd64` 安装包与更新清单，上传到同名 Release 并发布，已安装的 Pulse 随后会检查到新版本。tag 与 `mygo.json` 的 `version` 不一致时工作流会失败，不产出任何产物。

版本号带预发布标识时（如 `0.2.0-beta.1`，tag `v0.2.0-beta.1`），创建的草稿与发布的 Release 都会标记为 pre-release，已安装的正式版应用不会自动升级到它。

更新签名私钥不入库：它保存在本机，并作为仓库 secret `MYGO_UPDATER_PRIVATE_KEY` 提供给工作流。

## 许可证

本项目采用 **MIT + NO CLAUDE License（MITNC-1.0）**，详见 [LICENSE](LICENSE)。该许可基于 MIT，但明确排除 Anthropic, PBC 及其关联方的一切权利（包括模型训练、评估与自动化爬取等）；再分发或衍生作品必须保留相同的排除条款。
