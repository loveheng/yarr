# GReader API 协议设计（第三方阅读器接入）

---
status: active
updated: 2026-12-05
---

> 设计依据：准入评估 ADR-2026-12-05（`context/decisions.md`，判定 S1 放行、结构性落点）。实现先例 = Fever API（`src/server/fever.go`）；命令与环境见 `yarr-workflow` skill，落点索引见 `docs/project/index.md`。v2：按评审意见补齐 token 语义、Stream ID 映射、分页协议、路径与安全细节。

## 1. 目标与范围

为 yarr 增加 Google Reader API（GReader）协议端点，使 Reeder、Feedme 等第三方阅读器客户端能够接入 yarr 完成**阅读与已读/加星状态同步**。

**v1 范围边界**：只做「阅读 + 状态同步」，**不含**订阅/分组的增删改（`subscription/edit`、`subscription/quickadd` 等管理端点）；客户端仍通过 yarr Web 界面或 OPML 管理订阅。若后续需要协议层订阅管理，另立 ADR 扩范围。

验收基线：开工前需确定一个目标第三方客户端（当前未定，见 epic todos 风险项），以其方言为准做端到端验收；未定基线前不铺开兼容性开发。

## 2. 架构落点与路径约定（依赖边界）

| 组件 | 落点 | 边界 |
|---|---|---|
| 协议 handler | `src/server/greader.go`（新） | 与 `fever.go` 平级，只依赖 `Storage` 接口与 model |
| 路由注册 | `src/server/routes.go` `Handler()` | 挂 `/greader/` 前缀子树；不走 `secure()` 中间件（协议自带鉴权，同 Fever 形态） |
| 鉴权 | 复用 `AuthProvider.Authenticate(username, password)` | ClientLogin 换发 Auth Token；不改 `AuthProvider` 接口 |
| 存储 | `src/storage/` | 只做**增量**扩展（见 §4） |

**路径约定（写死）**：

- 全部端点挂载于 `/greader/` 子树：`/greader/accounts/ClientLogin`、`/greader/reader/api/0/<端点>`。
- 客户端填 URL 方式：按「服务器地址 + `/greader`」约定——客户端 Server URL 填 `https://host/greader` 时拼出 `/greader/reader/api/0/...`。文档与设置页说明中给出此填写口径；实测阶段以目标客户端的实际拼接行为校正。
- `stream/items/contents` 同时支持 GET 与 POST（不同客户端写法不一），请求体防护口径一致。

## 3. 端点、关键参数与语义映射

### 3.0 两类凭证与错误响应约定

| 凭证 | 来源 | 形态与生命周期 | 用途 |
|---|---|---|---|
| **Auth Token** | `/accounts/ClientLogin` 响应（`Auth=` 字段） | 无状态 HMAC 签名；**TTL 24h** | 后续请求头 `Authorization: GoogleLogin auth=<T>` |
| **Action Token（T）** | `/greader/reader/api/0/token`（GET） | 同为无状态 HMAC 签名；签发时带 1h 过期戳，但**校验仅验签名不验过期**（2026-12-15 修订） | 写接口（`edit-tag`、`mark-all-as-read`）请求参数 `T` 强制校验 |

- 术语收口：ClientLogin 只签发 Auth Token；`/reader/api/0/token` 只签发 Action Token T——后者**不是** Auth Token 的刷新接口，Auth Token 过期后重新 ClientLogin 换发。
- 两类签名密钥均派生自用户口令哈希：**改密码后旧 Token 自然失效**，无需显式吊销机制。
- 不落库、无服务端会话态；签名非法的 T 返回 **HTTP 200 + 响应体 `XSRF`**（GReader 方言惯例），客户端自动重取 T 后重试。
- **T 过期豁免（2026-12-15）**：实测 Agr Reader 登录后永久缓存 T、从不重取 `/token`，过期 T 的写请求被 200 `XSRF` 静默丢弃导致「单个已读失效」。因写接口本就强制携带同密钥派生的 Auth 头（24h），T 的过期校验无独立安全价值——改为**只验签名、不验过期**；伪造/篡改 T 仍拒。拒绝时服务端打日志（`greader edit rejected`）便于诊断。

**错误响应约定（写死，防状态码混用）**：

| 场景 | HTTP 状态码 | 响应体 |
|---|---|---|
| ClientLogin 用户名/密码错误 | 403 | `Error=BadAuthentication`（纯文本表单格式） |
| `/reader/api/0/*` 未鉴权或 Auth Token 过期 | 401 | 空体或 `Error=AuthRequired` |
| 写接口 T 非法/过期 | 200 | `XSRF`（方言惯例，非错误） |
| 写接口 T 缺失 | 正常处理 | 仅校验 `Authorization` 头（Fluent Reader 等客户端不发送 T，见 §7） |
| 参数非法（id/limit/ts/tag 解析失败） | 400 | `Error=BadParameter` |
| `stream/items/contents` id 数超限 | 400 | `Error=BadParameter` |

