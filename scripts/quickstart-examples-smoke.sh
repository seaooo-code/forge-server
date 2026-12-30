#!/usr/bin/env bash
# 验证公共 Quickstart 示例只使用公共镜像即可构建，并满足 Forge 产物契约。
set -euo pipefail

script_dir="$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)"
repo_root="$(dirname -- "$script_dir")"
common_context="$repo_root/examples/quickstart/common"
feature_context="$repo_root/examples/quickstart/feature"
work_dir="$(mktemp -d)"

cleanup() {
  rm -rf "$work_dir"
}
trap cleanup EXIT

for command_name in docker jq; do
  command -v "$command_name" >/dev/null 2>&1 || {
    echo "缺少命令 $command_name" >&2
    exit 1
  }
done

build_example() {
  local name="$1"
  local context="$2"
  local output="$work_dir/$name-output"

  mkdir -p "$output"
  docker build \
    --build-arg FORGE_BRANCH=main \
    --build-arg FORGE_BUILD_ID=quickstart-$name \
    --build-arg FORGE_COMMIT_SHA=0123456789abcdef0123456789abcdef01234567 \
    --build-arg FORGE_ENVIRONMENT=quickstart \
    --build-arg FORGE_MODULE_ID=quickstart-$name \
    --output "type=local,dest=$output" \
    "$context"

  jq -e '.runtimeVersion == "quickstart-v1"' "$output/forge.json" >/dev/null
  test -s "$output/ios/index.txt"
}

build_example common "$common_context"

feature_build_context="$work_dir/feature-context"
cp -R "$feature_context" "$feature_build_context"
mkdir -p "$feature_build_context/.forge/deps/common/quickstart-v1/ios"
cp "$work_dir/common-output/ios/index.txt" \
  "$feature_build_context/.forge/deps/common/quickstart-v1/ios/index.txt"
build_example feature "$feature_build_context"

jq -e '.provides.commonApi == 1' "$work_dir/common-output/forge.json" >/dev/null
jq -e '.requires.commonApi == 1' "$work_dir/feature-output/forge.json" >/dev/null
grep -q 'quickstart-common' "$work_dir/feature-output/ios/index.txt"

echo "验证通过：公共 Common/Feature 示例可构建，产物契约和依赖注入正常"
