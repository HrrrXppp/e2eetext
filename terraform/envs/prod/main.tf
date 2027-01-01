# Phase 2 of #27: prod's networking/ALB/EC2.
#
# UNLIKE dev, whether a live prod EC2/ALB/(VPC) stack already exists has
# NOT been confirmed by the repo owner as part of this issue. The README's
# "Production on AWS (single EC2 + ALB)" walkthrough only documents a
# procedure — every value in it (account ID, region, domain, VPC/subnet/SG
# IDs, ACM cert ARN) is an obvious placeholder, not a recorded real
# identifier, so the repo alone doesn't prove a prod stack has actually been
# stood up by following it.
#
# This root config is written the same way as dev (import-shaped, not
# create-fresh) because that is the safer assumption if a live prod stack
# does turn out to exist — but before running EITHER `terraform import` OR
# `terraform apply` here, first confirm which situation is real, e.g.:
#
#   aws ec2 describe-instances --filters "Name=tag:Name,Values=e2eetext-prod*"
#   aws elbv2 describe-load-balancers --names e2eetext-prod
#
# - If real resources come back: follow the same import bootstrap as dev
#   (see README.md's "Infrastructure as code (Terraform)" section) with
#   prod's real identifiers substituted in.
# - If nothing comes back: this can be applied fresh instead, same as any
#   greenfield Terraform — but get that confirmed (and get sign-off on
#   instance size/domain/ACM cert choices) before running `apply` against
#   the resources real users would hit.
#
# Heads-up from the dev audit (2026-07-26): the live dev stack diverged
# from create-alb.example.sh in almost every override this config exposes
# (ALB/TG names, idle timeout, default action, rule priorities/patterns,
# instance SGs, no instance profile). If a live prod stack exists, expect
# the same and audit it before importing — the variables below default to
# the script-shaped topology and must be overridden to match reality.

provider "aws" {
  region = var.aws_region
}

module "network" {
  source = "../../modules/network"

  vpc_id     = var.vpc_id
  subnet_ids = var.subnet_ids
}

# --- Server logs in CloudWatch (#94) ---
# Log group, retention, error metric filter, alarm and SNS topic. The EC2
# module gets the group name and its instance role is allowed to write to it.
locals {
  server_log_group_name = var.server_logs_enabled ? "/e2eetext/prod/server" : ""
}

module "server_logs" {
  source = "../../modules/server-logs"
  count  = var.server_logs_enabled ? 1 : 0

  name              = var.name_prefix
  environment       = "prod"
  log_group_name    = local.server_log_group_name
  retention_in_days = var.server_logs_retention_days
  kms_key_id        = var.server_logs_kms_key_id
  metrics_namespace = var.metrics_namespace

  alarm_enabled = var.server_logs_alarm_enabled
  alarm_email   = var.server_logs_alarm_email

  tags = var.tags
}

# ws service logs (#191): own log group, same retention and KMS key. Its error
# alarm has its own metric and notifies the server alarm's SNS topic, so one
# subscription covers both.
module "ws_logs" {
  source = "../../modules/server-logs"
  count  = var.server_logs_enabled ? 1 : 0

  name              = "${var.name_prefix}-ws"
  environment       = "prod"
  log_group_name    = "/e2eetext/prod/ws"
  retention_in_days = var.server_logs_retention_days
  kms_key_id        = var.server_logs_kms_key_id
  metrics_namespace = var.metrics_namespace

  alarm_enabled     = var.server_logs_alarm_enabled
  error_metric_name = "WsErrorLogs-prod"
  alarm_topic_arn   = var.server_logs_alarm_enabled ? module.server_logs[0].alarm_topic_arn : ""

  tags = var.tags
}

module "ec2" {
  source = "../../modules/ec2"

  name          = var.name_prefix
  ami_id        = var.ami_id
  instance_type = var.instance_type
  subnet_id     = var.ec2_subnet_id != "" ? var.ec2_subnet_id : module.network.subnet_ids[0]
  vpc_id        = module.network.vpc_id

  admin_ssh_cidr_blocks = var.admin_ssh_cidr_blocks
  key_name              = var.key_name

  # #178: CloudFront may reach the WS container's port.
  ws_service_port = var.ws_service_port

  security_group_ids          = var.ec2_security_group_ids
  create_iam_instance_profile = var.create_ec2_iam_instance_profile

  security_group_name       = var.ec2_security_group_name
  iam_role_name             = var.ec2_iam_role_name
  iam_instance_profile_name = var.ec2_iam_instance_profile_name