> ClientLogin 失败存在 200/403 两种方言，以目标客户端实测为准，偏差回填本档。

### 3.1 端点总表

| 端点 | 方法 | 映射到 yarr 能力 | 里程碑 |
|---|---|---|---|
| `/greader/accounts/ClientLogin` | POST | `Auth.Authenticate` → 签发 Auth Token | M1 |
| `/greader/reader/api/0/token` | GET | 签发 Action Token（T） | M1 |
| `/greader/reader/api/0/subscription/list` | GET | `Storage.ListFeeds()` | M1 |
| `/greader/reader/api/0/tag/list` | GET | `Storage.ListFolders()` | M1 |
| `/greader/reader/api/0/unread-count` | GET | `Storage.FeedStats()` + 最新未读条目微秒时间戳（M4） | M2 |
| `/greader/reader/api/0/stream/items/ids` | GET | `Storage.ListItems(filter, limit, …)`（§3.2/§4 映射） | M2 |
| `/greader/reader/api/0/stream/items/contents` | GET/POST | `Storage.ListItems`（按 id 批量取，上限 §4） | M2 |
| `/greader/reader/api/0/stream/contents` | GET | `Storage.ListItemsCursor`（流内直接取全文，§7） | M4 |
| `/greader/reader/api/0/user-info` | GET | 鉴权探活；Fluent Reader `authenticate` 依赖其返回 200（§7） | M4 |
| `/greader/reader/api/0/edit-tag` | POST | `Storage.UpdateItem` / `MarkItemsRead`（§3.3） | M3 |
| `/greader/reader/api/0/mark-all-as-read` | POST | `Storage.MarkItemsRead(filter)`（§3.3） | M3 |

### 3.2 Stream ID 与过滤参数映射

| GReader 参数 | 语义 | 映射 |
|---|---|---|
| `s=user/-/state/com.google/reading-list` | 全部流 | 无 `s` 约束的 `ListItems`（Filter{}） |
| `s=user/-/state/com.google/starred` | 星标流 | `ItemFilter{Status: &model.STARRED}` |
| `s=feed/<id>` | 单订阅源 | `ItemFilter{FeedID: id}` |
| `s=user/-/label/<folder>` | 分组流 | 文件夹下多 feed **单条 SQL 归并**（`IN (feed_ids)` 按 `(date, id)` 全局排序）——禁止逐 feed 查询后内存拼装（分页会错位） |
| `xt=user/-/state/com.google/read` | 排除已读 | `ItemFilter{Unread: true}`（既有未读过滤位） |
| `n` | 数量上限 | `ListItemsCursor` 的 `limit`；**缺省 20，流上限 1000**（Fluent Reader 硬编码 `n=1000` 且仅满页才续读，见 §7）；`stream/items/contents` 的 `i` 数上限仍为 500 |
| `ot` / `nt` | 起始/截止时间边界 | `ot` = 起始（**不含**，Date > ot）、`nt` = 截止（**不含**，Date < nt）；**时间戳单位写死为秒**。v4 原定 `ot` 含边界，Fluent Reader 实测暴露缺陷：它把上一轮首项 `crawlTimeMsec` 回传为 `ot`，并在遇到该项（lastId）时 break——含边界会重返该项导致整页被丢弃、列表空白。协议层对 `ot` 加 1 秒实现不含边界（`AfterDate` 存储层为 `>=`） |
| `s` 缺省 | 未传 `s` 时 | 默认 `user/-/state/com.google/reading-list`（全站流） |
| `c`（continuation） | 翻页游标 | §4 游标协议 |

### 3.3 写参数语义与状态机（已读 × 星标并存问题）

**yarr 领域模型现状（2026-12-05 实证）**：`model.ItemStatus` 为**单值枚举** `UNREAD=0 / READ=1 / STARRED=2`（`src/storage/model/model.go:81-98`），三态互斥——「已读且加星」**不可表示**。Fever 先例同样接受有损映射（`fever.go:260-267`：STARRED 项 isRead 恒为 0）。

**v1 决策：沿用先例的有损映射，不做 schema 扩位**：

