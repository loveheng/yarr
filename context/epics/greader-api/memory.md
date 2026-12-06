---
dev-loop: memory
format: v1
epic: greader-api
total-merged: 1
last-merge: 2026-12-06
---

# greader-api

- [挂载] docs/design/greader-api.md

## 断点
- [断点] 线上验收通过（2026-12-05，https://yarr.oklhj.eu.org，curl 全链路实测 + Flutter Reader 拉取确认）：鉴权/订阅/流读取/未读数/已读回写全部正常，设计文档已转 active。无未竟事项——后续新需求另立 epic

## 关键决策
- [决策] 准入判定 S1 放行、结构性落点 src/server/greader.go（ADR-2026-12-05，context/decisions.md）
- [决策] 鉴权复用 AuthProvider.Authenticate 做 ClientLogin 换 token，不改接口签名；双 Token：Auth（24h）/ Action T（1h），改密码自然失效
- [决策] 分页 continuation 双键游标（date,id 倒序 + 续读谓词，非法游标 400）；ListItemsCursor/ListItemsByIDs 签名草图见设计文档 §4
- [决策] 状态机：ItemStatus 单值枚举实证，v1 沿用 Fever 有损映射（starred 回退 UNREAD）；实测暴露缺陷则 ADR 迁移 starred 增列
- [决策] mark-all-as-read：MarkFilter{FolderID,FeedID,Before} 实证已覆盖（model.go:138-143），无需存储增量
- [决策] 错误码表、Stream ID/ot/nt 方向（ot 含/nt 不含、单位秒）、edit-tag 多 i 宽松幂等（先 r 后 a）均已写死（设计文档 v4）
- [决策] Fluent Reader 定为验收基线（设计文档 §7）：其 fetchItems 走 stream/contents 而非 items/ids+contents；authenticate 探活 user-info；写请求不发 T 且用完整标签名 `user/-/state/com.google/*`
- [决策] T 由强制改可选（缺失仅校验 Auth 头，非法仍 XSRF）；Auth 头非 Cookie，浏览器 CSRF 无法伪造
- [决策] 条目 JSON 补齐 origin.streamId（须等于订阅 id）、canonical[0].href、crawlTimeMsec、read/starred categories；ID 解析兼容长格式 `tag:google.com,2005:reader/item/<16hex>`
- [坑] 标签后缀匹配 `"/com.google/read"` 对短标签 `"com.google/read"` 不成立，需显式并列匹配，否则旧客户端全部状态回写静默失效

## 设计文档里程碑
- docs/design/greader-api.md v4：三轮评审（范围收口/Token 语义/参数映射/状态机/游标协议/安全）全部落实

## 实现里程碑
- M1：ClientLogin/token/subscription/list/tag-list + HMAC 双 Token，7 单测
- M2：unread-count/stream/items/ids/contents + Storage ListItemsCursor/ListItemsByIDs 双后端 + ItemFilter.AfterDate，18 单测
- M3：edit-tag/mark-all-as-read（T 双重校验 + XSRF 方言 + 先 r 后 a + 宽松幂等），19 单测全过
- M4：线上验收补齐（stream/contents、user-info、T 可选、完整标签名、条目字段与长格式 ID、协议预留字段 directStreamIds/timestampUsec/newestItemTimestampUsec），端到端单测按客户端请求序列编写，全量通过
- [坑] Fluent Reader 二次拉取为空：客户端回传上轮首项 crawlTimeMsec 后重返 lastId 触发 break 丢整页——流接口 `ot` 必须不含边界，已补回归单测
- [坑] sqlite datetime 为 TEXT（CreateItems 用 strftime('%Y-%m-%d %H:%M:%f') 规范化）：time.Time 参数直绑比较会因字典序失效——时间谓词必须同样 strftime 规范化（listQueryPredicate Before/AfterDate 已修）；游标因此弃用字面 date 绑定，改 (date,id) 元组子查询
