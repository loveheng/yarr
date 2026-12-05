# yarr · 写法规范（Engineering Specification）

---
status: active
updated: 2026-12-05
---

> 本文档是 yarr 的**写码规则 SSOT**（分层依赖/落点决策/红线/门禁映射）；索引数据住 `docs/project/index.md`（`yarr-index` skill），命令与环境住 `yarr-workflow` skill——三件套分工见该 skill「定位边界」表。条款随代码提炼增量生长，禁预写空泛条目。全部条款提炼自 2026-12-05 对 server/storage/parser/worker 代表模块的抽样实证，证据锚点逐条随附。

## 1. 架构拓扑与分层依赖

### 1.0 分层矩阵

| 层 | 路径 | 角色 | 允许出向依赖 | 禁止 |
|---|---|---|---|---|
| 入口 | `cmd/` | main 装配（yarr 主程序、feed2json、readability 工具） | src/* 各层 | 承载业务逻辑 |
| server | `src/server/` | HTTP 路由、模板渲染、认证、Fever API；**通过接口依赖 worker 与 storage** | `src/storage`（接口）、`src/storage/model` | 直接 import sqlite/postgres 实现 |
| worker | `src/worker/` | 抓取与编排（发现 feed、刷新、OPML 导入）；**反向实现 server 定义的接口** | `src/server`（接口与类型）、`src/parser`、`src/storage` | —— |
| storage | `src/storage/` | 持久化：`storage.go` 定义 `Storage` 接口 + `New()` 工厂；sqlite/postgres 子包各自实现 | `src/storage/model` | 被 server/worker 以具体实现引用 |
| parser | `src/parser/` | RSS/Atom/RDF/JSON feed 解析，产出统一 `Feed`/`Item` 模型 | `src/content/htmlutil`（同层内工具包） | 依赖 server/worker/storage |
| platform | `src/platform/` | OS 差异适配（open/gui/图标），build tag（`gui` 等）隔离 | 标准库 | —— |

依赖方向核验样例：`server.go` 只 import `storage`/`storage/model`，对抓取编排依赖 `FeedIngestor`/`FeedScheduler` 接口（`src/server/server.go:16-37`）；`worker` 用 `var _ server.FeedScheduler = (*Worker)(nil)` 显式断言实现接口（`src/worker/ingestor.go:14-17`）。

### 1.5 落点决策表（新功能放哪）

| 信号/技术形态 | 落点域 | 依赖边界 |
|---|---|---|
| HTTP 端点/表单/模板变更 | `src/server/` | 业务动作委托 worker 或 storage，handler 只做编解码与参数校验 |
| feed 抓取/解析策略、刷新调度 | `src/worker/` | 经 server 已有接口暴露；server 不反向 import worker 包名（接口断言由 worker 侧完成） |
| 新 feed 格式 | `src/parser/<格式>.go` | 输出统一 `Feed`/`Item` 模型；字段清洗复用 `content/htmlutil` |
| 数据库读写/迁移/新查询 | `src/storage/`：接口加方法 → sqlite/ 两实现同步补齐 | 共享实体放 `storage/model` |
| 正文抽取/清洗/HTML 处理 | `src/content/` | 纯函数工具，不反向依赖上层 |
| 前端交互 | `src/assets/javascripts/`（esbuild 打包） | 通过 server 路由约定的 JSON API 通信 |

### 1.8 跨域依赖违例处置

先改结构（server 已示范：消费者定义接口 + 生产者显式断言）再写 import；确属历史遗留走白名单纪律（**只减不增**）；债登记归 `docs/project/index.md` 债表。

## 2. 状态与生命周期

- **接口持有依赖，构造器注入**：`Server` 的协作者（Storage/Scheduler/Auth/Ingestor）均为接口字段，由 `NewServer` + 装配方赋值（`src/server/server.go:39-63`）；换后端（sqlite/postgres、GUI/GUI-less）只换装配点（`cmd/yarr/main.go`、`src/platform/`）。
- **存储后端多态**：统一走 `storage.New(path)` 工厂，按 DSN 前缀分发（`src/storage/storage.go:37-42`）；新增后端必须同时满足 `Storage` 全接口。

## 3. 并发与写安全

- 长驻循环（抓取调度）在 worker 内自管 goroutine 与刷新间隔，对外只暴露 `RefreshFeeds()`/`FeedsPending()` 等小接口——并发细节不越过接口边界。
- 请求级资源（如 per-request `storage.Storage`）经中间件注入（`s.db(r)` 取自 `r`，`src/server/server.go:73-75`），handler 不自开连接。

## 4. 容错与降级

- 错误显式返回不吞：解析/抓取失败向上透传（`AddFeed` 逐层 `return err`）；无 catch-all 兜底。
- 非致命错误 `log.Print` 记录后继续（如 unix socket 清理，`src/server/server.go:82-85`）；进程级致命用 `log.Fatal`，仅限启动路径（`server.go:92`）。
- 静默降级（空值回退、吞错返回默认值）需按 ai-sideeffect-guard 约定标注 `// DEGRADE:` 并打 `[DEGRADE]` 日志；未实证实现标 `// UNCERTAIN:`。

## 5. 接口契约与标识符

- **对外 JSON 契约**：响应结构体集中在 server 包（如 `FeedLink`/`AddFeedResult`），字段小写 JSON tag（`src/server/server.go:24-32`）；改字段即破坏客户端契约，走 Expand-Contract。
- **Go 命名**：导出类型/函数帕斯卡，构造器 `NewXxx`；未导出辅助方法小驼峰且常挂接收者缩写（`s`/`w`/`h`）。
- **解析器模式**：XML 结构体用 `xml` tag 声明元素与命名空间，源结构体（`rssFeed`/`rssItem`）与目标统一模型（`Feed`/`Item`）分离，逐字段映射转换（`src/parser/rss.go:16-72`）。

## 6. 安全护栏

- 用户提交的 feed 内容（HTML）入库前必须经 sanitizer 清洗，禁止原文直出模板。
- 认证逻辑集中在 `src/server/auth.go` 与 middleware；口令/密钥不入仓库与文档。

## 7. 资源释放

- sqlite/postgres 实现持有文件/连接句柄，`Storage` 接口带 `Close() error`；新增后端必须实现并保证 server 关停时释放。

## 8. 自动化门禁与看门狗

| 规则编号 | 规则 | 机械镜像（测试/CI 路径） |
|---|---|---|
| R1 | 测试须带 build tags：`sqlite_foreign_keys sqlite_json sqlite_fts5`（CGO_ENABLED=1），缺 tags 时 `src/worker` fts5 用例必失败 | `.github/workflows/test.yml`（`make test` → `go test $(GO_FLAGS) ./...`） |
| R2 | 前端类型检查通过才可交付（改 TS 时） | `npm run typecheck`（tsc --noEmit） |
| R3 | 跨域 import 违反 §1.0 矩阵禁止合入 | 目前靠 review；待项目池护栏脚本镜像后回填路径 |

> 白名单纪律：护栏命中确属历史遗留 → 白名单登记（只减不增），规则正文在本档，代码只镜像。

## 9. 与 dev-loop 工程护栏的对齐

| 本档条款 | dev-loop 对应护栏 |
|---|---|
| §8 门禁 | 护栏 5「静态强约束」（compile/lint 校验后才交付） |
| §1.8 违例处置 | 护栏 6「契约保护」（大面积跨文件改动先列影响清单） |
