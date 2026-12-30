# Forge Quickstart 示例

这两个最小模块用于验证 Forge 的通用交付链路，不依赖 React Native 发行版、公司内网或私有包源。它们只使用 Docker Hub 的公开 Alpine 镜像，输出 Forge 的稳定产物契约：

```text
forge.json
ios/
  index.txt
```

- `common` 声明 `provides.commonApi = 1`。
- `feature` 声明 `requires.commonApi = 1`，并在构建时读取 Forge 注入的 Common 产物。
- 两者的 `runtimeVersion` 都是 `quickstart-v1`。

在 Forge 中绑定 `seaooo-code/forge-server` 仓库两次：

| 模块 | 类型 | Dockerfile | 构建上下文 |
| --- | --- | --- | --- |
| `quickstart-common` | Common | `examples/quickstart/common/Dockerfile` | `examples/quickstart/common` |
| `quickstart-feature` | Feature | `examples/quickstart/feature/Dockerfile` | `examples/quickstart/feature` |

先构建并发布 Common，再构建 Feature。Feature 的构建日志应出现依赖注入记录，产物 `ios/index.txt` 中也会包含 Common 的构建信息。

本地验证：

```bash
./scripts/quickstart-examples-smoke.sh
```