  manage_boot_deploy    = var.ec2_manage_boot_deploy
  boot_deploy_repo_root = var.ec2_boot_deploy_repo_root
  boot_deploy_image_tag = local.deployed_version # pinned in version.tf
  boot_deploy_start_now = var.ec2_boot_deploy_start_now

  # #37: lets the server publish WebSocketConnections to CloudWatch.
  metrics_namespace = var.metrics_namespace

  # #94: ship the server container logs to CloudWatch Logs.
  # Read from the module (not the local) so the group exists before the
  # instance role policy and the SSM association that use it.
  log_group_name = var.server_logs_enabled ? module.server_logs[0].log_group_name : ""

  # #191: the ws container logs to its own group.
  log_group_name_ws = var.server_logs_enabled ? module.ws_logs[0].log_group_name : ""

  tags = var.tags
}

# --- Separate WebSocket service events (#178, prod enablement) ---
# SNS topic plus IAM for the API (publish) and the WS container (queues,
# subscribe). The WS container shares the API host. CloudFront routes
# /api/v1/ws to it when var.ws_service_enabled is true (static_site.tf).
module "ws_events" {
  source = "../../modules/ws-events"

  environment        = "prod"
  queue_prefix       = "e2eetext-prod-ws-"
  instance_role_name = var.create_ec2_iam_instance_profile ? var.ec2_iam_role_name : ""

  tags = var.tags
}

# module.alb is gone. The next apply destroys the prod load balancer, its
# target groups, listeners, and rules. Its security group is not managed
# here and stays in the account. The us-east-2 certificate in acm.tf stays
# too; CloudFront uses the us-east-1 certificate.

# --- RDS (Phase 3 of #27) ---
# Same "live status not yet confirmed" treatment as the ec2/alb modules
# above (see this file's header) — Phase 3 was additionally implemented
# with no AWS credentials at all, so unlike dev, there isn't even
# circumstantial evidence (like dev's "ec2-rds-1" security group) here.
# Confirm whether a live prod RDS instance exists before planning/applying:
#
#   aws rds describe-db-instances --filters "Name=db-instance-id,Values=e2eetext-prod*"
#
# - If real resources come back: audit them fully (engine version, class,
#   storage, subnet/parameter groups, ...) and follow the same import
#   bootstrap as dev (README's Terraform section) with prod's real
#   identifiers substituted in.
# - If nothing comes back: `terraform apply` can create the instance fresh
#   — but get sign-off on instance class/storage/Multi-AZ choices first,
#   same as any other prod infrastructure decision.
module "rds" {
  source = "../../modules/rds"

  identifier     = var.rds_identifier
  engine_version = var.rds_engine_version
  instance_class = var.rds_instance_class

  allocated_storage = var.rds_allocated_storage
  storage_type      = var.rds_storage_type
  storage_encrypted = var.rds_storage_encrypted

  db_name           = var.rds_db_name
  app_database_name = var.rds_app_database_name
  username          = var.rds_username
  password          = var.rds_password

  vpc_id              = module.network.vpc_id
  subnet_ids          = var.rds_subnet_ids
  subnet_group_name   = var.rds_subnet_group_name
  create_subnet_group = var.rds_create_subnet_group
  security_group_ids  = var.rds_security_group_ids

  security_group_name = var.rds_security_group_name
  # See envs/dev/main.tf for why this isn't coalesce(...) — coalesce()
  # errors when ALL arguments are null/empty-string, which is exactly what
  # happens whenever module.ec2.security_group_id is null (PR #32 comment:
  # real "Fix error in terraform plan dev" failure once live tfvars were
  # configured; prod's own module.ec2 currently creates its SG so this
  # branch hasn't fired live here, but the expression is identical and just
  # as capable of erroring).
  ingress_security_group_id = var.rds_ingress_security_group_id != "" ? var.rds_ingress_security_group_id : (module.ec2.security_group_id != null ? module.ec2.security_group_id : "")
  ingress_allow_self        = var.rds_ingress_allow_self

  create_parameter_group   = var.rds_create_parameter_group
  parameter_group_name     = var.rds_parameter_group_name
  parameter_group_family   = var.rds_parameter_group_family
  enable_pg_cron           = var.rds_enable_pg_cron
  cron_database_name       = var.rds_cron_database_name
  shared_preload_libraries = var.rds_shared_preload_libraries

