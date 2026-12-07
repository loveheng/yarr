---
status: active
updated: 2026-12-07
---

# greader 订阅管理端点设计（subscription/edit + quickadd）

## 1. 范围与背景

greader-api v1（docs/design/greader-api.md）明确将订阅管理端点排除在外，客户端只能经 yarr Web 界面或 OPML 管理订阅。本文扩展协议层，补齐两个写端点：

- `POST /greader/reader/api/0/subscription/edit` — 订阅/退订/改标题/改分组
- `POST /greader/reader/api/0/subscription/quickadd` — 按 URL 一键订阅

仍不做：分组（label）本身的改名/删除端点、ItemEdits 批量端点。

## 2. 鉴权与通用行为

- 与 edit-tag 相同：`greaderCheckActionToken` —— Auth 头必查（401），T 可选（非法 → 200 "XSRF"）。
- 仅接受 POST，form 编码参数。
- 成功一律 200，body `OK`（edit）/ JSON（quickadd）。
- 宽松幂等：对未知 feed id / 未知标签不报错，跳过处理（与 edit-tag §3.3 同口径）；仅参数形态非法（如 s 缺失）回 400。

## 3. subscription/edit 契约

参数（Google Reader 协议）：

| 参数 | 含义 |
|---|---|
| `ac` | `subscribe` / `unsubscribe` / `edit` |
| `s` | 流标识：subscribe 时为 feed URL（可带 `feed/` 前缀）；unsubscribe/edit 时为 `feed/<id>`（数字 id，兼容长格式解析复用 greaderParseItemID） |
| `t` | edit/subscribe 的订阅标题（可覆盖） |
| `a` | 加入的分组标签 `user/-/label/<title>`（多值宽容） |
| `r` | 移除的分组标签（多值宽容） |

行为映射（yarr 存储语义）：

- `ac=subscribe`：剥离 `feed/` 前缀后取 URL，走 `Ingestor.AddFeed`（发现+入库+首拉）。同名 FeedLink 已存在 → 幂等返回该订阅。发现返回多选 → 取第一个（协议无多选协商，确定性优先）。
- `ac=unsubscribe`：`DeleteFeed(id)`，未知 id 宽松返回 OK。
- `ac=edit`：先 `r` 后 `a`（与 edit-tag 相同的确定性次序）。
  - `a=user/-/label/<title>`：按 title 查 folder，缺失则 `CreateFolder`，`UpdateFeed(FolderID)`。
  - `r=user/-/label/<title>`：标签名匹配当前 folder → `UpdateFeed(FolderID: null)`（取消分组，不删 folder）；不匹配则跳过。
  - `t`：`UpdateFeed(Title)`，非空才更新。

## 4. subscription/quickadd 契约

参数：`quickadd=<url>`。

行为：与 `ac=subscribe` 同路径（Ingestor.AddFeed，多选取第一，幂等）。成功响应：

```json
{"streamId": "feed/<id>", "streamName": "<feed title>"}
```

失败（发现失败/无 feed）：500。Ingestor 为 nil（测试/内嵌场景）时 500。

## 5. 落点与测试

- 全部落 `src/server/greader.go`：路由两行 + `greaderSubscriptionEdit` / `greaderSubscriptionQuickAdd` + 共用 `greaderSubscribeURL`/`greaderFolderID` 辅助。
- 单测（src/server/greader_test.go 追加）：subscribe 幂等、unsubscribe/edit 编辑标题与分组、a/r 次序、quickadd 成功/多选/失败、鉴权 401/XSRF。用 fakeIngestor 注入，不依赖网络。
