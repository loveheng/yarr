---
dev-loop: devlog
format: v1
epic: misc
total-merged: 0
last-merge: none
---

（散修/小改动按行追加；≥5 条自动归并进 memory.md）
- [2026-12-07] [变更]: 订阅源级全文抓取开关：feeds.scrape_content 列（sqlite m17/pg m02）+ ingestor 刷新与新增时 readability 抓正文写回 + 设置 API/前端开关
- [2026-12-07] [验证]: go build ./...; go test -tags 'sqlite_foreign_keys sqlite_json sqlite_fts5' -short ./... 全绿; npm run typecheck; go vet 通过
- [2026-12-07] [验证]: 线上重部署：CI 构建 ghcr.io/loveheng/yarr:bleeding（11ad900）→ 服务器 podman 拉镜像重建容器；启动日志确认 m17 迁移执行、MCP 端点健康
- [2026-12-07] [变更]: perf: 新增 m18 items(feed_id,date,id) 组合索引(ByFeed 查询 8.1ms→0.2ms)；refresher 中 scrapeItems 并行化(原串行阻塞结果消费)；CreateItems 排序键预计算
- [2026-12-07] [验证]: go vet+go test -short 全绿；storage 基准实测 ByFeed 39x、Batch1000 160ms→154ms
- [2026-12-07] [变更]: perf(frontend): /static/ 加 Cache-Control(max-age=3600,must-revalidate)——embed FS 无 modtime 原先回头客每次全量重下；esbuild 开 --minify；bundle gzip 后 js 36K/css 20K
- [2026-12-07] [验证]: npm run build 成功；go vet+server 测试全绿
