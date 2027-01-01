variable "name" {
  description = "Name prefix (e.g. \"e2eetext-prod\"). Used for the alarm and SNS topic names."
  type        = string
}

variable "environment" {
  description = "Environment label used in the log group name and the CloudWatch Environment dimension (\"dev\" or \"prod\")."
  type        = string
}

variable "log_group_name" {
  description = "Log group the server container ships to. Empty (default) uses /e2eetext/<environment>/server."
  type        = string
  default     = ""
}

variable "retention_in_days" {
  description = "How long server logs are kept. Short on purpose: the app is end-to-end encrypted and logs should not outlive their usefulness. Must be a value CloudWatch Logs accepts."
  type        = number
  default     = 30
}

variable "kms_key_id" {
  description = "Optional KMS key ARN to encrypt the log group. Empty uses the CloudWatch Logs default encryption. The key policy must allow the logs service."
  type        = string
  default     = ""
}

variable "metrics_namespace" {
  description = "CloudWatch namespace for the error-count metric the alarm watches (same namespace the app metrics use)."
  type        = string
  default     = "E2EEText/Messenger"
}

variable "alarm_enabled" {
  description = "Create the metric filter on error-level log lines, the alarm and the SNS topic (#94)."
  type        = bool
  default     = true
}

variable "alarm_threshold" {
  description = "The alarm fires when this many error-level lines occur within one evaluation period."
  type        = number
  default     = 1
}

variable "alarm_period_seconds" {
  description = "Length of one alarm evaluation period in seconds (multiple of 60)."
  type        = number
  default     = 300
}

variable "alarm_email" {
  description = "Optional email address subscribed to the alarm topic. AWS sends a confirmation message that must be accepted before alerts arrive. Empty creates the topic with no subscriber (subscribe out of band)."
  type        = string
  default     = ""
}

variable "error_metric_name" {
  description = "Name of the error-count metric. Empty (default) uses ServerErrorLogs-<environment>. Set it when a second group in the same environment has its own alarm, so the two do not share a metric."
  type        = string
  default     = ""
}

variable "alarm_topic_arn" {
  description = "Existing SNS topic the alarm notifies. Empty (default) creates a topic. When set, no topic or email subscription is created here."
  type        = string
  default     = ""
  nullable    = false
}

variable "tags" {
  description = "Tags applied to the log group, alarm and SNS topic."
  type        = map(string)
  default     = {}
}