- `a=com.google/starred` → 置 `STARRED`（原已读态丢失，语义 = GReader 客户端星标后常伴随已读，客户端再发一次 read 标记即可补齐）
- `r=com.google/starred` → **回退 `UNREAD`**（无历史状态可记；客户端随后收到未读刷新，可接受）
- `a/r=com.google/read` → READ / UNREAD 置换（若当前为 STARRED，read 置换会**丢星标**——已知有损，登记待办观察目标客户端是否产生可见问题）
- 不支持的自定义 tag：静默忽略并继续处理同请求其余 tag（方言惯例宽松处理；偏差回填本档）
- **收敛条件**：若实测目标客户端暴露「星标项已读态丢失」为不可接受缺陷，升级为 schema 增列（独立 starred 位）走 ADR 迁移，禁止在协议层 hack。

**edit-tag**：
- `i`（条目 ID）**多值参数**：单请求支持一条或多条；`a`/`r` 各自可含多个 tag。
- **同请求同时含 `a` 与 `r` 的执行顺序**：先执行全部 `r`（remove），再执行全部 `a`（add）——保证「移除星标并标已读」这类组合的最终态确定性。
- **某条 `i` 不存在时**：跳过该条（宽松幂等），继续处理其余条目，整体仍返回成功——与「不支持 tag 静默忽略」同口径。
- 映射：`a/r=com.google/read` → `MarkItemsRead`/`UpdateItem` 置 READ/UNREAD；`a/r=com.google/starred` → `UpdateItem` 置 STARRED/回退 UNREAD（§3.3 状态机口径）。

**mark-all-as-read**：
- `s` 参数：`s=feed/<id>` → `MarkFilter{FeedID}`；`s=user/-/label/<folder>` → `MarkFilter{FolderID}`（分组即文件夹）；`s` 缺省 → `MarkFilter{}` 全站（reading-list）。
- `ts`（秒）：`ts > 0` → `MarkFilter{Before: ts}` 仅标记 `Date < ts` 的条目；`ts = 0` 或缺失 → 不带时间边界、全部标已读（含未来时间戳条目，不特判）。
- **存储能力已核实（2026-12-05）**：`MarkFilter{FolderID, FeedID, Before}`（`model.go:138-143`）完整覆盖上述映射，本端点**无需存储增量**。

## 4. 存储增量与分页机制

- **continuation 游标结构**：`c = base64url(last_item_id)`（实现实证；原 `date:id` 草案因 sqlite/postgres 日期文本绑定差异废弃）。`(date, id)` 二元组由存储层按 id 子查询解析，规避跨后端比较不一致。
  - **默认排序方向（写死）**：最新优先——`ORDER BY date DESC, id DESC`。
  - **续读谓词（倒序）**：`WHERE (date, id) < (SELECT date, id FROM items WHERE id = :cursor_id)`。
  - **非法游标**：base64 解码失败或格式不符（缺 `:`、非整数）→ `400 BadParameter`（§3.0 表），**不按首页处理**（防静默重读）。
  - 到达末尾时响应**省略 continuation 字段**（客户端约定语义）。
- **`stream/items/ids` 响应结构**：`{"itemRefs": [{"id": "<十进制>", "directStreamIds": ["feed/<id>"], "timestampUsec": "<微秒字符串>"}...], "continuation": "<c>"}`。三个字段均已回填（M4）：`directStreamIds` 为条目所属 feed 流，`timestampUsec` = `Date.UnixMicro()` 字符串；Fluent Reader 只用 `id`，Reeder 等客户端依赖后两者做增量同步。`continuation` 缺省时省略（到末尾）。
- **`stream/items/contents` 的 `i` 参数**：同名多值（`i=<id>&i=<id>` 或重复表单键）；**超限校验在参数解析阶段按原始出现次数计数**，>500 直接 400（§3.0），先于任何 ID 查库。
- **分组流分页一致性**：`label/<folder>` 展开为多 feed 时，**单条 SQL `IN (feed_ids)` 按 (date, id) 全局归并排序**后套游标，禁止 per-feed 分次查询后内存拼装（会破坏双键游标的全序）。
- **存储接口签名草图（实现时微调，M2 单测目标以此聚焦）**：

```go
// 游标分页列表：cursor 为 §4 双键游标（空串 = 首页）；返回 nextCursor 供 continuation
ListItemsCursor(filter model.ItemFilter, feedIDs []int64, limit int,
    cursor string) ([]model.Item, string, error)

// 按 id 批量取（contents 端点）：ids 由协议层保证 ≤500
ListItemsByIDs(ids []int64) ([]model.Item, error)
```

- **红线**：禁止为绕过分页在协议层全量拉取后内存截断（大库下不可接受）。
- 两实现（sqlite/postgres）同步补齐并各补单测；收敛条件见 ADR：第 3 个协议出现时，token/分页等协议公共件须下沉共用。

