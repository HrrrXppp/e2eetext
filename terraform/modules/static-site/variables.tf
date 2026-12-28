variable "name" {
  description = "Base name for the CloudFront resources (e.g. \"e2eetext-dev\"). Cache and response-header policy names must be unique per account, so this must differ between environments."
  type        = string
}

variable "bucket_name" {
  description = "Name of the private S3 bucket that holds the built client (client/dist). Bucket names are global, so pick one that is unlikely to collide. Must match static_site_bucket_names in envs/shared so the GitHub Actions role may upload to it."
  type        = string
}

variable "aliases" {
  description = "Public hostnames served by the distribution. The first one is the primary name on the certificate. Each name also gets a www name on that certificate, and requests for the www name redirect to the name without the prefix."
  type        = list(string)

  validation {
    condition     = length(var.aliases) > 0
    error_message = "aliases must contain at least one hostname."
  }
}

variable "certificate_arn" {
  description = <<-EOT
    Existing ACM certificate ARN in us-east-1 (CloudFront only accepts
    certificates from that region). Leave empty to create a DNS-validated
    certificate for aliases. Apply then waits until it is ISSUED: add the
    CNAMEs from output certificate_dns_validation at the DNS host (this
    account has no Route 53 hosted zones).
  EOT
  type        = string
  default     = ""
}

variable "server_origin_domain" {
  description = "Public DNS name of the EC2 instance. CloudFront forwards the API, WebSocket, /health, /sitemap.xml and /robots.txt paths to it over HTTP. Not a browser DNS target."
  type        = string

  validation {
    condition     = var.server_origin_domain != ""
    error_message = "server_origin_domain must be the instance public DNS name."
  }
}

variable "server_origin_http_port" {
  description = "HTTP port on the instance that serves the API. CloudFront connects here with origin_protocol_policy http-only."
  type        = number
  default     = 8081
}

variable "ws_origin_domain" {
  description = "Public DNS name of the host that runs the separate WebSocket service (#178). When set, CloudFront forwards ws_path_patterns to it on ws_origin_http_port instead of to the server origin. Empty (default) keeps the WebSocket on the server origin, which is also the rollback."
  type        = string
  default     = ""
}

variable "ws_origin_http_port" {
  description = "HTTP port of the WebSocket service on ws_origin_domain."
  type        = number
  default     = 8082
}

variable "ws_path_patterns" {
  description = "CloudFront path patterns routed to the WebSocket service when ws_origin_domain is set. They must also be covered by server_path_patterns and are matched first."
  type        = list(string)
  default     = ["/api/v1/ws"]
}

variable "server_path_patterns" {
  description = "CloudFront path patterns forwarded to the EC2 origin with caching disabled (for example /api/*, /health, /sitemap.xml, /robots.txt). Every other path is served from S3."
  type        = list(string)
}

variable "client_version" {
  description = "Directory in the bucket that CloudFront serves the client from (the image-style tag, for example \"v0.4.1\"), set as the S3 origin path. deploy-client.yml uploads each release to its own directory; change this to the new tag and apply to switch releases. Empty serves the bucket root."
  type        = string
  default     = ""
}

variable "price_class" {
  description = "CloudFront price class."
  type        = string
  default     = "PriceClass_100"
}

variable "tags" {
  description = "Tags applied to the bucket, distribution and certificate."
  type        = map(string)
  default     = {}
}
