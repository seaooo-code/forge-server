FROM alpine:3.22 AS build

ARG FORGE_BRANCH
ARG FORGE_BUILD_ID
ARG FORGE_COMMIT_SHA
ARG FORGE_ENVIRONMENT
ARG FORGE_MODULE_ID

RUN mkdir -p /out/ios \
    && printf '%s\n' '{"runtimeVersion":"quickstart-v1","provides":{"commonApi":1}}' > /out/forge.json \
    && printf 'quickstart-common module=%s environment=%s branch=%s commit=%s build=%s\n' \
        "$FORGE_MODULE_ID" "$FORGE_ENVIRONMENT" "$FORGE_BRANCH" "$FORGE_COMMIT_SHA" "$FORGE_BUILD_ID" \
        > /out/ios/index.txt

FROM scratch
COPY --from=build /out/ /