  multi_az                = var.rds_multi_az
  publicly_accessible     = var.rds_publicly_accessible
  backup_retention_period = var.rds_backup_retention_period
  backup_window           = var.rds_backup_window
  maintenance_window      = var.rds_maintenance_window
  deletion_protection     = var.rds_deletion_protection
  skip_final_snapshot     = var.rds_skip_final_snapshot
  copy_tags_to_snapshot   = var.rds_copy_tags_to_snapshot
  network_type            = var.rds_network_type

  iops                  = var.rds_iops
  storage_throughput    = var.rds_storage_throughput
  kms_key_id            = var.rds_kms_key_id
  max_allocated_storage = var.rds_max_allocated_storage
  ca_cert_identifier    = var.rds_ca_cert_identifier

  monitoring_interval                   = var.rds_monitoring_interval
  monitoring_role_arn                   = var.rds_monitoring_role_arn
  performance_insights_enabled          = var.rds_performance_insights_enabled
  performance_insights_kms_key_id       = var.rds_performance_insights_kms_key_id
  performance_insights_retention_period = var.rds_performance_insights_retention_period
  enabled_cloudwatch_logs_exports       = var.rds_enabled_cloudwatch_logs_exports
  cloudwatch_logs_retention_days        = var.rds_cloudwatch_logs_retention_days

  tags = var.tags
}

# The app and CloudShell 5432 rules already exist on the prod RDS group.
# Creating them again returns InvalidPermission.Duplicate. Import adopts
# them. Lookups stay outside module.rds so the import id does not cycle
# with the rule it adopts.
data "aws_security_group" "rds" {
  name   = var.rds_security_group_name
  vpc_id = module.network.vpc_id
}

import {
  to = module.rds.aws_security_group_rule.from_app[0]
  id = "${data.aws_security_group.rds.id}_ingress_tcp_5432_5432_${var.rds_ingress_security_group_id != "" ? var.rds_ingress_security_group_id : module.ec2.security_group_id}"
}

import {
  to = module.rds.aws_security_group_rule.from_self[0]
  id = "${data.aws_security_group.rds.id}_ingress_tcp_5432_5432_self"
}

# --- Metrics (#37) ---
# Scheduled Lambda publishing Messages/Chats/Users to CloudWatch. Skipped
# unless metrics_enabled is true and metrics_database_url_secret_arn is a
# Secrets Manager ARN. An empty ARN must not be planned: the Lambda IAM
# policy would send Resource "" and AWS would reject it. Also needs the
# package from lambdas/metrics/build.sh. No public endpoint.
# Dig already owns the private-DNS monitoring and secretsmanager endpoints
# in this VPC. Prod must not create a second pair (AWS rejects it) and
# instead opens the existing endpoint security group.
data "aws_security_group" "metrics_endpoints" {
  count = var.metrics_enabled && trimspace(var.metrics_database_url_secret_arn) != "" && !var.metrics_create_vpc_endpoints ? 1 : 0

  name   = var.metrics_vpc_endpoint_security_group_name
  vpc_id = module.network.vpc_id
}

check "metrics_database_secret" {
  assert {
    condition     = !var.metrics_enabled || trimspace(var.metrics_database_url_secret_arn) != ""
    error_message = "metrics_enabled is true but metrics_database_url_secret_arn is empty, so the metrics Lambda is not created. Set the Secrets Manager ARN, or set metrics_enabled = false."
  }
}

module "metrics" {
  source = "../../modules/metrics"
  count  = var.metrics_enabled && trimspace(var.metrics_database_url_secret_arn) != "" ? 1 : 0

  name        = var.name_prefix
  environment = "prod"
  namespace   = var.metrics_namespace

  lambda_zip_path         = "${path.module}/../../../lambdas/metrics/build/metrics.zip"
  database_url_secret_arn = var.metrics_database_url_secret_arn

  vpc_id     = module.network.vpc_id
  subnet_ids = length(var.metrics_subnet_ids) > 0 ? var.metrics_subnet_ids : [var.ec2_subnet_id != "" ? var.ec2_subnet_id : module.network.subnet_ids[0]]

  rds_security_group_id                   = var.metrics_rds_security_group_id != "" ? var.metrics_rds_security_group_id : (module.rds.security_group_id != null ? module.rds.security_group_id : "")
  create_vpc_endpoints                    = var.metrics_create_vpc_endpoints
  existing_vpc_endpoint_security_group_id = length(data.aws_security_group.metrics_endpoints) > 0 ? data.aws_security_group.metrics_endpoints[0].id : ""
  endpoint_ingress_security_group_ids = distinct(concat(
    var.ec2_security_group_ids,
    module.ec2.security_group_id != null ? [module.ec2.security_group_id] : [],
  ))

  tags = var.tags
}
