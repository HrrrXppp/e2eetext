output "topic_arn" {
  description = "ARN of the events topic (EVENTS_TOPIC_ARN)."
  value       = aws_sns_topic.events.arn
}

output "queue_prefix" {
  description = "Prefix of the per-instance queues (WS_QUEUE_PREFIX)."
  value       = var.queue_prefix
}
