---
dev-loop: devlog
format: v1
epic: greader-api
total-merged: 11
last-merge: 2026-12-05
---

（散修/小改动按行追加；≥5 条自动归并进 memory.md）

- [2026-12-05] 归并 6 条（准入评估 v1 + 三轮评审 v2/v3/v4）→ memory.md 关键决策
- [2026-12-05] 归并 5 条（M1/M2/M3 实施与验证账本）→ memory.md 实现里程碑
- [2026-12-05] 线上全量探测 greader 9 端点：鉴权/过滤/分页/错误码/XSRF 均符合设计；发现设计文档游标格式漂移（date:id vs base64 item id）
- [2026-12-05] Fluent Reader 接入排障：订阅列表正常但条目为空——根因 fetchItems 请求 stream/contents（404）与 user-info（404）
- [2026-12-05] M4 补齐 stream/contents、user-info、T 可选、完整标签名、条目字段与长格式 ID；新增按客户端请求序列的端到端单测，全量 go test -short 通过
- [2026-12-05] 回填协议预留字段：unread-count.newestItemTimestampUsec（无未读为 "0"）、itemRefs.directStreamIds/timestampUsec；补齐单测，全量通过
- [2026-12-05] Fluent Reader 仍无列表二次排障：线上端点已生效、数据字段全匹配、响应耗时正常；根因锁定 `ot` 含边界——客户端回传上轮首项 crawlTimeMsec 后重返 lastId，触发其 break 丢弃整页；改为不含边界并补回归单测，全量通过
- [2026-12-05] 待办：线上重新部署后请用户在 Fluent Reader GUI 实测（当前仅协议层验证）
