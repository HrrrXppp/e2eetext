variable "name" {
  description = "Name tag for the EC2 instance (e.g. \"e2eetext-dev\"). Leave empty to set no Name tag — required for a zero-diff import of the live dev instance, which is untagged."
  type        = string
  default     = ""
}

variable "ami_id" {
  description = <<-EOT
    AMI ID of the live instance. No default: guessing a "latest Amazon
    Linux 2023" AMI here would drift from whatever the real instance
    actually runs and force a replace on `apply`. Get the real value with
    `aws ec2 describe-instances --instance-ids <id> --query
    'Reservations[0].Instances[0].ImageId'` before importing.
  EOT
  type        = string
}

variable "instance_type" {
  description = "Instance type of the live instance (e.g. t3.small per the README's minimum). Must match exactly for a zero-diff import."
  type        = string
}

variable "subnet_id" {
  description = "Subnet ID the instance is launched in (module.network's output, or the specific real subnet ID for import)."
  type        = string
}

variable "vpc_id" {
  description = "VPC ID for the instance's security group (module.network's output)."
  type        = string
}

variable "admin_ssh_cidr_blocks" {
  description = "CIDR blocks allowed to SSH (port 22) to the instance. Leave empty to omit the SSH ingress rule entirely (e.g. if access is via SSM Session Manager instead)."
  type        = list(string)
  default     = []
}

variable "key_name" {
  description = "EC2 key pair name for SSH access. Leave empty if none is attached (e.g. SSM-only access)."
  type        = string
  default     = ""
}

variable "security_group_ids" {
  description = <<-EOT
    Pre-existing security group IDs to attach to the instance instead of
    creating one. Leave empty (default) to have this module create its own
    SG (named var.security_group_name, SSH only). Port 8081 is a second
    group this module always creates, allowing CloudFront only.
    Set to the instance's real, live security groups when importing an
    instance whose SGs were made by hand — swapping them for a module-made
    SG is an in-place update but a real firewall change (e.g. detaching a
    live ec2-rds-* group can cut RDS connectivity).
  EOT
  type        = list(string)
  default     = []
}

variable "create_iam_instance_profile" {
  description = <<-EOT
    Whether to create the IAM role + instance profile (with
    AmazonEC2ContainerRegistryReadOnly) and attach it to the instance. Set
    false when importing a live instance that runs without any instance
    profile (true of the live dev instance) so the import stays zero-diff;
    flip to true later to migrate to the README's documented ECR-pull
    setup.
  EOT
  type        = bool
  default     = true
}

variable "security_group_name" {
  description = "Name of the instance's security group. Must match the live security group's name for a zero-diff import."
  type        = string
}

variable "iam_role_name" {
  description = "Name of the IAM role backing the instance profile. Must match the live role's name for a zero-diff import."
  type        = string
}

variable "iam_instance_profile_name" {
  description = "Name of the IAM instance profile attached to the instance. Must match the live instance profile's name for a zero-diff import."
  type        = string
}

variable "metrics_namespace" {
  description = "CloudWatch namespace the server publishes its WebSocketConnections metric to (#37). When non-empty and the module creates the IAM role, the role gets cloudwatch:PutMetricData restricted to this namespace. Leave empty to grant nothing."
  type        = string
  default     = ""
}

variable "log_group_name" {
  description = "CloudWatch Logs group the server container ships its logs to (#94). When non-empty, boot deploy writes CLOUDWATCH_LOGS_GROUP into /etc/e2eetext/deploy.env so deploy.sh adds the awslogs compose overlay. Leave empty to keep Docker's default json-file driver. The group itself is created by the server-logs module. When the module also creates the IAM role, the role gets logs:CreateLogStream and logs:PutLogEvents on this group only."
  type        = string
  default     = ""
}

variable "log_group_name_ws" {
  description = "CloudWatch Logs group the ws container ships its logs to (#191). When non-empty, boot deploy writes CLOUDWATCH_LOGS_GROUP_WS into /etc/e2eetext/deploy.env so deploy.sh adds the ws awslogs overlay, and the instance role (when the module creates it) gets logs:CreateLogStream and logs:PutLogEvents on this group. Leave empty to keep json-file for ws. The group itself is created by the server-logs module."
  type        = string
  default     = ""
}

variable "tags" {
  description = "Tags applied to the instance, security group, and IAM role/instance profile."
  type        = map(string)
  default     = {}
}

variable "manage_boot_deploy" {
  description = <<-EOT
    When true, manage a systemd unit that on every boot runs deploy.sh
    (ECR login, compose pull if needed, compose up). The install script
    also installs Docker, git, and the AWS CLI when missing, and clones
    boot_deploy_repo_url when the checkout is missing. Applied to the
    instance via SSM Association (and as user_data on first launch for
    greenfield). Requires create_iam_instance_profile=true so the instance
    can pull from ECR and the SSM agent can run the association.
    envs/dev and envs/prod default this to true.
  EOT
  type        = bool
  default     = false
}

variable "boot_deploy_repo_root" {
  description = "Absolute path to the e2eetext git checkout on the instance (WorkingDirectory for the boot unit). Cloned here when the directory is not already a git checkout."
  type        = string
  default     = "/home/ec2-user/e2eetext"
}

variable "boot_deploy_repo_url" {
  description = "Git URL cloned into boot_deploy_repo_root when that path is not already a checkout. Public HTTPS only — do not embed a token."
  type        = string
  default     = "https://github.com/HrrrXppp/e2eetext.git"
}

variable "boot_deploy_repo_branch" {
  description = "Branch passed to git clone --branch for a missing checkout."
  type        = string
  default     = "main"
}

variable "boot_deploy_image_tag" {
  description = <<-EOT
    ECR tag for the server container. Passed as the ImageTag association
    parameter and written to /etc/e2eetext/deploy.env. Changing it updates
    the association, which pulls the tag. Required when manage_boot_deploy
    is true. Dig/prod pin this in envs/*/version.tf (committed), the same
    string CloudFront uses for the client directory.
  EOT
  type        = string
  default     = ""
}

variable "boot_deploy_start_now" {
  description = "When manage_boot_deploy is true, also systemctl restart the unit when the SSM association runs (deploy immediately, not only on next boot)."
  type        = bool
  default     = true
}

variable "ws_service_port" {
  description = "Host port of the separate WebSocket service (#178). When non-zero a second CloudFront-only security group allows this TCP port from the CloudFront origin-facing prefix list. A second prefix-list rule does not fit in the 8081 group under the default 60-rule quota. 0 (default) opens nothing."
  type        = number
  default     = 0
}
