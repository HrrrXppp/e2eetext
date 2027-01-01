#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
ENV_FILE="${ENV_FILE:-$ROOT_DIR/maintenance/ec2/.env}"
COMPOSE_FILE="$ROOT_DIR/maintenance/ec2/docker-compose.yml"
COMPOSE_CLOUDWATCH_FILE="$ROOT_DIR/maintenance/ec2/docker-compose.cloudwatch.yml"
COMPOSE_CLOUDWATCH_WS_FILE="$ROOT_DIR/maintenance/ec2/docker-compose.cloudwatch-ws.yml"
CONFIG_FILE="$ROOT_DIR/maintenance/ec2/config/config.json"
INSTANCE_CONFIG_FILE="$ROOT_DIR/maintenance/ec2/config/instance.json"
LEGACY_CONFIG="$ROOT_DIR/server/config.json"

# IaC pin (Terraform SSM). Compose prefers an already-exported shell IMAGE_TAG
# over --env-file, and `source .env` keeps IMAGE_TAG exported when systemd
# EnvironmentFile set it — so .env's `latest` can clobber the pin. compose()
# unsets IMAGE_TAG and loads override last so the pin wins.
DEPLOY_ENV_OVERRIDE="${E2EETEXT_DEPLOY_ENV:-/etc/e2eetext/deploy.env}"

compose() {
  local -a env_files=(--env-file "$ENV_FILE")
  if [[ -f "$DEPLOY_ENV_OVERRIDE" ]]; then
    # Later --env-file wins for duplicate keys (Compose v2).
    env_files+=(--env-file "$DEPLOY_ENV_OVERRIDE")
  fi
  local -a compose_files=(-f "$COMPOSE_FILE")
  # #94: ship server logs to CloudWatch Logs only when a log group is set.
  if [[ -n "${CLOUDWATCH_LOGS_GROUP:-}" && -f "$COMPOSE_CLOUDWATCH_FILE" ]]; then
    compose_files+=(-f "$COMPOSE_CLOUDWATCH_FILE")
  fi
  # #191: the ws container has its own log group. Only when the base compose
  # file defines ws: on an older checkout the overlay would otherwise declare
  # an incomplete ws service.
  if [[ -n "${CLOUDWATCH_LOGS_GROUP_WS:-}" && -f "$COMPOSE_CLOUDWATCH_WS_FILE" ]] \
    && grep -q '^  ws:' "$COMPOSE_FILE"; then
    compose_files+=(-f "$COMPOSE_CLOUDWATCH_WS_FILE")
  fi
  # -u IMAGE_TAG: do not let a stale exported shell value override env-files.
  env -u IMAGE_TAG docker compose "${env_files[@]}" "${compose_files[@]}" "$@"
}

require_env() {
  # shellcheck source=/dev/null
  source "$ENV_FILE"

  # Optional IaC / ops override. Applied after .env so overlapping keys win.
  if [[ -f "$DEPLOY_ENV_OVERRIDE" ]]; then
    # shellcheck source=/dev/null
    set -a
    source "$DEPLOY_ENV_OVERRIDE"
    set +a
  fi

  local missing=0
  for key in DATABASE_URL AWS_ACCOUNT_ID AWS_REGION IMAGE_TAG; do
    if [[ -z "${!key:-}" ]]; then
      echo "Missing $key (set in $ENV_FILE or $DEPLOY_ENV_OVERRIDE)" >&2
      missing=1
    fi
  done
  if [[ "$missing" -ne 0 ]]; then
    exit 1
  fi

  echo "Using IMAGE_TAG=$IMAGE_TAG"

  # #178: start the separate WebSocket service only when its topic and queue
  # prefix are configured. Otherwise the stack is exactly the server container.
  if [[ -n "${EVENTS_TOPIC_ARN:-}" && -n "${WS_QUEUE_PREFIX:-}" ]]; then
    export COMPOSE_PROFILES="${COMPOSE_PROFILES:+$COMPOSE_PROFILES,}ws"
    echo "WebSocket service enabled (profile ws)"
  fi
}

