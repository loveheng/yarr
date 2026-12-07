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
