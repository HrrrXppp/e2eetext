# Event fan-out for the separate WebSocket service (#178). The API publishes
# one SNS message per target user and event; every WS instance creates its own
# SQS queue at start-up (prefix below), subscribes it to this topic and deletes
# it on shutdown. The queues are not Terraform resources: they are dynamic, so
# the IAM below only allows queue management under the prefix.
#
# Payloads carry IDs and counts only (no message text, no keys), so the topic
# is not encrypted with a customer-managed KMS key.

data "aws_region" "current" {}

data "aws_caller_identity" "current" {}

locals {
  topic_name  = "e2eetext-${var.environment}-events"
  queue_arn   = "arn:aws:sqs:${data.aws_region.current.region}:${data.aws_caller_identity.current.account_id}:${var.queue_prefix}*"
  attach_role = var.instance_role_name != ""
}

resource "aws_sns_topic" "events" {
  name = local.topic_name
  tags = var.tags
}

# The API instance role may publish to this topic only.
data "aws_iam_policy_document" "publish" {
  statement {
    effect    = "Allow"
    actions   = ["sns:Publish"]
    resources = [aws_sns_topic.events.arn]
  }
}

resource "aws_iam_role_policy" "publish" {
  count = local.attach_role ? 1 : 0

  name   = "events-publish"
  role   = var.instance_role_name
  policy = data.aws_iam_policy_document.publish.json
}

# The WS service role: manage its own queues under the prefix, subscribe them
# to this topic.
data "aws_iam_policy_document" "consume" {
  statement {
    sid    = "Queues"
    effect = "Allow"
    actions = [
      "sqs:CreateQueue",
      "sqs:DeleteQueue",
      "sqs:SetQueueAttributes",
      "sqs:GetQueueAttributes",
      "sqs:ReceiveMessage",
      "sqs:DeleteMessage",
      "sqs:TagQueue",
    ]
    resources = [local.queue_arn]
  }

  statement {
    sid       = "Subscriptions"
    effect    = "Allow"
    actions   = ["sns:Subscribe", "sns:Unsubscribe"]
    resources = [aws_sns_topic.events.arn]
  }
}

resource "aws_iam_role_policy" "consume" {
  count = local.attach_role ? 1 : 0

  name   = "ws-consume"
  role   = var.instance_role_name
  policy = data.aws_iam_policy_document.consume.json
}
