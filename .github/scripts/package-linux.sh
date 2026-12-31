#!/usr/bin/env bash
# Shared by distribution and measurement on native Linux hosts.
export ALPINE_IMAGE=alpine:3.23.8@sha256:469c9ea410b9215eaee7976ba6c0639039b444be8e5d638f7abbada189971eb2
set -euo pipefail
mkdir out
docker run --rm --workdir /src --volume "$GITHUB_WORKSPACE:/src:ro" \
  --volume "$GITHUB_WORKSPACE/out:/out" \
  --env ALPINE_IMAGE --env SOURCE_DATE_EPOCH --env GITHUB_SHA --env TUNA_TARGET --env TUNA_VERSION \
  "$ALPINE_IMAGE" sh -ec '
    apk add --no-cache clang21=21.1.2-r2 lld21=21.1.2-r1 compiler-rt=21.1.2-r0 \
      binutils=2.45.1-r0 musl=1.2.5-r25 musl-dev=1.2.5-r25 gcc=15.2.0-r2 \
      cmake=4.1.3-r0 samurai=1.2-r7 python3=3.12.16-r0
    python3 packaging/distribution.py build /out
  '
