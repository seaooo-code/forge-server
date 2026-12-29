#!/usr/bin/env bash
# 验证 Dockerfile.worker 构建出的镜像能通过宿主机 Docker 执行构建并取回产物。
# 覆盖 worker 使用的两条导出路径（--output，以及 create + cp）和密钥变量。用法：scripts/worker-image-smoke.sh <镜像>
set -euo pipefail

image="${1:?用法：scripts/worker-image-smoke.sh <镜像>}"

docker run --rm -i --volume /var/run/docker.sock:/var/run/docker.sock --entrypoint sh "$image" -s <<'SCRIPT'
set -eu
test -x /app/forge-worker
test -f /app/migrations/000001_init_schema.sql
git --version
docker version --format 'docker daemon {{.Server.Version}}'

# 工作目录只存在于 worker 容器里，构建上下文和产物必须由 docker CLI 经 socket 传输。
work="$(mktemp -d)"
tag="forge-worker-smoke:$$"
trap 'docker image rm -f "$tag" >/dev/null 2>&1 || true; rm -rf "$work"' EXIT
mkdir "$work/repo" "$work/output" "$work/copied"
echo forge-smoke > "$work/repo/bundle.txt"
cat > "$work/repo/Dockerfile" <<'DOCKERFILE'
FROM busybox:1.37 AS build
COPY bundle.txt /app/dist/bundle.txt
RUN --mount=type=secret,id=TOKEN test "$(cat /run/secrets/TOKEN)" = smoke-secret
FROM scratch AS output
COPY --from=build /app/dist/ /
FROM build
DOCKERFILE

export DOCKER_BUILDKIT=1 FORGE_BUILD_SECRET_TOKEN=smoke-secret
docker build --progress plain --secret id=TOKEN,env=FORGE_BUILD_SECRET_TOKEN \
  --target output --output "type=local,dest=$work/output" "$work/repo"
grep -qx forge-smoke "$work/output/bundle.txt"

docker build --progress plain --secret id=TOKEN,env=FORGE_BUILD_SECRET_TOKEN --tag "$tag" "$work/repo"
container="$(docker create "$tag")"
docker cp "$container:/app/dist/." "$work/copied"
docker rm -f "$container" >/dev/null
grep -qx forge-smoke "$work/copied/bundle.txt"
echo "验证通过：worker 镜像可以执行 Docker 构建并取回产物"
SCRIPT
