#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT_DIR="$(cd "$SCRIPT_DIR/../.." && pwd)"
# shellcheck source=lib.sh
source "$SCRIPT_DIR/lib.sh"

IMAGE_TAG="${IMAGE_TAG:-latest}"
DOCKER_PLATFORM="${DOCKER_PLATFORM:-linux/amd64}"
BUILD_ARGS=()
if [[ -n "$DOCKER_PLATFORM" ]]; then
  BUILD_ARGS=(--platform "$DOCKER_PLATFORM")
fi
# Ubuntu 26 GitHub runners ship Docker 29. Its default provenance attestation
# makes ECR reject the push. Older Docker ignores the variable and has no flag.
export BUILDX_NO_DEFAULT_ATTESTATIONS=1
if docker build --help 2>/dev/null | grep -q -- '--provenance'; then
  BUILD_ARGS+=(--provenance=false)
fi

echo "Logging in to ECR: $ECR_REGISTRY"
aws ecr get-login-password --region "$AWS_REGION" \
  | docker login --username AWS --password-stdin "$ECR_REGISTRY"

SERVER_IMAGE="${ECR_REGISTRY}/e2eetext-server:${IMAGE_TAG}"
WS_IMAGE="${ECR_REGISTRY}/e2eetext-ws:${IMAGE_TAG}"

# The WebSocket service image (#178) needs its ECR repo from terraform/envs/shared.
# Fail before building anything when it is missing, so a release never ships half its images.
# The GitHub Actions push role can call DescribeImages on its repositories, not
# DescribeRepositories, so this check uses the permission that role already has.
if ! aws ecr describe-images --repository-name e2eetext-ws --region "$AWS_REGION" --max-items 1 >/dev/null; then
  echo "error: ECR repository e2eetext-ws does not exist or cannot be read (apply terraform/envs/shared)." >&2
  exit 1
fi

echo "Building server -> $SERVER_IMAGE"
docker build "${BUILD_ARGS[@]}" -f "$ROOT_DIR/server/Dockerfile" -t "$SERVER_IMAGE" "$ROOT_DIR"
docker push "$SERVER_IMAGE"

echo "Building ws -> $WS_IMAGE"
docker build "${BUILD_ARGS[@]}" -f "$ROOT_DIR/server/Dockerfile.ws" -t "$WS_IMAGE" "$ROOT_DIR"
docker push "$WS_IMAGE"

PUSHED_IMAGES=("$SERVER_IMAGE" "$WS_IMAGE")

echo ""
echo "Pushed:"
for image in "${PUSHED_IMAGES[@]}"; do
  echo "  $image"
done
echo ""
echo "On EC2, set in maintenance/ec2/.env:"
echo "  AWS_ACCOUNT_ID=$AWS_ACCOUNT_ID"
echo "  AWS_REGION=$AWS_REGION"
echo "  IMAGE_TAG=$IMAGE_TAG"
