# Changelog

Forge Server 的公开版本变更记录在这里维护。平台级版本规则见 [Forge 版本与兼容策略](https://github.com/seaooo-code/forge-console/blob/main/docs/versioning.md)。

## [0.1.0] - 2026-12-31

### Added

- 提供租户、应用、模块、环境、代码源、构建适配器、存储、构建、发布、提测单和访问令牌能力。
- 支持本地管理员身份源和可选飞书 adapter，以及角色权限、审计日志和租户隔离。
- 支持 Dockerfile、构建适配器和 GitLab CI 三种构建方式，提供 Common 依赖注入、Ed25519 签名和 S3 产物存储。
- 提供客户端协议 v1、条件请求、差分补丁、启动上报、发布健康和分阶段放量。
- 发布 `linux/amd64`、`linux/arm64` 的 `forge-server:v0.1.0` 和 `forge-worker:v0.1.0` 镜像。

### Migrations

- 首次部署自动执行 `000001` 至 `000023`。
- `forge-migrate` 包含在 `forge-server:v0.1.0` 镜像中。

### Compatibility

- 与 Forge Console `v0.1.0` 协调发布。
- 客户端协议版本为 `1`。
- 完整发布说明和已知限制见 [`docs/releases/v0.1.0.md`](docs/releases/v0.1.0.md)。
