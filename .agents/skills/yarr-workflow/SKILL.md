---
name: yarr-workflow
description: yarr（Go 自托管 RSS 阅读器）工作流事实源：构建/测试/运行命令唯一出处、环境硬约束。构建报错、跑测试、换机器前先读，命令勿凭记忆写；写码规则查 docs/project/coding-standards.md（yarr-workflow 定位边界表），功能落点查 docs/project/index.md（yarr-index skill），工具链踩坑查 context/lessons.md。
---

# yarr · 工作流事实源

> 项目一句话：**yarr**——Go 实现的自托管 RSS 阅读器（模块 `github.com/nkanaev/yarr`），内置 SQLite/Postgres 存储、HTTP server 与 Fever API；前端为 TS/CSS（esbuild 打包）。无跨仓接缝。

## 定位边界（三件套分工，防双源）

| 需要什么 | 查哪里 |
|---|---|
| **写码规则**：代码放哪个域 / 分层依赖方向 / 新功能落点决策 / 质量门禁 | `docs/project/coding-standards.md` |
| **改前定位**：某功能的代码落点 / 文档落点 / 架构债与违例登记 | `docs/project/index.md`（数据；登记规约 = `yarr-index` skill） |
| **命令与环境**：本 skill | 构建/测试/运行/发布命令、环境硬约束（工具链踩坑数据查 `context/lessons.md`，本 skill 不复制） |

<一级目录结构与域清单不在此登记>——见 `docs/project/coding-standards.md` 与 `docs/project/index.md`（域内文件与功能落点）。现行 epic 与过程态查 `context/CURRENT` / `context/epics/`，本 skill 不登记。

## 读码纪律（省 token 与正确性兼得）

文档比代码省 token，但文档**有损且可能失真**——照文档下手可能建在错误前提上。三段式：

| 阶段 | 动作 | 成本量级 |
|---|---|---|
| ① 文档建图 | 先读索引落点 + memory 决策 + devlog 变更，拿「为什么 / 边界 / 落点」 | 几十~几百 token |
| ② 定向读码 | LSP / grep 只读相关符号与区域，**禁整文件通读** | 几百 token/次 |
| ③ 关键断言实证 | 文档「已实现」结论动手前抽查一处代码确认；行号引用须实测（会漂移） | 一次性 |

## 环境硬约束（2026-12-05 现场实测）

- Go 1.26.0 linux/amd64（`go version` 实测），module `github.com/nkanaev/yarr`，vendor/ 在场（默认 `-mod=vendor`）。
- `go test ./...` 裸跑在 `src/worker` 失败：`no such module: fts5`。**根因是缺 build tags**——正确命令：`go test -tags "sqlite_foreign_keys sqlite_json sqlite_fts5" ./...`（CGO_ENABLED=1，见 makefile GO_TAGS）。2026-12-05 实测带 tags 后 src/worker 通过。
- 前端构建需 Node/npm（package.json + package-lock 在场）；`npm ci` + `npm run build` 已实测通过（2026-12-05），产物 `src/assets/bundle/bundle.js`——缺失时 `TestStatic`/`TestStaticWithBase` 失败。
- `src/storage/tests` 全量用例需 `YARR_POSTGRES_TEST_IMAGE=postgres:17-alpine`（CI 环境变量，docker 跑 Postgres）；本机未设时用 `-short` 跳过 docker 用例，其余全绿。
- 无外部服务依赖；测试均为本地单测。

## 研发闭环命令（唯一出处，禁凭记忆写；2026-12-05 实测口径标注）

```bash
go build ./...        # 实测通过
go test -tags "sqlite_foreign_keys sqlite_json sqlite_fts5" ./...   # 实测通过（= make test）
npm run build         # 未实测（esbuild 打包前端 src/assets/javascripts/main.tsx）
npm run typecheck     # 未实测（tsc --noEmit）
make linux_amd64      # 未实测（交叉编译目标，先 make assets 再构建）
```

### 1. 提交前质检流水线（PR 交付红线，按耗时从小到大）

任一步失败**禁止提交**；禁止 `--no-verify` 绕过门禁：

```bash
go vet -tags "sqlite_foreign_keys sqlite_json sqlite_fts5" ./...
go test -tags "sqlite_foreign_keys sqlite_json sqlite_fts5" ./...
npm run typecheck   # 改前端时（需先 npm install）
```

### 2. 本地运行与联调

```bash
go run ./cmd/yarr            # 默认监听 localhost:7070，浏览器访问
make linux_amd64             # 发布构建（先出 assets 再编译，产物在顶层）
```

### 3. 构建异常自救（急救包）

```bash
go clean -cache && go build ./...   # 缓存异常时清理重建
npm ci                              # 前端依赖损坏时按 lock 重装
```

## 规范数据维护触发器（发现即维护，不当旁观者）

**判据三问**：① 是架构分流/准入规则？② 变更频率是月/季度或重大架构变更级？③ 缺了它 CI 扫描或 Review 是否失去判定依据？——三问命中才维护 `docs/project/coding-standards.md`；日常需求流水账禁写。维护收尾两件：① 刷新 `updated` 字段；② 检查机械镜像（护栏测试/CI 脚本）是否需同步——规则正文在文档，代码只镜像不立法。
