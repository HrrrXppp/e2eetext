# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

Release version is defined in `[VERSION](./VERSION)`.

On branches that are not yet merged to `main`, use `NEXT RELEASE` as the changelog heading. When a release is cut, add a dated semver section from `VERSION` under `NEXT RELEASE` and leave `NEXT RELEASE` in place for later changes.

## [NEXT RELEASE]

### Added

#### Tooling & deployment

- ws service logs go to CloudWatch (#191): new overlay `maintenance/ec2/docker-compose.cloudwatch-ws.yml`, `CLOUDWATCH_LOGS_GROUP_WS`, a `/e2eetext/<env>/ws` log group (`ws_logs` module in `envs/dev` and `envs/prod`), and `log_group_name_ws` on `terraform/modules/ec2` (boot deploy variable and instance role permission).
- ws error alarm (#191): `ws_logs` has its own `{ $.level = "ERROR" }` filter and alarm (metric `WsErrorLogs-<env>`) that notifies the server alarm topic; `terraform/modules/server-logs` gains `error_metric_name` and `alarm_topic_arn`.
- `deploy.sh` and boot deploy add the ws overlay only when the checkout's `docker-compose.yml` defines `ws`.

### Changed

#### Server

- The request logger no longer logs `/ready` (any method) when the status is 200; non-200 responses are still logged on every call (#191).

## [0.5.18](https://github.com/HrrrXppp/e2eetext/compare/main...HEAD) - 2027-01-01

### Removed

#### Server

- Step 5 of #178: the in-process WebSocket hub is gone from the API. `GET /api/v1/ws` no longer exists on the API (the separate WebSocket service serves it; CloudFront routes the path there with `ws_service_enabled = true`), `ws.MultiPublisher` and the hub's event methods are removed, and the API publishes events only to SNS. Without `EVENTS_TOPIC_ARN` (local development) events are dropped by `ws.NopPublisher`. The API's CloudWatch publisher now reports only `RealtimeEventsPublished` and `RealtimeEventsFailed`; `WebSocketConnections` and `RealtimeFramesDelivered` come from the WebSocket service.

### Changed

#### Tooling & deployment

- The Playwright e2e suite now requires `E2E_LOCALSTACK_URL` and always runs the WebSocket service. The Go integration suite points the API at a fake SNS endpoint and reads events from it instead of dialing a socket.
- Terraform `ws_service_enabled` descriptions and examples no longer offer a rollback to the in-process hub.

## [0.5.17](https://github.com/HrrrXppp/e2eetext/compare/main...HEAD) - 2027-01-01

### Added

#### Tooling & deployment

- Part 2 of the prod enablement for #178: the Playwright e2e suite can run the separate WebSocket service against localstack (SNS and SQS). With `E2E_LOCALSTACK_URL` set, `client/e2e/global-setup.ts` creates the topic, starts `cmd/ws`, gives the API `EVENTS_TOPIC_ARN`, and `vite.config.ts` proxies `/api/v1/ws` to it (`E2E_WS_TARGET`). The golden-path spec asserts a realtime frame arrives and that the ws service's request log shows the socket upgrade. The e2e workflow starts localstack and sets the variable.
- Dig and prod deployed version pins are `v0.5.17`

## [0.5.16](https://github.com/HrrrXppp/e2eetext/compare/main...HEAD) - 2026-12-31

### Added

#### Tooling & deployment

- Prod enablement for the separate WebSocket service (#178): `terraform/envs/prod` uses the `ws-events` module (topic `e2eetext-prod-events`, queue prefix `e2eetext-prod-ws-`), adds `ws_service_enabled` (default `false`) and `ws_service_port`, and outputs `events_topic_arn` and `ws_queue_prefix`. Nothing routes to the new service until `ws_service_enabled = true` is applied (see README for the rollout order).
- Dig and prod deployed version pins are `v0.5.16`

## [0.5.15](https://github.com/HrrrXppp/e2eetext/compare/main...HEAD) - 2026-12-29

### Added

#### Tooling & deployment

- Separate WebSocket service, step 4 of #178: `maintenance/ec2/docker-compose.yml` has a `ws` service (compose profile `ws`, host port 8082) that `deploy.sh` starts when `EVENTS_TOPIC_ARN` and `WS_QUEUE_PREFIX` are set. Dev Terraform has `ws_service_enabled` (default `false`) to route CloudFront `/api/v1/ws` to it; prod is unchanged. The instance checkout and env keys must be updated by hand before enabling it (see README).

### Fixed

#### Tooling & deployment

- Dev Terraform no longer adds TCP 8082 to `dev-ec2-cf-origin`. That group's CloudFront prefix-list rule already uses 52 of the 60 inbound-rule slots, so apply failed with `RulesPerSecurityGroupLimitExceeded`. Port 8082 is opened on a second group, `<name>-cf-origin-ws`.
- CloudFront now forwards `CloudFront-Forwarded-Proto` to the origin (origin request policy `Managed-AllViewerAndCloudFrontHeaders-2022-06` on the API and WebSocket behaviors). Rollout needs both a server image containing the Go change and a `terraform apply` on dev and prod.
- Dig and prod deployed version pins are `v0.5.15`

#### Server

- OAuth callback URLs and `Secure` cookies use `CloudFront-Forwarded-Proto` (preferred over `X-Forwarded-Proto`, which CloudFront may not deliver), so Google login behind CloudFront sends an `https://` callback instead of `http://` (#185). `X-Forwarded-Proto` is used only when `CloudFront-Forwarded-Proto` is absent (local Vite).

## [0.5.14](https://github.com/HrrrXppp/e2eetext/compare/main...HEAD) - 2026-12-27

### Added

#### Server

- Separate WebSocket service, step 3 of #178: with `EVENTS_TOPIC_ARN` set the API publishes every realtime event to the in-process hub and to SNS (`ws.MultiPublisher`); unset keeps the old behavior. New CloudWatch counters `RealtimeFramesDelivered`, `RealtimeEventsPublished` and `RealtimeEventsFailed` (per-minute increase per node) to compare the two paths. The API drains queued SNS events on shutdown.

#### Tooling & deployment

- Dig and prod deployed version pins are `v0.5.14`

## [0.5.13](https://github.com/HrrrXppp/e2eetext/compare/main...HEAD) - 2026-12-25

### Added

#### Server

- Separate WebSocket service, step 2 of #178: `server/cmd/ws` (image `e2eetext-ws`) receives realtime events from an SNS topic through a per-instance SQS queue and serves sockets after asking the main service to validate the client token (`WS_API_URL`). New `ws.SNSPublisher` and `GET /api/v1/ws/auth`. The API does not publish to SNS yet and the client still uses `/api/v1/ws`. The WS handshake rate limit is `rate_limits.ws` in the JSON file at `CONFIG_PATH`, the same file and key as the main service (`maintenance/ec2/config/config.example.json`). The SNS publisher settings (`EVENTS_PUBLISH_*`) are read from the environment.

#### Tooling & deployment

- Terraform module `ws-events` (SNS topic and IAM, dev only) and the `e2eetext-ws` ECR repository; `build-and-push.sh` builds and pushes the ws image and fails early when the repository does not exist.
- Dig and prod deployed version pins are `v0.5.13`

### Changed

#### Server

- Chat and message handlers publish realtime events through `ws.EventPublisher`. The in-process hub still delivers those events, so client behavior is unchanged (#178).

### Fixed

#### Tooling & deployment

- `build-and-push.sh` checks that `e2eetext-ws` is readable with `ecr:DescribeImages`, which the GitHub Actions push role already has. The previous `DescribeRepositories` check failed in CI even after the repository existed.

## [0.5.12](https://github.com/HrrrXppp/e2eetext/compare/main...HEAD) - 2026-12-20

### Added

#### Server

- `DELETE /api/v1/chat/{nodeId}/{localId}/members/{userNodeId}/{userLocalId}` now also lets any member leave a chat by removing themselves (previously self-removal was a `400`). The last admin cannot leave while other members remain, and the last remaining member cannot leave; both get `400`. Removals lock the chat's membership rows, so two simultaneous leaves cannot empty the chat. The leaver's own connections receive `chat.removed` (#14).
- Key rotation after a member leaves or is removed. Removing a member flags the chat (`chats.key_rotation_needed`, migration 000010), `GET /api/v1/chat/{nodeId}/{localId}/key-wraps` returns `rotation_required`, and adding a key version (or members) clears it. Adding a key version or members locks the chat's membership rows and rejects wraps that no longer match the members (`409`), so a member who leaves mid-rotation cannot keep a wrap (#14).

#### Client

- A **Leave chat** button in Chat Settings, with a confirm prompt and the server's refusal message when leaving is not allowed (#14).
- The next send after a member left or was removed adds a new chat key version wrapped only for the remaining members, so the departed member cannot read new messages. A failed upload blocks the send (#14).

#### Tooling & deployment

- Dig and prod deployed version pins are `v0.5.12`

## [0.5.11](https://github.com/HrrrXppp/e2eetext/compare/main...HEAD) - 2026-12-06

### Fixed

#### Server

- `HEAD /health` follows the same logging rule as `GET /health`: the server logs it only when the returned status changes (#170).

#### Tooling & deployment

- Dig and prod deployed version pins are `v0.5.11`

## [0.5.10](https://github.com/HrrrXppp/e2eetext/compare/main...HEAD) - 2026-12-06

### Added

#### Client

- Chat admins can add one or more users to an existing chat (#13). `POST /api/v1/chat/{nodeId}/{localId}/members` adds the whole batch in one transaction together with one new chat key version wrapped for every current member and every new user, so new members cannot read earlier messages. New users get a live `chat.added` event. The chat settings dialog has an Add members button that uses the member search in multi-select mode.

### Changed

#### Server

- `GET /health` is no longer logged on every probe (#170). The server logs one `health state changed` line when the returned status changes, and one baseline line (`from=none`) at the first probe after startup. Each line carries the running `version`, so a restart on a new version is visible. Other requests are logged as before.

### Fixed

#### Client

- The Add members controls in chat settings are spaced apart, and a long pending name is truncated (#13).

#### Tooling & deployment

- Dig and prod deployed version pins are `v0.5.10`

## [0.5.9](https://github.com/HrrrXppp/e2eetext/compare/main...HEAD) - 2026-11-28

### Added

#### Tooling & deployment

- Production server logs go to CloudWatch Logs (`/e2eetext/<env>/server`, 30 days retention) through Docker's `awslogs` driver, enabled by `CLOUDWATCH_LOGS_GROUP` and written by the Terraform boot deploy. Prod is on by default. Dev is opt-in (`server_logs_enabled`).
- An alarm on error-level server log lines notifies an SNS topic, with an optional email subscriber (`server_logs_alarm_email`).
- Prod exports the RDS `postgresql` and `upgrade` logs to CloudWatch with 30 days retention. Apply this as its own reviewed change, since it modifies the live instance.
- The Terraform plan role may read CloudWatch alarms, metric filters, and SNS topics. Apply `envs/shared` to pick this up.
- Dig and prod deployed version pins are `v0.5.9`

### Changed

#### Server

- WebSocket connect and disconnect log lines no longer include the OIDC subject and provider, only the internal user ID.

## [0.5.8](https://github.com/HrrrXppp/e2eetext/compare/main...HEAD) - 2026-11-15

### Fixed

#### Tooling & deployment

- The server image push omits the Docker provenance attestation that GitHub's Ubuntu 26 runners attach by default.
- The GitHub Actions ECR role can `ecr:BatchGetImage` and `ecr:GetDownloadUrlForLayer`. Docker 29 checks the manifest with HEAD before the push, and ECR answers 403 without those actions.
- The image build turns off Docker's containerd image store before it pushes. That store is what makes the HEAD request, so the push works with the role that is already deployed.
- Dig and prod deployed version pins are `v0.5.8`

### Added

- Client `/contact` page with mailto links and copy buttons for `help@e2eetext.com` and `marketing@e2eetext.com`, plus the GitHub issues link with a note not to post private data. The footer Contact link opens it instead of GitHub (#162)
- `/contact` is listed in `/sitemap.xml`: added to the built-in sitemap paths and both `config.example.json` files (#162)

## [0.5.7](https://github.com/HrrrXppp/e2eetext/compare/main...HEAD) - 2026-11-14

### Fixed

#### Tooling & deployment

- A version bump that is not the tip commit of a push to `main` still builds the server image and publishes the GitHub Release. The 0.5.6 image and release were skipped because the check compared only the tip commit, which did not change `VERSION`.
- Dig and prod deployed version pins are `v0.5.7`

## [0.5.6](https://github.com/HrrrXppp/e2eetext/compare/main...HEAD) - 2026-11-14

### Added

#### Client

- Public guides at `/guides`, linked from the footer. Each guide answers one question: what the server can and cannot read, chat keys and key versions, how disappearing messages are timed and deleted, what identity backup does and does not protect, and how to confirm who you are talking to. `/encryption` stays the overview and parameter list. The AdSense script loads on `/encryption` and the individual guides only.

#### Server

- `/sitemap.xml` lists the guide paths. An older `sitemap.paths` that does not name them yet still gains them.

### Fixed

#### Tooling & deployment

- Each public hostname's `www` name is added to that environment's CloudFront certificate and redirects to the hostname without the prefix (`www.e2eetext.com` to `https://e2eetext.com`, and the same for `.org`, `.net`, `.io`, and `dev.e2eetext.com`). Cloudflare was connecting as `www.e2eetext.com`, and CloudFront rejected the TLS handshake because that name was not on the certificate, so visitors got HTTP 525.

### Changed

#### Tooling & deployment

- CloudFront sends the API, WebSocket, `/sitemap.xml`, and `/robots.txt` straight to the EC2 instance on port 8081. `/health` is not forwarded, so it is not reachable from outside AWS; the `create_health_rule` variable is removed. The old `maintenance/alb` load-balancer example script is deleted. Applying dig or prod deletes that environment's Application Load Balancer. Visitors already reach the site through CloudFront; the apply still interrupts the API for a few minutes while the origin switches.
- Dig and prod deployed version pins are `v0.5.6`
- A version bump merged to `main` publishes the GitHub Release `vX.Y.Z`. The notes are that version's section in this file; publishing the same version again updates those notes.

## [0.5.5](https://github.com/HrrrXppp/e2eetext/compare/main...HEAD) - 2026-11-02

### Fixed

#### Server

- `/sitemap.xml` includes built-in public pages that an older `config.json` left out, so `/encryption` is listed without editing the file on the server. `/robots.txt` already allows the site and points at that sitemap.

#### Tooling & deployment

- Dig and prod deployed version pins are `v0.5.5`

## [0.5.4](https://github.com/HrrrXppp/e2eetext/compare/main...HEAD) - 2026-11-01

### Fixed

#### Tooling & deployment

- A version bump on `main` publishes the client to the dev and prod static-site buckets. The automatic run uploaded to dev only, so the prod bucket did not get the new directory.
- Dig and prod deployed version pins are `v0.5.4`

## [0.5.3](https://github.com/HrrrXppp/e2eetext/compare/main...HEAD) - 2026-11-01

### Added

- Public `/encryption` page explaining how messages are protected (identity keys, chat keys, key versions, identity backup, honest limits) with a technical appendix of algorithms and parameters, an Encryption footer link, and a sitemap and ALB priority 15 entry (#147). The page does not load the AdSense script.

### Changed

- `ads.txt` authorizes the AdSense publisher (`pub-8559868695202171`) instead of a comment-only file. The AdSense script is added when the home, privacy, or terms page mounts and removed when it unmounts, so the chat app and the roadmap do not carry it. The landing page explains how messages are encrypted and when they expire, and the Coming soon eyebrow is removed. Client deploys invalidate `/ads.txt`.

#### Tooling & deployment

- Dig and prod each pin one deployed version in `terraform/envs/{dev,prod}/version.tf`. That string is both the server image tag and the CloudFront client directory. Prod's client directory was the bucket root; it is now the same `v0.5.3` pin as the server.
- Dig and prod deployed version pins are `v0.5.3`

## [0.5.2](https://github.com/HrrrXppp/e2eetext/compare/main...HEAD) - 2026-10-31

### Changed

#### Tooling & deployment

- The EC2 boot-deploy unit runs the server container only. `maintenance/ec2/docker-compose.yml` no longer has a client service, and `maintenance/ec2/docker-compose.frontend.yml` is removed. Apply of the `ec2_boot_deploy_image_tag` pin replaces the SSM association, waits until the server container is healthy, and removes a leftover client container. The image tag is also the document parameter default, so a run that starts before the association parameters are saved still receives the tag. Dig CloudFront `static_site_client_version` is `v0.5.2`.
- Dig and prod EC2 boot-deploy `IMAGE_TAG` pins are `v0.5.2`

## [0.5.1](https://github.com/HrrrXppp/e2eetext/compare/main...HEAD) - 2026-10-31

### Fixed

#### Tooling & deployment

- `deploy-client.yml` reads each static-site secret on its own. GitHub Actions passes an empty value when a secret is combined with `&&` or `||`, so the publish reported the dev bucket and distribution secrets as missing after they had been set.
- Dig and prod EC2 boot-deploy `IMAGE_TAG` pins are `v0.5.1`

## [0.5.0](https://github.com/HrrrXppp/e2eetext/compare/main...HEAD) - 2026-10-31

### Added

- The client can be served as static files from a private S3 bucket behind CloudFront instead of a container on the EC2 instance (#28). The new `terraform/modules/static-site` module creates the bucket, an origin access control, a CloudFront distribution with a us-east-1 ACM certificate for the public hostnames, and a CloudFront Function that sends extension-less paths (`/chats`, `/roadmap`, `/oauth/callback`) to `index.html`. The same distribution forwards `/api/*` (including the WebSocket), `/health`, `/sitemap.xml` and `/robots.txt` to the existing ALB with caching off, so the browser still talks to one host. `terraform/envs/dev` and `terraform/envs/prod` instantiate it. The staged cutover leaves the ALB client rules and the EC2 client container in place until DNS is switched; a follow-up removes them.
- `.github/workflows/deploy-client.yml` builds `client/dist`, uploads it with long-lived caching for hashed assets and `no-cache` for `index.html`, writes the dev or prod `instance.json`, and invalidates `/index.html` and `/instance.json`. It starts by itself when a version bump lands on `main` (uploading to dev) and can be run by hand for dev or prod. Files go to a directory named after the client version (`vX.Y.Z` from `main`, the short commit otherwise), and CloudFront serves that directory through the S3 origin path, set by `static_site_client_version` in `terraform/envs/dev` and `terraform/envs/prod`. A new release is switched on by changing that variable and applying. Old directories are deleted by hand.

### Changed

- `build-images.yml` no longer builds or pushes the `e2eetext-client` image, and its "already exists" check looks at `e2eetext-server` only. `maintenance/ecr/build-and-push.sh` builds and pushes the server image only.

#### Tooling & deployment

- The GitHub Actions role can upload to the static-site buckets and create CloudFront invalidations, and the Terraform plan role can read them (`static_site_bucket_names` in `terraform/envs/shared`).
- The static-site module uses the real Managed-CachingDisabled cache policy ID. The previous ID does not exist, so creating the CloudFront distribution failed with `NoSuchCachePolicy`.
- Dig and prod EC2 boot-deploy `IMAGE_TAG` pins are `v0.5.0`

## [0.4.1](https://github.com/HrrrXppp/e2eetext/compare/main...HEAD) - 2026-10-25

### Added

- Chat key rotation after a regenerated identity. New `POST /api/v1/chat/{nodeId}/{localId}/key-wraps` lets a chat member add a new chat key version with a wrap for every current member. When the identity on a device can no longer open a chat's newest key, the next send adds a new key version wrapped for each member's current public key, so the user can write and receive new messages in old chats. Other members keep their old wraps and read old messages as before. Messages from before the regeneration show "Message encrypted with a previous key" on that device (#135)

### Changed

- Message expiry also removes unused chat keys: `purge_expired_messages()` (migration `000009_purge_key_versions`) now deletes chat key versions, and their wraps, that no remaining message uses, always keeping each chat's newest version. Adding a key version writes all member wraps with one query (#135)
- `GET /api/v1/chat/{nodeId}/{localId}/key-wraps` returns every wrap the member holds, oldest first, instead of only the newest one. A message is decrypted with exactly the key version named in its envelope instead of falling back to the newest wrap. Failed sends and decrypts are now logged to the console (#135)

#### Tooling & deployment

- Dig and prod EC2 boot-deploy `IMAGE_TAG` pins are `v0.4.1`

## [0.4.0](https://github.com/HrrrXppp/e2eetext/compare/main...HEAD) - 2026-10-24

### Added

- Admins can remove a member from a chat. New `GET /api/v1/chat/{nodeId}/{localId}/members` (member-only) lists members with an `isAdmin` flag, and `DELETE /api/v1/chat/{nodeId}/{localId}/members/{userNodeId}/{userLocalId}` removes one (admin only; self-removal and removing the last admin are rejected). The removed user's membership, unread state, key wraps and admin row are deleted in one transaction and they receive a `chat.removed` WebSocket event. The client gets a Chat Settings window, opened by clicking the chat name in the chat header, that lists members and offers Remove to admins. No key rotation yet: a removed member keeps any chat key they already hold (#125) (#12)

### Changed

- The browser tab icon is now an E2 monogram under a padlock shackle (SVG, teal on dark) instead of the placeholder emoji. The file is `client/src/assets/favicon.svg`; the build emits it under `/assets/`, which the load balancer already routes to the client (#130).

#### Tooling & deployment

- Dig and prod EC2 boot-deploy `IMAGE_TAG` pins are `v0.4.0`

## [0.3.11](https://github.com/HrrrXppp/e2eetext/compare/main...HEAD) - 2026-10-24

### Fixed

- `/sitemap.xml` and `/robots.txt` are generated for the host that requested them. The host list and page paths are `sitemap.hosts` and `sitemap.paths` in `config.json` (the first host is the fallback). When that object is omitted, the server uses `e2eetext.com`, `e2eetext.io`, `e2eetext.net`, `e2eetext.org`, and `dev.e2eetext.com` with `/`, `/privacy`, `/terms`, and `/roadmap`. A sitemap may only list URLs on the host that served it, and the static file was still `https://app.example.com`, so search consoles rejected every URL. Dev and prod listeners send those two paths to the server; `/ads.txt` stays on the client. The static `sitemap.xml` and `robots.txt` copies are removed from the client image.

### Changed

#### Tooling & deployment

- Dig and prod EC2 boot-deploy `IMAGE_TAG` pins are `v0.3.11`

## [0.3.10](https://github.com/HrrrXppp/e2eetext/compare/main...HEAD) - 2026-10-22

### Fixed

- Opening a chat now scrolls the message list to the latest message when there is no unread divider to jump to (no unread messages, or the first message is unread). It scrolls once per opened chat, after that chat's messages have loaded, so later updates do not move the list. A background reload of the open chat (for example after a websocket unread update) no longer swaps the list for Loading messages, which reset the scroll position to the top (#120)

### Changed

#### Tooling & deployment

- Dig and prod EC2 boot-deploy `IMAGE_TAG` pins are `v0.3.10`

## [0.3.9](https://github.com/HrrrXppp/e2eetext/compare/main...HEAD) - 2026-10-18

### Added

- Client `/roadmap` page listing four planned milestones (base improvement, separated services with a custom load balancer, audio calls, video calls) with quarters and status badges, a Roadmap footer link, and a "Roadmap published" news item (#116)
- The landing page news list keeps a fixed maximum height and scrolls (keyboard focusable) (#116)

#### Tooling & deployment

- ALB priority 15 rule (dev and prod) and `sitemap.xml` include `/roadmap` (#116)

### Fixed

#### Tooling & deployment

- The prod RDS security group no longer drops the metrics Lambda's port 5432 rule. App and CloudShell access stay as standalone rules, and the security group does not reconcile inline ingress.
- The metrics Lambda reads the database secret on every run and trims it. A warm execution environment was keeping the first password, and a trailing newline made `sslmode` invalid.

### Changed

#### Tooling & deployment

- Dig and prod EC2 boot-deploy `IMAGE_TAG` pins are `v0.3.9`

## [0.3.8](https://github.com/HrrrXppp/e2eetext/compare/main...HEAD) - 2026-10-18

### Added

- AdSense readiness: `/privacy` Privacy Policy and `/terms` Terms of Service pages (draft content, owner should review legally), site footer with Privacy/Terms/Contact links and copyright, placeholder `ads.txt`, `sitemap.xml`, and a `Sitemap:` line in `robots.txt`; Terraform ALB rules (priorities 15-16, dev and prod) forward `/privacy`, `/terms`, `/robots.txt`, `/ads.txt` and `/sitemap.xml` to the client target group (#33)

### Fixed

#### Tooling & deployment

- Prod reuses dig's `monitoring` and `secretsmanager` interface endpoints instead of creating a second private-DNS pair in the same VPC. It opens TCP 443 on `dev-ec2-metrics-endpoints` for the prod metrics Lambda and the prod EC2 security group. Apply dig before prod so that security group stops using an inline rule, which would delete the prod rules.
- Prod RDS keeps the CloudShell self-ingress on port 5432 (`rds_ingress_allow_self`, default true).
- Dig adopts the existing TCP 443 rules on `dev-ec2-metrics-endpoints` instead of creating them again. A fresh authorize was rejected as `InvalidPermission.Duplicate`.

### Changed

#### Tooling & deployment

- Dig and prod EC2 boot-deploy `IMAGE_TAG` pins are `v0.3.8`

## [0.3.7](https://github.com/HrrrXppp/e2eetext/compare/main...HEAD) - 2026-10-17

### Fixed

#### Tooling & deployment

- The metrics `monitoring` and `secretsmanager` interface VPC endpoints allow TCP 443 from the EC2 instance security groups, not only from the metrics Lambda. Private DNS was sending the server's `PutMetricData` to an endpoint that dropped it, so `WebSocketConnections` publishes timed out.
- The read-only Terraform plan role can refresh the metrics Lambda, its log group, and its EventBridge rule (`iam:GetRole` on `*-metrics`, `logs:DescribeLogGroups`, `events:DescribeRule`). Apply `envs/shared` to update the live role.

### Changed

#### Tooling & deployment

- Dig and prod EC2 boot-deploy `IMAGE_TAG` pins are `v0.3.7`

## [0.3.6](https://github.com/HrrrXppp/e2eetext/compare/main...HEAD) - 2026-10-17

### Fixed

#### Tooling & deployment

- Dev and prod skip the metrics Lambda when `metrics_database_url_secret_arn` is empty, instead of planning an IAM policy with `Resource = ""`

### Added

- CloudWatch metrics (#37): a scheduled AWS Lambda (`lambdas/metrics`) publishes `Messages`, `Chats` and `Users` counts every minute, and each server node publishes its own `WebSocketConnections` (dimension `NodeId`) when `AWS_REGION` and `METRICS_CLOUDWATCH_NAMESPACE` are set. No public endpoint is added.

### Changed

#### Tooling & deployment

- New `terraform/modules/metrics` (Lambda, IAM, security group, EventBridge schedule, log group, optional VPC endpoints), wired into `terraform/envs/{dev,prod}` behind `metrics_enabled` (default `true`; requires `metrics_database_url_secret_arn`); the EC2 module role can grant `cloudwatch:PutMetricData` scoped to the namespace
- CI builds and tests the metrics Lambda and packages `metrics.zip`; the Terraform plan job builds it first
- Dig and prod EC2 boot-deploy `IMAGE_TAG` pins are `v0.3.6`

## [0.3.5](https://github.com/HrrrXppp/e2eetext/compare/main...HEAD) - 2026-10-17

### Fixed

- Opening a chat no longer requests key wraps once per message; concurrent key lookups for a chat share one in-flight request (#102)

### Changed

#### Tooling & deployment

- Dig and prod EC2 boot-deploy `IMAGE_TAG` pins are `v0.3.5`

## [0.3.4](https://github.com/HrrrXppp/e2eetext/compare/main...HEAD) - 2026-10-14

### Added

- Landing page News: "E2EE Text is live in production" entry (October 11, 2026), listed above the project-start entry (#89)

#### Tooling & deployment

- `build-images.yml` now runs automatically when a push to `main` changes `VERSION`: it checks `client/package.json` matches `VERSION` (deployed `ec2_image_tag.tf` pins are independent of new builds), skips if the `vX.Y.Z` images already exist in ECR (manual dispatch has a `force` override), and queues builds so quick bumps run in order
- GitHub Actions ECR role policy gains `ecr:DescribeImages` on the two repos (apply `envs/shared` to update the live role)

### Changed

#### Tooling & deployment

- Dig and prod EC2 boot-deploy `IMAGE_TAG` pins are `v0.3.4`

## [0.3.3](https://github.com/HrrrXppp/e2eetext/compare/main...HEAD) - 2026-10-11

### Changed

- Footer keeps the "sustained through advertisement and donations" text, with "donations" linking to the Stripe donation page (opens in a new tab, `rel="noopener noreferrer"`); the URL lives in `client/src/lib/config.ts` and can be overridden at build time with `VITE_DONATE_URL` (#92)

#### Tooling & deployment

- Dig and prod EC2 boot-deploy `IMAGE_TAG` pins are `v0.3.3`

### Fixed

#### Client

- The donations link in the footer sits in the sentence with a normal space before it

## [0.3.2](https://github.com/HrrrXppp/e2eetext/compare/main...HEAD) - 2026-10-11

### Added

#### Tooling & deployment

- Prod HTTPS uses a Terraform-managed ACM certificate in the ALB region (`e2eetext.com`, `.org`, `.net`, `.io`) when `acm_certificate_arn` is empty. Apply waits for DNS validation; this account has no Route 53 zones, so the CNAME records from output `acm_dns_validation` are created at the DNS host
- EC2 boot deploy installs Docker, git, and the AWS CLI when they are missing, and clones `https://github.com/HrrrXppp/e2eetext.git` (branch `main`) when the checkout is missing. `maintenance/ec2/.env` and the JSON config files are still supplied separately

### Changed

#### Tooling & deployment

- Dig and prod EC2 boot-deploy `IMAGE_TAG` pins are `v0.3.2`

### Fixed

#### Client

- On a phone, the chat list is narrower and the message composer keeps the Send button inside the screen

#### Tooling & deployment

- Prod example RDS engine version is `16.15`. PostgreSQL `16.4` is no longer offered for new instances in us-east-2

## [0.3.1](https://github.com/HrrrXppp/e2eetext/compare/main...HEAD) - 2026-10-11

### Fixed

#### Client

- Post-login private-key prompt keeps space between "Restore from a backup instead" and "Skip for now"

### Changed

#### Tooling & deployment

- Dig and prod EC2 boot-deploy `IMAGE_TAG` pins are `v0.3.1`

## [0.3.0](https://github.com/HrrrXppp/e2eetext/compare/main...HEAD) - 2026-10-11

### Added

#### Server

- API rate limiting (#22): in-memory token-bucket middleware per route class (auth, search, message, default, WebSocket upgrade), keyed by client IP before authentication and by user afterward; `429` responses include `Retry-After`. Configurable via `rate_limits` in the server JSON config, with built-in defaults for local and production (see README)

#### Client

- Shared `Footer` component (site chrome parity with `SiteHeader`) now also renders on the chats page; footer styling moved out of the landing-only `landing__footer` BEM block into a page-agnostic `site-foot` block, with a compact non-scrolling variant for the height-locked chats app shell and the original spacing preserved on the landing page
- Export/import UI for the E2EE private identity key (#52): passphrase-protected `scrypt` + `AES-256-GCM` backup file, download-only (never clipboard), no minimum passphrase length; `Back up key` / `Restore key` buttons in the signed-in header, plus a one-time prompt right after a brand-new local keypair is generated offering to back up or restore instead. Import detects and rejects the legacy plaintext export format, and requires explicit confirmation before overwriting a different key already on file for the account.
- Desktop browser notifications for new messages when the tab is in the background (#48)

#### Tooling & deployment

- GitHub Actions ECR IAM: manage the live *inline* policy `github-actions-ecr-rolePolicy` via Terraform (not a managed policy attachment)
- Terraform `modules/terraform-plan-role` + `envs/shared` wiring: import/manage the CI `terraform-plan-role` inline policy (includes dig/prod EC2 instance-profile and SSM boot-deploy reads for `*-boot-deploy` documents)
- EC2 boot deploy managed by Terraform for dig and prod: systemd unit (`maintenance/ec2/e2eetext.service`) runs `deploy.sh` on every boot (ECR login, pull if needed, compose up); `IMAGE_TAG` is git-pinned per env in `envs/{dev,prod}/ec2_image_tag.tf` (dig and prod may differ)
- EC2 boot-deploy SSM install script is bash/`[`-safe (SSM defaults to `/bin/sh`), and dig's default checkout path is `/home/ubuntu/e2eetext`
- `deploy.sh` passes `/etc/e2eetext/deploy.env` to `docker compose` (and clears a stale shell `IMAGE_TAG`) so the Terraform pin wins over `maintenance/ec2/.env`; SSM install also rewrites `IMAGE_TAG` in that `.env` for older checkouts
- Terraform dig EC2 `name_prefix` defaults to `dev-ec2` (keeps the live Name tag)
- Terraform RDS pg_cron prep: require a custom parameter group when `enable_pg_cron` is set (not AWS `default.postgres*`) so `shared_preload_libraries` / `cron.database_name` (app DB) can be set; reboot the instance out-of-band after apply before migration `000006`

### Fixed

#### Client

- Chat list and message panel stay side by side at every width (narrower sidebar instead of stacking), so shrinking the window no longer jumps the chats list above the thread (#58)
- Chat list items stay packed at the top of the sidebar instead of stretching to fill its height (#50)
- Long unbroken message text wraps inside the bubble, and long author names truncate with an ellipsis (#63)
- Search users dialog stays within the phone screen width (#66)

## [0.2.0](https://github.com/HrrrXppp/e2eetext/compare/main...HEAD)

Pre-MVP alpha. New chats and messages use hybrid ML-KEM-768 + X25519 end-to-end encryption; the server stores only opaque ciphertext and key wraps.

### Added



#### Server

- Go HTTP API (`/api/v1`) with PostgreSQL (pgx) and SQL migrations
- Federated node-scoped resource IDs
- OIDC authentication with request-derived redirect URLs (Google and Apple seeded by default)
- Generic `private_key_jwt` client authentication (RFC 7523 / OpenID Connect Core §9) for providers with no static client secret (e.g. Apple); per-provider scopes, `response_mode`, and client-authentication strategy are now data on the `oidc_providers` row (migration `000007`), not hardcoded per-provider Go branches
- Dual `GET`/`POST` OIDC callback route so `response_mode=form_post` providers (Apple) work; one-time out-of-band display names (Apple's first-sign-in-only `user` payload) flow through to user registration
- User registration, search, and profile API
- Chats, messages, unread tracking, and a WebSocket event hub
- WebSocket endpoint and application route wiring
- `GET /health` returns `status` and `version`
- E2EE identity-key and chat key-wrap APIs; chat create requires per-member wraps
- Disappearing messages: chat-level TTL (`disappear_after_minutes`, default 60 days) using `messages.created_at`; `pg_cron` schedules `purge_expired_messages()` in migration `000006`
- Real integration test suite (`server/internal/integration`, `go test -tags=integration`) exercising real Postgres, real HTTP handlers, and real OIDC auth verification against a mock identity provider
- Chat admins (#11): `chat_admins` table (migration `000008`) recording who's an admin, populated with the chat's creator at creation time; `Chat.isAdmin`/`Chat.createdBy` expose it via the existing chat APIs. Only the creator is an admin for now — a members-listing endpoint and promote/demote admin management are deferred to future changes. `chat_admins.user_id` is `ON DELETE RESTRICT`, so a user account can't be deleted while still an admin of a chat (#36); reassigning/demoting first is deferred to a future change



#### Client

- React 19 + TypeScript + Vite SPA
- OIDC sign-in, session management, and landing page
- Chats UI, messaging, and real-time WebSocket updates
- Deploy-time dev instance banner
- Application version badge in the site header (`version: {version}` from `VERSION`)
- Hybrid PQ E2EE for chat keys and messages (IndexedDB wrapping keys, per-account identity)
- Disappearing messages: each message shows absolute disappear date/time (chat TTL default 60 days)
- Playwright E2E suite (`client/e2e`, `npm run test:e2e`) driving two independently signed-in real browser profiles through the real OAuth flow, real Postgres, and real client-side E2EE crypto, backed by a standalone mock OIDC server (`mockoidc`)
- Apple-like sign-in E2E spec (`client/e2e/apple-sign-in.spec.ts`) exercising `response_mode=form_post`, the one-time name payload, and `private_key_jwt` client authentication against a second mock issuer mode in `mockoidc`



#### Tooling & deployment

- Docker Compose for local development (PostgreSQL with `pg_cron`, server, client)
- AWS deployment tooling (ECR image build/push, EC2 compose, ALB setup scripts)
- Repo-root `VERSION` file shared by server builds, client builds, and documentation
- Cryptography NIST expert Cursor skill
- Cursor rule requiring `CHANGELOG.md` updates for notable changes
- Terraform (Phase 1 of #27): `terraform/modules/{ecr,github-oidc}` and `terraform/envs/shared`, codifying the account-wide ECR repositories and GitHub Actions OIDC role/policy already created manually; plan-only `terraform.yml` CI workflow (`fmt`, `validate`, gated `plan`)
- Terraform (Phase 2 of #27): `terraform/modules/{network,alb,ec2}` and `terraform/envs/{dev,prod}`, codifying per-environment networking (default-VPC data source), ALB (matching `create-alb.example.sh`'s target groups/listener rules), and EC2 (instance + security group + IAM instance profile); `terraform.yml` CI matrixed over `shared`/`dev`/`prod`
- Terraform (Phase 3 of #27, final phase): `terraform/modules/rds` and its wiring in `terraform/envs/{dev,prod}` — DB instance, subnet group, security group, and a parameter group folding in #20's `pg_cron` settings (`shared_preload_libraries=pg_cron`, `cron.database_name`); built without AWS credentials to audit the live RDS instances, so every identifying variable is required with no default and the module is not yet imported
- Containerized Claude ticket-processing runner (#40): `maintenance/claude-runner/` (`Dockerfile`, `entrypoint.sh`, `docker-compose.yml`, `.env.example`) packages the recurring GitHub ticket-processing cycle from `CLAUDE.md` into an unattended Docker image that loops `claude -p` on a timer; a curated, secret-free `.claude/settings.json` permission allowlist is now committed (promoted from local-only) so the loop runs with `--permission-mode dontAsk` by default instead of blocking on interactive prompts, with `CLAUDE_PERMISSION_MODE=bypassPermissions` available as an explicit opt-in escape hatch



### Changed



#### Tooling & deployment

- Terraform ALB module manages additional HTTPS listener rules via `additional_https_rules` (live-dev SPA routes at priorities 10–14: `/`, `/assets/*`, `/oauth/*`, `/chats`, `/instance.json`)
- Terraform `envs/dev` ALB defaults match live target groups (`dev-client` / health check `/` + `traffic-port`) and skip creating the reserved `"default"` DB subnet group
- Terraform `envs/prod` ALB defaults now match `envs/dev` / live-dev shape (`fixed-404`, SPA rules 10–14, api priority 100, no `/health` listener rule, idle timeout 60, TG health thresholds 5/2, client health path `/`, server health port `8081`) instead of the script-shaped greenfield defaults
- Terraform AWS provider bumped to `>= 6.34.0, < 7.0.0` so `aws_lb_target_group_attachment` can be imported
- Terraform RDS `db_name` is nullable (default null): brownfield instances created with no initial `DBName` no longer ForceNew-replace when config defaulted to `"messenger"`
- Terraform RDS `app_database_name` / `rds_app_database_name` records the PostgreSQL DB used in `DATABASE_URL` without touching ForceNew CreateDBInstance `DBName` (live-dev: `dev_e2eetext`)



### Fixed



#### Client

- Client dev proxy now forwards `X-Forwarded-Host`/`X-Forwarded-Proto` on WebSocket upgrades too (not just plain HTTP requests), fixing live `chat.added`/`chat.unread` push under `npm run dev` against a local server



#### Server

- Bearer ID-token verification now disambiguates OIDC providers that share the same issuer link by the token's audience (`aud`), not issuer alone -- an issuer-only lookup silently resolved to whichever provider name sorted first, authenticating a token against the wrong provider's `client_id` and failing every subsequent request with a 401 right after an otherwise-successful sign-in (surfaced by the e2e suite's "OIDC" and "GoogleE2E" mock providers, which intentionally point at the same mock issuer)

