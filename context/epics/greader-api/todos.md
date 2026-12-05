---
memo: todos
format: v3
epic: greader-api
---

# todos · greader-api

## epic

- (任务)[M1][done] 鉴权与骨架：`/greader/` 路由注册 + `/accounts/ClientLogin`（复用 AuthProvider.Authenticate 换 token）+ token 校验中间件 → src/server/greader.go + greader_test.go（7 测试全过）
- (任务)[M1][done] `/reader/api/0/subscription/list` + `/reader/api/0/tag/list`（映射 ListFeeds/ListFolders）→ 同上文件
- (任务)[M2][done] 流读取：`unread-count`、`stream/items/ids`、`stream/items/contents` → greader.go（s/xt/ot/nt/n/c 参数映射齐全）
- (任务)[M2][done] Storage 增量扩展：continuation 游标分页（接口 + sqlite/postgres 两实现 + 测试）→ ListItemsCursor/ListItemsByIDs + model/cursor.go + cursor_test.go
- (任务)[M3][done] 状态回写：`edit-tag`（已读/加星）、`mark-all-as-read`（映射 MarkItemsRead/UpdateItem）→ greader.go（T 双重校验 + XSRF 方言 + 先 r 后 a）
- (风险)[long] 第三方客户端方言差异：先定一个目标客户端做验收基线，未定基线前不铺开兼容性开发
- (注意)[long] 请求体防护沿用 MaxBytesReader 纪律（对齐 fever.go）

## misc

（misc 兜底节，散项落此）