preflight() {
  if [[ ! -f "$ENV_FILE" ]]; then
    echo "Missing $ENV_FILE — copy from .env.example and edit." >&2
    exit 1
  fi

  require_env

  if [[ -d "$LEGACY_CONFIG" ]]; then
    echo "Found a directory at $LEGACY_CONFIG (Docker created it when the file was missing)." >&2
    echo "Remove it: rm -rf $LEGACY_CONFIG" >&2
    exit 1
  fi

  if [[ ! -f "$CONFIG_FILE" ]]; then
    echo "Missing $CONFIG_FILE" >&2
    echo "Run: cp maintenance/ec2/config/config.example.json maintenance/ec2/config/config.json" >&2
    echo "Then add your Google OAuth client_id and client_secret." >&2
    exit 1
  fi

  if [[ ! -f "$INSTANCE_CONFIG_FILE" ]]; then
    echo "Missing $INSTANCE_CONFIG_FILE" >&2
    echo "Production: cp maintenance/ec2/config/instance.production.example.json maintenance/ec2/config/instance.json" >&2
    echo "Development: cp maintenance/ec2/config/instance.development.example.json maintenance/ec2/config/instance.json" >&2
    exit 1
  fi

  if ! command -v aws >/dev/null 2>&1; then
    echo "AWS CLI is required on EC2 to log in to ECR." >&2
    exit 1
  fi

  if ! command -v docker >/dev/null 2>&1; then
    echo "Docker is required." >&2
    exit 1
  fi
}

show_server_logs() {
  echo ""
  echo "=== server logs (last 80 lines) ==="
  compose logs --no-color --tail=80 server || true
  echo ""
  echo "=== container status ==="
  compose ps -a || true
}

wait_for_ws() {
  # 48 x 5 s = 240 s: covers the 60 s container start period plus a slow first SQS subscribe.
  local attempts=48
  local i id health

  id="$(compose ps -q ws || true)"
  [[ -z "$id" ]] && return 0
  for ((i = 1; i <= attempts; i++)); do
    health="$(docker inspect --format='{{if .State.Health}}{{.State.Health.Status}}{{else}}none{{end}}' "$id")"
    if [[ "$health" == "healthy" ]]; then
      echo "WebSocket service is ready."
      return 0
    fi
    sleep 5
  done
  echo "WebSocket service did not become ready (CloudFront only routes to it when Terraform enables ws_service_enabled)." >&2
  compose logs --no-color --tail=80 ws || true
  return 1
}

wait_for_server() {
  local attempts=60
  local i id status health

  for ((i = 1; i <= attempts; i++)); do
    id="$(compose ps -q server || true)"
    if [[ -z "$id" ]]; then
      echo "Server container is missing." >&2
      show_server_logs
      return 1
    fi

    status="$(docker inspect --format='{{.State.Status}}' "$id")"
    if [[ "$status" != "running" ]]; then
      echo "Server container status: $status" >&2
      show_server_logs
      return 1
    fi

    health="$(docker inspect --format='{{if .State.Health}}{{.State.Health.Status}}{{else}}none{{end}}' "$id")"
    case "$health" in
      healthy)
        echo "Server is healthy."
        return 0
        ;;
      unhealthy)
        echo "Server health check failed." >&2
        show_server_logs
        return 1
        ;;
    esac

    sleep 5
  done

  echo "Server did not become healthy within $((attempts * 5)) seconds." >&2
  show_server_logs
  return 1
}

preflight

bash "$ROOT_DIR/maintenance/ec2/ecr-login.sh"

compose pull
# --remove-orphans drops the client container left from older compose files.
if ! compose up -d --remove-orphans; then
  show_server_logs
  exit 1
fi

if ! wait_for_server; then
  echo ""
  echo "Common fixes:"
  echo "  1. DATABASE_URL — RDS host, user, password, sslmode=require"
  echo "  2. RDS security group — allow TCP 5432 from this EC2 security group"
  echo "  3. maintenance/ec2/config/config.json — valid OAuth JSON"
  echo "  4. ECR image — build with DOCKER_PLATFORM=linux/amd64 on Apple Silicon"
  exit 1
fi

if ! wait_for_ws; then
  exit 1
fi

echo "Deployed. Check:"
if [[ -f "$DEPLOY_ENV_OVERRIDE" ]]; then
  echo "  docker compose --env-file $ENV_FILE --env-file $DEPLOY_ENV_OVERRIDE -f $COMPOSE_FILE ps"
else
  echo "  docker compose --env-file $ENV_FILE -f $COMPOSE_FILE ps"
fi