## 5. 安全与防护

- 请求体防护：所有端点 `http.MaxBytesReader`（对齐 `fever.go` 口径）；表单解析仅接受 `application/x-www-form-urlencoded`（与 Fever 一致），multipart 不放行。
- 输入校验：id/limit/ts/tag 等参数逐个解析失败即 400，不做隐式默认值猜测（时间边界除外——`ts`/`ot`/`nt` 缺省语义已显式定义于 §3.3）。
- 写接口（`edit-tag`、`mark-all-as-read`）：**双重校验**（Authorization 头 + Action Token T）+ **幂等设计**——同一 tag 变更重复提交结果一致（置位语义天然幂等），客户端重试安全。
- 日志：禁记 password 与完整 token（截断记录前 8 位便于排障）。
- 限流：公网部署时依赖反代（nginx 等）限流，yarr 内置不做——与现有 `/api/*`、`/fever/` 同一水位；如需内置限流另立 ADR。

## 6. 里程碑

- **M1**：鉴权 + 骨架 + 订阅/分组列表（ClientLogin、token、subscription/list、tag/list）
- **M2**：流读取（unread-count、stream/items/ids、stream/items/contents）+ Storage continuation 扩展
- **M3**：状态回写（edit-tag、mark-all-as-read）
- **M4**：目标客户端（Fluent Reader）端到端验收与方言补齐（stream/contents、user-info、T 可选、条目字段）

每个里程碑交付即跑质检流水线（`yarr-workflow` §提交前质检），M4 收尾触发 `::done` 与索引回填（`docs/project/index.md` 代码落点表）。

## 7. 目标客户端基线：Fluent Reader

2026-12-05 确定验收基线为 Fluent Reader（桌面端，`SyncService.GReader`）。其源码（`src/scripts/models/services/greader.ts`）暴露三处与本设计的原 v1 口径不一致，已按客户端方言补齐：

| 差异 | 客户端行为 | 服务端调整 |
|---|---|---|
| 条目抓取端点 | `fetchItems()` 请求 `GET /reader/api/0/stream/contents?output=json&n=<limit>&ot=<lastFetched>&c=<c>`，**不使用** `stream/items/ids` + `stream/items/contents` | 新增 `stream/contents`，复用 `greaderStreamParams` 与 `ListItemsCursor`，与 items/ids 共享过滤/分页语义 |
| 鉴权探活 | `authenticate()` 请求 `/reader/api/0/user-info`，仅检查 HTTP 200 | 新增 `user-info`（需 Auth 头），返回既有 GReader 字段形态 |
| 写接口 T | `editTag()` / `markAllRead()` 只发 `Authorization: GoogleLogin auth=...`，**不发 T** | T 改为可选：缺失时仅校验 Auth 头；提供但非法/过期仍返回 200 `XSRF`。鉴权头不是 Cookie，浏览器 CSRF 无法伪造，故不降低安全水位 |
| 写接口 tag 名 | `editTag()` 发 `user/-/state/com.google/read`（完整流 ID），而非短名 `com.google/read` | `greaderApplyTag` 改为后缀匹配 `/com.google/read`、`/com.google/starred`，两种写法都接受；不支持的自定义 tag 仍静默跳过 |

`stream/contents`（以及 `stream/items/contents`）的条目 JSON 必须包含 Fluent Reader 直接解引用的字段，缺失任一都会导致条目被静默丢弃：

- `origin.streamId`：必须与 `subscription/list` 的 `s.id`（`feed/<id>`）完全一致——客户端用它反查本地订阅源；
- `canonical[0].href`：客户端直接取 `[0].href`，非空；
- `crawlTimeMsec`：毫秒时间戳**字符串**（`parseInt` 解析），并作为下次 `ot` 回传；
- `categories`：至少含 `user/-/state/com.google/reading-list` 与所属 `feed/<id>`；`com.google/read` / `com.google/starred` 用于还原本地已读/星标态；
- `id`：`tag:google.com,2005:reader/item/<十进制>`，`compactId(useInt64=false)` 取末段后与 `itemRefs[].id` 一致。

**ID 双向兼容**：`greaderParseItemID` 同时接受短十进制与 GReader 长格式（`tag:google.com,2005:reader/item/<16 位十六进制>`），避免客户端把长格式原样回传给 `edit-tag` 时静默跳过。

**验收方式**：协议层用 `src/server/greader_test.go` 的 Fluent Reader 请求序列单测覆盖；GUI 端到端待在装有 Fluent Reader 的机器上进行，本轮不宣称 GUI 实测通过。
