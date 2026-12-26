# Campus 公共教务 gRPC

Campus 的 `repos/` 只读，改动在 `features/<id>/academic-api/`。**公开仓库**只存契约、生成包和配套文档与工具。私有实现、历史、配置和数据留在私仓。[内部 RPC](README.md#使用)仍需 mTLS 和方法级授权。

改 `proto/academic/<模块>/<版本>/`，保持服务、方法、字段编号和枚举语义兼容。删除字段须保留名称和编号。破坏性变更另起协议版本。

- 改 proto 后 `make generate`，核对 `pkg/academic/` 并与源文件一起提交。模块依赖变化才用 `go mod tidy`。
- 提交前跑 `make generate-check`、`make test`、`go vet ./...`、`git diff --check`。生成检查会重新生成并比较暂存区，PR CI 负责 Buf breaking。
- 升级消费者前先做[发布验收](.agents/release.md)。
