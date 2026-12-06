---
dev-loop: lessons
format: v1
epic: global
total-merged: 0
last-merge: none
---

# lessons

按模块归类的避坑规则正文（正文行禁用 `- [` 开头——该前缀专属底部追加区）

## 待归并（inbox）

- [storage] 现象: subscription/list 返回 {"subscriptions":null} 且服务日志仅有 Scan error | 根因: feeds.description/link 列可空，ListFeeds 逐行 Scan 进非可空 string 遇 NULL 报错并 return 中断循环，整批行静默丢弃 | 处置: select � coalesce(description,'')/coalesce(link,'')（sqlite+postgres），回归钉子 src/storage/sqlite/feed_test.go TestListFeedsToleratesNullColumns | 回归: TestListFeedsToleratesNullColumns (Ref: greader-submgr) (Ref: greader-submgr)
