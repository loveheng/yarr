---
dev-loop: memory
format: v1
epic: greader-api
total-merged: 0
last-merge: none
---

# greader-api

- [挂载] docs/design/greader-api.md

## 断点
- [断点] M1+M2+M3 已落地并全量测试通过（greader.go 9 端点 + 19 单测；Storage 游标分页双后端；sqlite 时间谓词 strftime 规范化修复）；下一步：目标客户端端到端验收（基线未定）→ 定稿后设计文档 status 转 active + `::done` 收尾

## 关键决策
- [决策] 准入判定 S1 放行、结构性落点 src/server/greader.go（ADR-2026-12-05，context/decisions.md）
- [决策] 鉴权复用 AuthProvider.Authenticate 做 ClientLogin 换 token，不改接口签名；双 Token：Auth（24h）/ Action T（1h），改密码自然失效
- [决策] 分页 continuation 双键游标（date,id 倒序 + 续读谓词，非法游标 400）；ListItemsCursor/ListItemsByIDs 签名草图见设计文档 §4
- [决策] 状态机：ItemStatus 单值枚举实证，v1 沿用 Fever 有损映射（starred 回退 UNREAD）；实测暴露缺陷则 ADR 迁移 starred 增列
- [决策] mark-all-as-read：MarkFilter{FolderID,FeedID,Before} 实证已覆盖（model.go:138-143），无需存储增量
- [决策] 错误码表、Stream ID/ot/nt 方向（ot 含/nt 不含、单位秒）、edit-tag 多 i 宽松幂等（先 r 后 a）均已写死（设计文档 v4）

## 设计文档里程碑
- docs/design/greader-api.md v4：三轮评审（范围收口/Token 语义/参数映射/状态机/游标协议/安全）全部落实

## 实现里程碑
- M1：ClientLogin/token/subscription/list/tag-list + HMAC 双 Token，7 单测
- M2：unread-count/stream/items/ids/contents + Storage ListItemsCursor/ListItemsByIDs 双后端 + ItemFilter.AfterDate，18 单测
- M3：edit-tag/mark-all-as-read（T 双重校验 + XSRF 方言 + 先 r 后 a + 宽松幂等），19 单测全过
- [坑] sqlite datetime 为 TEXT（CreateItems 用 strftime('%Y-%m-%d %H:%M:%f') 规范化）：time.Time 参数直绑比较会因字典序失效——时间谓词必须同样 strftime 规范化（listQueryPredicate Before/AfterDate 已修）；游标因此弃用字面 date 绑定，改 (date,id) 元组子查询
