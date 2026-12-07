---
dev-loop: memory
format: v1
epic: greader-submgr
total-merged: 1
last-merge: 2026-12-07
---

# greader-submgr

- [挂载] docs/design/greader-submgr.md

## 断点
- [断点] epic 已收尾（::done 2026-12-07）：greader 订阅管理 + Miniflux 方言对齐 + MCP 门面全部部署上线并验证；FRL 未读恢复；MCP 已注册 AtomCode 待重载生效。后续新需求另立 epic

## 关键决策
- [决策] MCP 门面内嵌 yarr 主进程（第四个协议门面，与 Fever/GReader 平级）：/mcp 端点 Streamable HTTP stateless；鉴权用派生密钥 md5(username:password)（FeverAPIKey 同源值），明文密码不上线，改密码自动轮换；yarr 无凭据运行时端点禁用（404）
- [决策] MCP 工具直接调 storage 层（无 HTTP 回环）；SDK github.com/modelcontextprotocol/go-sdk v1.9.0 vendored
- [决策] greaderMaxStreamLimit 必须 ≥1000：FRL Lite syncItems 只在页满 1000 条时跟随 continuation（fetched.length >= 1000），封顶更小会静默截断未读 id 集合（曾封顶 100 致未读清零，已回退）
- [坑] Go ServeMux 对非干净路径（/greader//reader/...）发 307 清洗重定向，Dart http 跟随重定向时丢弃 Authorization 头 → 全部 401 静默空。修复：collapseSlashes 中间件折叠双斜杠（FRL 端点带尾斜杠即触发）
- [坑] itemRefs 必须十进制 id：FRL syncItems 的 _fetchAll 不做 _compactId，直接与本地十进制 id 对照，hex 不匹配即全部标已读；stream/contents 保持长格式（FRL 会自行 compact）
- [坑] feeds/items 的 NULL 列 Scan 进非可空 string 会静默丢行（subscription/list 返回 null 的根因）——select 改 coalesce；详见 context/lessons.md storage 节
- [决策] 测试必须带 build tags 'sqlite_foreign_keys sqlite_json sqlite_fts5'（coding-standards R1），否则 sqlite fts5 迁移失败

## 实现里程碑
- M1：subscription/edit + quickadd 订阅管理端点（subscribe/unsubscribe/edit、a/r 标签、幂等 upsert），8 单测
- M2：存量缺陷一批：SSRF SafeDial（Dialer Control 层内网拦截）、iframe sandbox 收紧、OPML 限深 64、sqlite rows.Close、items coalesce、Ingestor 判空、crawler 304 死代码
- M3：FRL 静默空结果系列：双斜杠 307 鉴权头丢失（collapseSlashes）、itemRefs 十进制、n 保持 1000；新增 greader 访问日志便于诊断
- M4：Miniflux 方言对齐三批：rename-tag/disable-tag、kept-unread/broadcast/like 流类型 + user/<uid> 前缀归一化、r=o 升序分页（ListItemsCursor newestFirst）、fallback 兜底
- M5：MCP 门面：/mcp 端点 + 6 工具（list_subscriptions/get_unread_count/get_items/mark_item_read/mark_items_read/star_item）+ since/full_content 参数；每日摘要工作流闭环
- M6：YARR_USERNAME/YARR_PASSWORD 环境变量（替代单字符串 YARR_AUTH）；MCP 注册到 AtomCode（stdio-bridge + mcp.json）

## 设计文档里程碑
- docs/design/greader-submgr.md v1：订阅管理端点设计（scope/鉴权/契约/落点），实现部署验证后已转 active（2026-12-07）
