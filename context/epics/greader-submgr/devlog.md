---
dev-loop: devlog
format: v1
epic: greader-submgr
total-merged: 0
last-merge: none
---

（开发过程日志按行追加：[变更]/[验证]/[note]/[SSOT 修正]；≥5 条自动归并进 memory.md——dev-loop §2）
- [2026-12-06] [变更]: subscription/edit + quickadd 两端点落地：greader.go 新增 greaderSubscriptionEdit/greaderSubscriptionQuickAdd/greaderSubscribeURL/greaderFeedLabel，路由两行；设计文档 docs/design/greader-submgr.md + README 索引
- [2026-12-06] [验证]: go test -short -tags 'sqlite_foreign_keys sqlite_json sqlite_fts5' ./... 全部 ok（含 greader 新增 7 用例）；postgres docker 用例按惯例 -short 跳过
- [2026-12-06] [环境坑]: 测试必须带 build tags 'sqlite_foreign_keys sqlite_json sqlite_fts5'（coding-standards R1），否则 sqlite fts5 迁移失败致 :memory: 库为 nil、测试 panic——本次两度误跑无 tags 版本
- [2026-12-06] [变更]: 修复 ListFeeds/GetFeed NULL description/link Scan error 静默丢行：sqlite+postgres select 改 coalesce；新增回归单测 TestListFeedsToleratesNullColumns
- [2026-12-06] [验证]: go test -short -tags 'sqlite_foreign_keys sqlite_json sqlite_fts5' ./... 全部 ok；本地端到端重放 NULL description 订阅后 subscription/list 正常返回该订阅
- [2026-12-06] [取证]: 线上全链路实测（admin 凭据，2026-12-06）：subscription/list、unread-count、s=feed/N 的 items/ids 与 contents、xt=read 过滤、continuation 翻页、长格式 id 回读全部 200 且数据正确（feed/19 计 167 未读，单请求约 1s）——服务端单订阅源未读流无缺陷；app 端『单个订阅源 unread 加载不出来』初步判定为客户端缓存（feed id 过期：CreateFeed 按 feed_link upsert 会改 id）或 app 侧问题，待用户确认 app 名称与具体表现
- [2026-12-06] [变更]: 存量缺陷修复一批：SSRF 统一拦截（client SafeDial Dialer Control 层按解析后 IP 拒绝内网，接 main.go/newCrawlClient）、iframe sandbox 去 allow-same-origin、OPML 嵌套限深 64 层、sqlite � defer rows.Close、items title/link/content coalesce（sqlite+postgres）、FeedStats/GetSettings Scan 错误检查、Ingestor 判空、OPML 文件句柄关闭+400、crawler 304 死代码
- [2026-12-06] [验证]: go test -short -tags 'sqlite_foreign_keys sqlite_json sqlite_fts5' ./... 全部 ok；新增回归单测 TestSafeDialRefusesInternalAddresses、TestParseRejectsDeepNesting；sanitizer golden 更新为无 allow-same-origin
- [2026-12-06] [变更]: FRL unread 加载不出根因：单页 n=1000 全量正文响应达 14MB，移动端拉取失败；greaderMaxStreamLimit 1000→100 封顶单页体积（约 1.4MB），超出部分由 continuation 分页覆盖
- [2026-12-06] [验证]: go test -short -tags 'sqlite_foreign_keys sqlite_json sqlite_fts5' ./src/server 全部 ok；线上实测 reading-list n=1000 14MB/4.1s、feed/17 n=20 1.1s/100KB 均正常，判定响应体过大为客户端侧失败点
- [2026-12-06] [变更]: main.go 新增 -username/-password 参数（env: YARR_USERNAME/YARR_PASSWORD），鉴权解析优先级 auth-file > auth > username+password，二者缺一启动报错；YARR_AUTH 保留不变
- [2026-12-06] [验证]: go build ./... 通过；本地冒烟 YARR_USERNAME/YARR_PASSWORD 启动后 ClientLogin 200、错密码 403
- [2026-12-06] [变更]: greader 入口加每请求访问日志（method+path+是否带Auth头），用于定位 FRL 静默空结果（订阅列表/未读全空且无任何报错）
- [2026-12-06] [验证]: go build ./... 通过
- [2026-12-06] [变更]: 撤销 n 封顶 100（回退到 1000）：FRL Lite syncItems 的 _fetchAll 只在页满 1000 条时跟随 continuation（fetched.length >= 1000），封顶 100 会静默截断其未读/星标 id 集合，导致 app 端未读清零；已对照 FRL 源码 lib/models/services/greader.dart 确认。同时修正访问日志 %s→%t 的 vet 错误
- [2026-12-06] [验证]: go test -short -tags 'sqlite_foreign_keys sqlite_json sqlite_fts5' ./src/server 全部 ok；TestGreaderParseLimit 断言回退为 5000→1000
- [2026-12-06] [变更]: FRL 静默空结果根因实锤（nginx 日志）：app 端点带尾斜杠产生 /greader//reader/... 双斜杠路径，Go ServeMux 清洗重定向 307，Dart http 跟随重定向时丢弃 Authorization 头 → 全部 401 静默空。修复：Handler 外层加 collapseSlashes 中间件折叠双斜杠，新增回归单测 TestGreaderToleratesDoubleSlashPath
- [2026-12-06] [验证]: go test -short -tags 'sqlite_foreign_keys sqlite_json sqlite_fts5' ./... 全部 ok（14 包）
- [2026-12-06] [变更]: unread 静默清零根因实锤：itemRefs id 为 16 位 hex，而 FRL Lite syncItems 直接与本地十进制 id 对照（_fetchAll 不做 _compactId），不匹配即全部标为已读；itemRefs 改为十进制 id（与 Miniflux/FreshRSS 一致），stream/contents 保持长格式；新增回归单测 TestGreaderStreamItemsIDsDecimalForSync
- [2026-12-06] [验证]: go test -short -tags 'sqlite_foreign_keys sqlite_json sqlite_fts5' ./... 全部 ok
- [2026-12-07] [变更]: 对齐 Miniflux GReader 方言补齐三批：1) rename-tag/disable-tag 端点（分组重命名/删除，feeds 解除关联不删除）；2) kept-unread 流映射为未读、broadcast/broadcast-friends/like 流以不存在 feed id 返回空结果、user/<uid>/ 前缀归一化为 user/-/；3) ListItemsCursor 新增 newestFirst 参数（sqlite+postgres+接口），greader r=o 升序分页支持（continuation 方向联动翻转）；未知 /reader/api/0/ 路径返回 Error=UnknownEndpoint 兜底
- [2026-12-07] [验证]: go test -short -tags 'sqlite_foreign_keys sqlite_json sqlite_fts5' ./... 全部 ok；新增回归单测 TestGreaderStreamFilterExtendedStreams、TestGreaderStreamItemsIDsAscendingOrder、TestGreaderUnknownEndpointFallback、TestGreaderToleratesDoubleSlashPath
- [2026-12-07] [变更]: MCP 门面内嵌 yarr 主进程（单容器方案，替代独立 yarr-mcp 容器）：/mcp 端点（Streamable HTTP stateless）+ YARR_MCP_TOKEN Bearer 鉴权（未配置则 404 禁用）+ 5 个工具（list_subscriptions/get_unread_count/get_items/mark_item_read/star_item），直接调 storage 层；SDK github.com/modelcontextprotocol/go-sdk v1.9.0 vendored
- [2026-12-07] [验证]: go test -short -tags 'sqlite_foreign_keys sqlite_json sqlite_fts5' ./... 全部 ok；回归单测 TestMCPFacadeAuthAndTools/DisabledWithoutToken/RejectsWrongToken 覆盖鉴权与工具闭环
- [2026-12-07] [变更]: MCP 鉴权改为派生密钥（用户决策）：接受 Bearer md5(username:password)（FeverAPIKey 同源值），不再使用独立 YARR_MCP_TOKEN 环境变量；yarr 无凭据运行时 /mcp 端点禁用（404）；明文密码不上线、改密码自动轮换派生密钥
- [2026-12-07] [验证]: go test -short -tags 'sqlite_foreign_keys sqlite_json sqlite_fts5' ./... 全部 ok；三个 MCP 门面测试覆盖正确凭据/错误凭据/无凭据禁用
- [2026-12-07] [变更]: MCP 摘要工作流增强：get_items 新增 since（YYYY-MM-DD/RFC3339 → ItemFilter.AfterDate）与 full_content 参数；新增 mark_items_read 批量已读工具（storage 直改，返回标记数）；get_items 描述更新。对齐业界 miniflux-mcp 的 get_daily_digest/update_entries_status 模式
- [2026-12-07] [验证]: go test -short -tags 'sqlite_foreign_keys sqlite_json sqlite_fts5' ./... 全部 ok；新增回归单测 TestMCPGetItemsFiltersAndBatchMarkRead 覆盖 since 过滤/full_content/批量标记/非法日期报错
