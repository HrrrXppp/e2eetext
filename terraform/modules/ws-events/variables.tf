variable "environment" {
  description = "Environment name (dev or prod). Names the topic e2eetext-{environment}-events."
  type        = string
}

variable "queue_prefix" {
  description = "Prefix of the per-instance SQS queues the WS service creates (WS_QUEUE_PREFIX), for example e2eetext-dev-ws-."
  type        = string
}

variable "instance_role_name" {
  description = "Name of the EC2 instance role (API and WS containers share the host) that gets the publish and consume policies. Empty attaches nothing."
  type        = string
  default     = ""
}

variable "tags" {
  description = "Tags applied to the topic."
  type        = map(string)
  default     = {}
}
