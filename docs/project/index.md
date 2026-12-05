---
status: draft
updated: 2026-12-05
---

# yarr · 功能落点索引（数据）

> 索引数据文件（唯一数据源）；登记规约 = `<repo>-index` skill，机制正文 = 全局 `project-index`。增量登记，禁止一次性铺满。

## 代码落点

| 功能 | 代码落点 | 备注 |
|---|---|---|
| 主程序入口（GUI/CLI） | `cmd/yarr/main.go` | 单测 `main_test.go` |
| HTTP server / 路由 / Fever API | `src/server/` | routes.go + fever.go；单测 fever_test.go、routes_test.go |
| 存储层（SQLite/Postgres 双后端） | `src/storage/` | storage.go + sqlite/ + postgres/；model/ 定义实体 |
| Feed 解析（RSS/Atom/RDF/JSON） | `src/parser/` | 各格式单文件；fixtures/ 测试样本 |
| Fever API | `src/server/fever.go` | 单测 fever_test.go |
| GReader API（第三方阅读器协议） | `src/server/greader.go` | M1-M3 已落地（鉴权/流读取/状态回写）；设计与里程碑 `docs/design/greader-api.md` |
| 抓取与刷新 worker | `src/worker/` | ingestor/crawler/feedstate；本机测试受 fts5 缺失限制（见 yarr-workflow 环境硬约束） |
| 正文抓取/清洗 | `src/content/` | scraper、sanitizer、readability、htmlutil |
| 前端资产（TS/CSS/模板） | `src/assets/` | 入口 javascripts/main.tsx，esbuild 打包 |
| 文档站（Hugo） | `doc/` | hugo.yaml + content/；静态部署，勿与 docs/ 混淆 |

## 文档落点

| 主题 | 文档路径 | 状态 |
|---|---|---|
| 功能落点索引（本表） | `docs/project/index.md` | 活跃 |
| 写码规范 | `docs/project/coding-standards.md` | 骨架，随提炼增量 |
| GReader API 协议设计 | `docs/design/greader-api.md` | 草案（M1-M3 里程碑） |
| 使用/安装/配置文档站 | `doc/`（content/usage、installation、configuration） | 存量（Hugo） |
