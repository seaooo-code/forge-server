# forge-server 镜像：API 进程（forge-server）、迁移工具（forge-migrate）、管理工具（forge-admin）和构建 worker（forge-worker）。
# 镜像里没有 git 和 Docker，worker 在这里只能处理 gitlab_ci 构建，需要执行 Docker 构建的 worker 用 Dockerfile.worker。默认启动 forge-server，设置 FORGE_ROLE=worker 时启动 forge-worker。
# 默认构建只依赖 Docker Hub 和公共 Go 模块代理；小米内部构建使用 Dockerfile.xiaomi。部署说明见 docs/deployment.md。

ARG GO_IMAGE=golang:1.25-bookworm
ARG RUNTIME_IMAGE=debian:bookworm-slim

FROM ${GO_IMAGE} AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# 静态编译，并跟随构建平台生成对应架构的二进制。
ENV CGO_ENABLED=0 GOOS=linux
RUN go build -trimpath -ldflags "-s -w" -o /out/forge-server ./cmd/forge-server \
    && go build -trimpath -ldflags "-s -w" -o /out/forge-migrate ./cmd/forge-migrate \
    && go build -trimpath -ldflags "-s -w" -o /out/forge-admin ./cmd/forge-admin \
    && go build -trimpath -ldflags "-s -w" -o /out/forge-worker ./cmd/forge-worker

FROM ${RUNTIME_IMAGE}
# ca-certificates 用于访问外部 HTTPS 服务，tzdata 提供完整时区数据，wget 用于容器就绪检查。
RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates tzdata wget \
    && groupadd --gid 10000 work \
    && useradd --uid 10000 --gid work --no-create-home --shell /usr/sbin/nologin work \
    && rm -rf /var/lib/apt/lists/*
# 迁移按相对路径 migrations/ 读取，工作目录必须包含它。
WORKDIR /app
COPY --from=build /out/forge-server /out/forge-migrate /out/forge-admin /out/forge-worker /app/
COPY migrations/ /app/migrations/
COPY docker-entrypoint.sh /app/docker-entrypoint.sh
COPY LICENSE /licenses/forge-server/LICENSE
USER work
ENV HTTP_ADDR=:8080
EXPOSE 8080
# 部署平台不能自定义启动命令时，用 FORGE_ROLE=worker 让同一个镜像启动 forge-worker。用 sh 调用，不依赖文件的可执行位。
ENTRYPOINT ["/bin/sh", "/app/docker-entrypoint.sh"]
CMD ["/app/forge-server"]
