---
dev-loop: decisions
format: v1
epic: global
total-merged: 0
last-merge: none
---

# decisions

## misc

### ADR-2026-12-05 · GReader API 协议引入（第三方阅读器接入）

- **背景**：需求 = 通过 Google Reader API（GReader）让 Reeder/Feedme 等第三方客户端接入 yarr。现有先例：Fever API（`src/server/fever.go`，403 行）已示范「协议层住 server 包 + 独立鉴权 + 复用 Storage 接口」的形态。
- **判定**：**S1 放行，结构性落点**——新协议以 `src/server/greader.go` 独立 handler 实现，路由挂 `/greader/`（注册点 `routes.go Handler()`），鉴权复用 `AuthProvider.Authenticate`（ClientLogin 用户名/密码换 token）。逐条核对六条否决信号：#1 全局状态无新增；#2 无重复处理；#3 无双路分支；#4 无公共签名被迫改（仅 AuthProvider/Storage **增量**加方法，属扩展非破坏）；#5 体量远小于原模块；#6 无需「为什么特殊」注释。全不命中。
- **理由**：server 层接口面（`Storage` 已有 ListFeeds/ListItems/MarkItemsRead/UpdateItem + model.STARRED）与 Fever 先例证明协议可平铺接入；结构性方案与补丁方案在本例同形，无回退必要。
- **收敛条件**：① 若 `ListItems` 需为 GReader 分页续读（continuation）追加游标参数，扩接口时同步两后端实现与测试；② 若未来出现第 3 个协议（fever/greader/…），协议公共件（鉴权 token、分页）须下沉共用，禁止三处复制；③ greader.go 体量超过 fever.go（~400 行）仍未拆分时强制评估拆 handler 文件。
