# Forge Server

Forge Server 是 RN Bundle 交付平台的后端服务，负责应用与模块管理、GitHub / GitLab 代码源接入、构建任务编排、S3 产物存储、发布路由与提测单，以及客户端 manifest 分发。

当前稳定版本为 [`v0.1.0`](docs/releases/v0.1.0.md)。版本变化见 [Changelog](CHANGELOG.md)，平台级兼容与升级规则见[版本与兼容策略](https://github.com/seaooo-code/forge-console/blob/main/docs/versioning.md)。

## 系统组成

```mermaid
flowchart LR
  Console["Forge Console"] -->|"Console session / REST"| API["forge-server"]
  Client["RN Client"] -->|"Bearer token / manifest"| API
  API --> PostgreSQL[(PostgreSQL)]
  API --> Feishu["飞书开放平台"]
  API --> Git["GitHub / GitLab API"]
  Git -->|"webhook"| API
  Worker["forge-worker"] --> PostgreSQL
  Worker --> Git
  Worker --> Docker["Git + Docker 或 GitLab CI"]
  Worker --> S3["S3-compatible storage"]
  API --> S3
```

仓库提供四个独立入口：

| 进程 | 职责 |
| --- | --- |
| `cmd/forge-server` | 启动 Echo HTTP API、自动迁移数据库、维护控制台会话和发布路由 |
| `cmd/forge-worker` | 从 PostgreSQL 抢占待构建任务，执行 Git、Docker 和 S3 上传 |
| `cmd/forge-migrate` | 仅执行 PostgreSQL 数据库迁移 |
| `cmd/forge-admin` | 应急重置本地账号密码，并撤销该账号的全部会话 |

## 核心能力

- 应用、成员、环境、模块管理，以及基于全局角色和应用成员的权限校验
- GitHub App 创建与安装授权、GitLab 连接、仓库搜索和 push webhook 自动构建
- RN Bundle 构建记录、执行状态和产物树管理
- S3 兼容对象存储配置与连通性检查
- 全量与比例灰度发布，以及按需求组织的提测单（成员按 userId 拿到指定分支的构建）
- 面向客户端的应用 manifest 与单文件产物下载
- 本地管理员账号、通用 session，以及可选的飞书 OAuth 登录和用户搜索
- OpenAPI 3.0 文档、健康检查和 OpenTelemetry 导出

## 本地运行

### 环境要求

- Go 1.25 或更高版本
- PostgreSQL 15 或更高版本
- 飞书开放平台应用（可选，只在启用飞书身份源时需要）
- 运行 `forge-worker` 时还需要 Git、可用的 Docker daemon 和 S3 兼容对象存储

### 准备配置

```bash
cp .env.example .env
```

默认配置连接：

```text
PostgreSQL  postgres://postgres:postgres@127.0.0.1:5432/forge_server?sslmode=disable
HTTP        http://127.0.0.1:8080
```

PostgreSQL 中需要提前创建 `forge_server` 数据库。API 启动时会连接 PostgreSQL 并执行迁移，数据库不可用会导致初始化失败。

首次启动时租户表为空，日志会打印一行 `platform not initialized` 和 `setupToken`。打开控制台进入「初始化平台」页面，填入令牌、租户信息和本地管理员账号。初始化会原子创建首个租户、本地身份和 SuperAdmin 授权，不需要飞书应用。登录后可从用户菜单修改本地用户名或密码；忘记密码时使用 `forge-admin reset-local-password`。其他租户和可选的飞书身份源在「平台 → 租户」维护。租户之间完全隔离，见 [docs/tenants.md](docs/tenants.md)。

启用飞书身份源时，飞书应用要把 `{前端地址}/login/feishu/callback`（本地是 `http://127.0.0.1:5173/login/feishu/callback`）加进重定向 URL 白名单。与本地 `forge-console` 联调时同时保持：

```dotenv
HTTP_CORS_ALLOW_ORIGINS=http://127.0.0.1:5173,http://localhost:5173
HTTP_CORS_ALLOW_CREDENTIALS=true
```

登录申请的权限固定为 `internal/infra/feishu` 里的 `OAuthScope`，每个租户的飞书应用后台都要开通：`offline_access`（「持续访问已授权数据」，没有它不返回 refresh token，登录态约 2 小时失效）、`contact:user:search`（「搜索用户」，负责人搜索；缺少时飞书返回 `99991679`）、`contact:contact.base:readonly` 和 `contact:user.email:readonly`（补全邮箱，可选，缺失时搜索结果不带邮箱）。后台新开通的权限需要用户重新授权后才生效。负责人搜索使用当前登录用户的 `user_access_token`；如需返回邮箱，还要为应用开通 `contact:user.email:readonly` 字段权限。

### 启动 API

```bash
go run ./cmd/forge-server
```

服务和 worker 启动时都会自动执行 `migrations/`。只需要手动迁移时运行：

```bash
go run ./cmd/forge-migrate
```

### 启动构建 Worker

```bash
go run ./cmd/forge-worker
```

API 与 worker 使用同一个 PostgreSQL。worker 通过 `FOR UPDATE SKIP LOCKED` 抢占任务，可以独立部署和水平扩容。

## 配置

配置来自进程环境变量。仓库根目录存在 `.env` 时会自动加载，也可显式指定其他文件：

```bash
ENV_FILE=/path/to/forge.env go run ./cmd/forge-server
```

已存在的进程环境变量优先于 dotenv 文件。完整字段与默认值见 [`.env.example`](.env.example)。

| 前缀 | 用途 |
| --- | --- |
| `APP_*` | 运行环境和优雅关闭超时 |
| `HTTP_*` | 监听地址、CORS origin、header 和 credentials |
| `FORGE_AUTH_*` | 本地账号会话有效期和会话 Cookie 的 `Secure` 属性 |
| `POSTGRES_*` | PostgreSQL DSN 和连接池；`POSTGRES_PASSWORD_COMMAND` 可选，连接前执行命令取密码 |
| `FEISHU_*` | 只剩调试开关 `FEISHU_DEBUG_LOG_SEARCH_RESPONSE`；租户在控制台维护，回调地址由前端传入，scope 写在代码里 |
| `GITHUB_*` | GitHub App、回调地址、API 与 Web 地址 |
| `FORGE_WORKER_*` | worker ID、轮询、并发、租约、退出宽限期、构建超时、工作目录、产物前缀和依赖产物注入上限（`FORGE_WORKER_DEPS_MAX_BYTES`），处理的构建方式（`FORGE_WORKER_BUILD_MODES`，启动时自动禁用当前环境不可用的 docker 构建）和 GitLab CI 构建的轮询与产物上限，扩缩容见 [worker 扩缩容](docs/worker-scaling.md) |
| `FORGE_METRICS_TOKEN` | `GET /metrics` 的可选 Bearer 令牌 |
| `OTEL_*` | OTLP trace 与 log 导出 |

## GitHub 代码源

代码源管理使用 GitHub App Manifest：

1. Forge Console 请求 manifest 并跳转 GitHub 创建 App。
2. GitHub 跳回服务端，服务端校验控制台登录、代码源管理权限和 `state`，再把 App ID、slug、private key 和 webhook secret 保存到当前租户。
3. 用户安装 GitHub App 并选择授权仓库。
4. 服务端使用 App JWT 换取 installation access token，搜索仓库或供 worker 拉取代码。

Manifest 默认申请 `Contents: Read-only` 和 `Metadata: Read-only` 仓库权限。安装 App 时必须把构建所需仓库纳入授权范围。

本地默认回调为：

```text
http://127.0.0.1:8080/api/v1/code-sources/github/manifest/callback
http://127.0.0.1:8080/api/v1/code-sources/github/install/callback
```

线上部署必须把 `GITHUB_APP_HOMEPAGE_URL`、`GITHUB_APP_MANIFEST_CALLBACK_URL`、`GITHUB_APP_INSTALL_CALLBACK_URL` 和 `GITHUB_APP_INSTALL_REDIRECT_URL` 改成公网可访问地址。

`GITHUB_APP_ID`、`GITHUB_APP_SLUG` 和 `GITHUB_APP_PRIVATE_KEY` 仅用于兼容手动创建的 GitHub App；默认流程会从数据库读取页面创建的 App 配置。

## 构建与发布链路

1. 控制台调用 `POST /api/v1/builds`，或代码托管的 push webhook 命中模块的自动构建分支，创建 `pending` 构建记录。
2. worker 通过模块绑定的代码源连接申请临时凭证（GitHub installation token 或 GitLab 令牌），按 commit 检出仓库。
3. worker 在仓库根目录执行 Dockerfile。默认从最终镜像的 `/app/dist` 导出产物；最终镜像为 `scratch` 且把 `/app/dist` 复制到根目录时，改用 `docker build --output` 导出。
4. worker 生成文件 manifest，将产物上传到环境绑定的 S3 存储，并回写构建状态和产物摘要。
5. 控制台基于成功构建创建全量或比例灰度发布，也可以把构建加入提测单；客户端携带访问令牌请求应用 manifest，服务端按「提测单 > 比例灰度 > 全量」解析每个模块的构建，规则见 [提测单](docs/test-plans.md)。

默认对象路径：

```text
rn-bundles/{应用 slug}/{模块 id}/{环境 code}/{构建记录 ID}/{dist 内相对路径}
```

模块的构建方式为 `gitlab_ci` 时，worker 不检出代码也不执行 docker，而是在代码源（GitLab）上触发 pipeline，等待 `ciJob` 对应的 job 完成后取回它的 artifacts，再走同样的校验、清单和上传。契约和部署见 [转交 GitLab CI 构建](docs/gitlab-ci-build.md)。

构建失败时优先查看构建详情中的 `workerId` 和 `errorMessage`。clone 凭证由 worker 通过代码源连接动态申请，与平台“访问令牌”不是同一套凭证。

## 公共 Quickstart 示例

仓库提供不依赖私有包源和公司基础设施的最小 [Common/Feature Quickstart](examples/quickstart/README.md)。两个示例只使用公开 Alpine 镜像，并验证 Forge 产物契约、能力声明和 Common 依赖注入。安装 Docker 和 `jq` 后可直接运行：

```bash
./scripts/quickstart-examples-smoke.sh
```

完整的代码源、构建、发布、Manifest 和下载验证由 `forge-console/deploy/quickstart-smoke.sh` 执行。

真实 React Native 交付闭环由三个独立公开仓库覆盖：

- [`forge-example-rn-common`](https://github.com/seaooo-code/forge-example-rn-common) 构建 Common 产物；
- [`forge-example-rn-feature`](https://github.com/seaooo-code/forge-example-rn-feature) 验证 Common 依赖注入并构建 Feature；
- [`forge-example-rn-client`](https://github.com/seaooo-code/forge-example-rn-client) 在 Android/iOS 验证 Manifest、验签、下载、切换、回滚、原生 runtime 加载和启动上报。

从自托管部署、模块配置、构建发布到客户端运行和公网自动验收的完整步骤见 [`forge-console/docs/public-rn-example.md`](https://github.com/seaooo-code/forge-console/blob/main/docs/public-rn-example.md)。

## 鉴权边界

| 请求类型 | 鉴权方式 |
| --- | --- |
| Forge Console 管理接口 | 本地账号或飞书登录签发的通用 session cookie，并叠加平台、租户或应用权限 |
| 客户端应用 manifest | `Authorization: Bearer <artifact-access-token>` |
| 单文件产物下载 | 控制台 session 或 artifact access token |
| Worker 拉取仓库 | GitHub App installation access token 或 GitLab 连接令牌 |

首次初始化时创建的本地管理员会获得 `SuperAdmin`。后续权限通过租户级和应用级角色授予：`SuperAdmin` 全平台生效，其余角色只在授权范围内生效。

## 部署

容器镜像、环境变量、Matrix 部署空间和健康检查配置见 [部署说明](docs/deployment.md)。`forge-server` 镜像包含 `/app/forge-migrate`，迁移工具不单独发布镜像。只处理 `gitlab_ci` 构建的 worker 可以用同一个镜像部署，需要执行 Docker 构建的 worker 使用 `Dockerfile.worker`，扩缩容机制见 [worker 扩缩容](docs/worker-scaling.md)。

## API 与健康检查

启动后可访问：

| 地址 | 说明 |
| --- | --- |
| `GET /healthz` | 进程存活检查 |
| `GET /readyz` | PostgreSQL 就绪检查 |
| `GET /metrics` | 构建队列指标（Prometheus 文本格式），见 [worker 扩缩容](docs/worker-scaling.md) |
| `GET /api/v1/ping` | API 连通性检查 |
| `GET /openapi.json` | 完整 OpenAPI 3.0 文档，可直接导入 Apifox |

业务接口统一位于 `/api/v1`。接口字段、查询参数、响应结构和状态码以运行时生成的 `/openapi.json` 为准。

仓库内 [`docs/openapi.json`](docs/openapi.json) 是同一文档的快照，供 `forge-console` 通过 `bun run gen:api` 生成接口类型。修改接口后运行以下命令更新快照：

```bash
UPDATE_OPENAPI_SNAPSHOT=1 go test ./internal/server/http -run TestOpenAPISnapshot
```

## 可观测性

OpenTelemetry 默认关闭。启用 OTLP HTTP 导出：

```dotenv
OTEL_ENABLED=true
OTEL_SERVICE_NAME=forge-server
OTEL_SERVICE_VERSION=local
OTEL_DEPLOYMENT_ENVIRONMENT=local
OTEL_EXPORTER_OTLP_ENDPOINT=http://127.0.0.1:4318
```

默认只导出请求耗时（trace），不含请求体和响应体，也不记录 `/healthz`、`/readyz` 和 `/metrics`。可使用 `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT` 和 `OTEL_EXPORTER_OTLP_LOGS_ENDPOINT` 分别覆盖 trace 与 log 地址，使用对应的 `*_HEADERS` 传递采集密钥。

启用后会采集 Echo 入站请求，以及对飞书、GitHub 和 GitLab 的出站请求。

另设 `OTEL_HTTP_LOGS_ENABLED=true` 会额外导出 `http.exchange` 日志，内容包含查询参数、header、完整请求体和响应体，产物下载的整个文件也会读进内存。日志**只按字段名脱敏**，字段名看不出敏感性的内容（例如密钥类构建变量的 `value`）会以明文导出，生产环境不要打开。

## 项目结构

```text
.
├── cmd/
│   ├── forge-server/     # HTTP API 入口
│   ├── forge-worker/     # 构建 worker 入口
│   └── forge-migrate/    # 手动数据库迁移入口
├── internal/
│   ├── app/              # 应用装配和进程生命周期
│   ├── config/           # 环境变量解析与校验
│   ├── domain/           # 领域模型、错误和规则
│   ├── infra/            # PostgreSQL、GitHub、GitLab、飞书、S3、OTel 适配
│   ├── server/http/      # Echo handler、中间件、路由和 OpenAPI
│   ├── service/          # 业务用例和仓储接口
│   └── worker/           # 任务轮询、Git、Docker 和 S3 执行器
├── migrations/           # PostgreSQL 迁移：000001 为基线，之后是增量文件
├── .env.example          # 本地配置模板
├── AGENTS.md             # 开发与分层约束
└── README.md             # 项目入口文档
```

## 验证

```bash
test -z "$(gofmt -l .)"
go build ./...
go vet ./...
go test ./...
```

公共 GitHub Actions CI 会在提交到 `main`、`v*` 标签和 Pull Request 时执行以上检查，单独校验 OpenAPI 快照，并构建默认公共镜像和 worker 镜像。检查全部通过后，`main` 上的提交会发布 `linux/amd64` 和 `linux/arm64` 的 `forge-server`、`forge-worker` 镜像到 GHCR，标签为 `main` 和 `sha-<提交哈希>`，并通知已配置的 Dokploy 环境重新部署。`vX.Y.Z` 标签会发布同名不可变版本镜像并创建 GitHub Release，但不会触发 Dokploy。只有发布任务有写入 Packages 的权限，其余任务只读；重复提交会取消同一分支或标签上仍在运行的旧任务。

目录分层与提交规范以 [`AGENTS.md`](AGENTS.md) 为准。数据库迁移规则（增量文件、自动执行、可重复执行）也在其中。

## 参与和许可

Forge Server 使用 [Apache License 2.0](LICENSE) 发布。参与贡献前请阅读 [贡献指南](CONTRIBUTING.md) 和 [行为准则](CODE_OF_CONDUCT.md)；一般问题与安全问题分别按 [支持说明](SUPPORT.md) 和 [安全策略](SECURITY.md) 提交。项目优先级和验收边界见 [Forge 路线图](https://github.com/seaooo-code/forge-console/blob/main/docs/roadmap.md)。
