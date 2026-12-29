# 参与贡献

感谢你参与 Forge Server。提交贡献即表示你同意遵守 [行为准则](CODE_OF_CONDUCT.md)，并同意所提交的内容按 [Apache License 2.0](LICENSE) 授权。

## 开始之前

- 缺陷和功能建议先搜索现有 Issue，确认没有重复。
- 安全问题不要提交公开 Issue，请按 [安全策略](SECURITY.md) 私密报告。
- 较大的功能、协议或架构调整先创建功能请求，说明使用场景、范围和备选方案；维护者确认方向后再投入实现。
- 默认实现必须使用公共依赖和通用模型。公司专属能力应放入适配器、示例或独立文档，不能成为默认安装路径的前置条件。

项目优先级和验收边界见 [Forge 路线图](https://github.com/seaooo-code/forge-console/blob/main/docs/roadmap.md)。支持范围见 [支持说明](SUPPORT.md)。

## 开发环境

建议使用 CI 固定的 Go 1.25。安装依赖并验证：

```bash
go mod download
test -z "$(gofmt -l .)"
go build ./...
go vet ./...
go test ./...
```

涉及 API 或 OpenAPI 定义时，验证并按需更新快照：

```bash
go test ./internal/server/http -run '^TestOpenAPISnapshot$' -count=1
UPDATE_OPENAPI_SNAPSHOT=1 go test ./internal/server/http -run '^TestOpenAPISnapshot$' -count=1
```

第二条命令只在接口定义确实变化时执行。随后在同一父目录的 `forge-console` 中运行 `bun run gen:api`，提交生成类型。

涉及容器或跨仓库部署时，追加执行：

```bash
docker build -t forge-server:contrib .
cd ../forge-console
docker compose config --quiet
./deploy/compose-smoke.sh
```

完整代码分层、数据库迁移和提交规范见 [AGENTS.md](AGENTS.md)。

## 提交 Pull Request

1. 从最新 `main` 创建小而聚焦的分支，不混入无关重构。
2. 新行为需要测试或可重复的验证步骤；用户可见行为和配置变化需要同步文档。
3. 数据库结构变化必须新增连续编号、可重复执行且兼容滚动发布的迁移，不能修改已经执行的迁移。
4. 接口变化应更新 `docs/openapi.json`，并同步检查 Forge Console 的调用和生成类型。
5. 提交标题使用 `<gitmoji> type(scope): 中文描述`，具体映射见 [AGENTS.md](AGENTS.md)。
6. Pull Request 关联对应 Issue，说明影响范围、验证结果、兼容性、迁移和剩余限制。
7. CI 全部通过并完成评审后再合并。维护者可能要求拆分过大的变更。

不要提交访问令牌、Cookie、私钥、真实用户数据、公司内网地址或未获授权的第三方代码和资产。
