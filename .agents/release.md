# 契约发布

- 消费者已引用提交的 pseudo-version 时，用 merge commit 保持其从默认分支可达。若需改写历史，先发布新的可达版本并升级消费者。
- 审查和 CI 通过后发布固定版本。使用全新模块缓存、`GOWORK=off`、无私仓凭据和本地 replace 的环境验证匿名下载、checksum 及独立编译。
- backend 与私有 Academic 分别升级到该版本，PR 互链。消费者不依赖分支名或 latest。
