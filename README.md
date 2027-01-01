# Messenger

Monorepo messenger (pre-MVP) with a Go HTTP API and a React frontend. **New chats and messages use end-to-end encryption (E2EE v1)** — the server stores wrapped chat keys and opaque ciphertext only. Authentication uses OIDC providers stored in PostgreSQL (Google and Apple are seeded by default).

## Stack

| Layer    | Technology                          |
|----------|-------------------------------------|
| Backend  | Go 1.25, stdlib `net/http`, pgx     |
| Frontend | React 19, TypeScript, Vite 8        |
| Database | PostgreSQL 16                       |
| Auth     | OIDC (Google, Apple), stateless ID tokens |

## Project structure

```
messenger/
├── VERSION          # release version (server + client)
├── CHANGELOG.md     # release notes
├── client/          # React SPA
├── lambdas/
│   └── metrics/     # scheduled Lambda: Messages/Chats/Users counts to CloudWatch
├── server/          # Go API
│   ├── cmd/messenger/
│   ├── cmd/ws/            # separate WebSocket service (#178)
│   └── internal/
│       ├── app/           # route wiring
│       ├── config/        # env configuration
│       ├── database/      # postgres + migrations
│       ├── domain/        # entities
│       ├── handler/       # HTTP handlers
│       ├── metrics/       # CloudWatch publisher (WebSocket connections)
│       ├── middleware/    # logging, auth, rate limiting
│       ├── repository/    # data access
│       ├── service/       # business logic
│       ├── ws/            # SNS event publisher, SQS subscriber, socket hub (used by cmd/ws)
│       └── wsserver/      # HTTP surface of the WebSocket service
└── docker-compose.yml     # local PostgreSQL
├── maintenance/
│   ├── ecr/               # build + push images to AWS ECR
│   ├── ec2/               # single-EC2 production compose
│   └── claude-runner/     # containerized Claude ticket-processing runner
└── terraform/
    ├── modules/           # reusable ecr, github-oidc (more in later phases)
    └── envs/
        └── shared/        # account-wide root config (Phase 1: ECR + OIDC)
```


## Prerequisites

- [Go](https://go.dev/) 1.25+
- [Node.js](https://nodejs.org/) 20.19+ or 22.12+ (see `.nvmrc`)

Install the required Node version with [nvm](https://github.com/nvm-sh/nvm):

```bash
nvm install
nvm use
node -v
```

From the repo root, `nvm install` reads `.nvmrc` (Node 22).
- [Docker](https://www.docker.com/) (for PostgreSQL)
- Google Cloud OAuth credentials (for sign-in)

## Quick start

### 1. Start PostgreSQL

The server needs PostgreSQL running before it starts. From the repo root:

```bash
docker compose up -d postgres
```

The server waits up to 60 seconds for PostgreSQL on startup. To reset the database (e.g. after migration changes):

```bash
docker compose down -v && docker compose up -d postgres
```

### 2. Configure the server

Copy env and config files:

```bash
cp .env.example .env
cp server/config.example.json server/config.json
```

Edit `.env` — set `DATABASE_URL` (and keep `CONFIG_PATH=server/config.json` from the example). Edit `server/config.json` and set OAuth credentials per provider slug:

```json
{
  "oauth_credentials": {
    "google": {
      "client_id": "your-client-id",
      "client_secret": "your-client-secret"
    },
    "apple": {
      "client_id": "your-services-id",
      "private_key_jwt_issuer": "your-team-id",
      "private_key_jwt_key_id": "your-key-id",
      "private_key_jwt_algorithm": "ES256",
      "private_key_jwt_private_key": "-----BEGIN PRIVATE KEY-----\n...\n-----END PRIVATE KEY-----\n"
    }
  }
}
```

The same file's `sitemap` object (`sitemap.hosts`, `sitemap.paths`) is what `/sitemap.xml` lists. `/robots.txt` allows the site and points at that sitemap; it does not list pages. The first host is the fallback for any other request host. `server/config.example.json` has the public names, including `dev.e2eetext.com`. Omitting `sitemap` uses that built-in list. A `sitemap.paths` copied from an older example keeps its pages and gains any built-in page it does not already name.

Get Google credentials from [Google Cloud Console](https://console.cloud.google.com/) → APIs & Services → Credentials. Create an **OAuth 2.0 Client ID** (Web application).

Each provider's `oidc_providers` DB row (see [Database](#database) below) says which of these two shapes it expects, via `client_secret_strategy`:

- **`static`** (Google) — reads `client_secret` as a plain configured secret.
- **`private_key_jwt`** (Apple, RFC 7523 / OpenID Connect Core §9) — Apple has no static client secret at all; the server signs a short-lived ES256 JWT per request instead, using the PEM-encoded EC private key you generate for your "Sign in with Apple" key. `client_id` is the Services ID; `private_key_jwt_issuer` is your Apple Developer Team ID; `private_key_jwt_key_id` is the Key ID shown when you created the key; `private_key_jwt_algorithm` defaults to `ES256` if omitted. `private_key_jwt_issuer` and `private_key_jwt_key_id` are required whenever `private_key_jwt_private_key` is set, and `private_key_jwt_algorithm` (if given explicitly) must be `ES256` — the server validates this at config load and refuses to start otherwise, rather than minting a JWT the IdP would only reject later at token exchange.

This is a generic OAuth2 client-authentication mechanism (not Apple-specific) — any provider row can opt into it by setting `client_secret_strategy = 'private_key_jwt'`.

**Authorized redirect URIs** — register every origin where the app runs (the server builds the callback URL from the request host):

- Local dev: `http://localhost:5173/api/v1/auth/google/callback` (and `/api/v1/auth/apple/callback`)
- Production: `https://app.example.com/api/v1/auth/google/callback` (and `/api/v1/auth/apple/callback`)

OAuth callbacks are derived from `X-Forwarded-Host` and `X-Forwarded-Proto` on each request (the Vite dev proxy sets these in local dev; behind CloudFront the server prefers `CloudFront-Forwarded-Proto` and uses `X-Forwarded-Proto` when it is absent). The callback route accepts both `GET` (the default 302-redirect flow, e.g. Google) and `POST` (required by providers using `response_mode=form_post`, e.g. Apple whenever name/email scopes are requested) at the same URL.

The server loads `.env` for runtime settings (`DATABASE_URL`, `CONFIG_PATH`, etc.) and the JSON file at `CONFIG_PATH` for OAuth secrets and the sitemap host and path lists.

### 3. Start the server

Make sure PostgreSQL is running first (see step 1).

```bash
cd server
go run ./cmd/messenger
```

The server waits up to 60 seconds for PostgreSQL, runs migrations, then listens on `http://localhost:8080`.

### 4. Start the client

In a second terminal:

```bash
cd client
npm install
npm run dev
```

Open **http://localhost:5173**.

## Environment variables

| Variable        | Default                                                              | Description                        |
|-----------------|----------------------------------------------------------------------|------------------------------------|
| `SERVER_ADDR`   | `:8080`                                                              | HTTP listen address                |
| `DATABASE_URL`  | _(required)_                                                         | PostgreSQL connection string       |
| `CONFIG_PATH`   | _(required)_                                                         | Path to server JSON config file (e.g. `server/config.json`) |
| `AWS_REGION`    | _(unset)_                                                            | AWS region for CloudWatch metrics publishing (see [Metrics](#metrics)) |
| `METRICS_CLOUDWATCH_NAMESPACE` | _(unset)_                                             | CloudWatch namespace, e.g. `E2EEText/Messenger`. Publishing is enabled only when this and `AWS_REGION` are both set |
| `METRICS_ENVIRONMENT` | _(unset)_                                                      | Value of the `Environment` metric dimension (`dev`/`prod`); omitted when empty |

The separate WebSocket service (`server/cmd/ws`, see [Separate WebSocket service](#separate-websocket-service)) reads the environment and the JSON file at `CONFIG_PATH`: `WS_ADDR` (default `:8081`), `EVENTS_TOPIC_ARN` (required), `AWS_REGION` (required), `WS_QUEUE_PREFIX` (required, e.g. `e2eetext-dev-ws-`), `WS_API_URL` (required, base URL of the main service the WS service asks to validate tokens, e.g. `http://api:8080`), `CONFIG_PATH` (required, the same JSON file as the main service; only `rate_limits.ws` is read, the per-IP limit on the upgrade handshake, default 30 per minute with burst 10, a non-positive value disables it), and the same `METRICS_*` variables. The SNS publisher the API uses (`ws.SNSPublisher`) reads `EVENTS_PUBLISH_QUEUE_SIZE` (1024), `EVENTS_PUBLISH_WORKERS` (4), `EVENTS_PUBLISH_TIMEOUT` (`10s`) and `EVENTS_PUBLISH_MAX_FRAME_BYTES` (204800). The API reads `EVENTS_TOPIC_ARN` to publish events to SNS (optional only for local development: unset, events are dropped with a warning and clients see changes when they refetch over REST). Set `AWS_ENDPOINT_URL` to point the AWS SDK at a local emulator.

The client reads one optional build-time variable: `VITE_DONATE_URL` overrides the footer's donation link (default lives in `client/src/lib/config.ts`).

OAuth client credentials live in `server/config.json` under `oauth_credentials`, keyed by provider slug (e.g. `google`).

## Versioning

The release version lives in the repo-root `VERSION` file (currently semver, e.g. `0.1.0`). Bump it when cutting a release:

- **Server** — `GET /health` returns `version`; Docker builds stamp it via `-ldflags`.
- **Client** — Vite injects `VITE_APP_VERSION` from `VERSION`; the header shows `version: {version}`.

Keep `client/package.json` `version` in sync with `VERSION` for npm metadata. Record user-facing release notes in [`CHANGELOG.md`](./CHANGELOG.md). On feature branches, use a **`NEXT RELEASE`** section until the change is merged to `main` and versioned.

**Image builds on bump:** a push to `main` that changes `VERSION` triggers `.github/workflows/build-images.yml`, which builds and pushes the `e2eetext-server` image tagged `vX.Y.Z` (the client is no longer built as an image there: it is published as static files, see [Static client on S3 + CloudFront](#static-client-on-s3--cloudfront)). The comparison is against the commit `main` pointed at before that push, so a later commit in the same push does not hide the bump. It fails if `client/package.json` doesn't match `VERSION` (the `terraform/envs/{dev,prod}/version.tf` pins are deliberately not checked: a new version can be built without changing deployed versions), and skips (never overwrites) if the server image already exists in ECR. The build omits the provenance attestation so ECR accepts the image from the current GitHub runners. Builds are serialized by a `concurrency` group. Manual runs (`workflow_dispatch`) remain available; on `main` the `force` input overwrites an existing tag.

**GitHub Release on bump:** the same push runs `.github/workflows/github-release.yml`, with the same before-push comparison. It creates the GitHub Release `vX.Y.Z` from that version's section in `CHANGELOG.md`, or updates the notes if that release already exists. A manual run publishes the current `VERSION`. The release does not change what visitors get.

## API

All JSON and WebSocket endpoints are versioned under `/api/v1`. `/health` is unversioned.

### Public

| Method | Path | Description |
|--------|------|-------------|
| `GET` | `/health` | Health check (`status`, `version`). The server logs it only when the status changes (`health state changed`, with `from`, `to` and `version`), plus one baseline line (`from=none`) at the first probe after startup; a new version shows up in that baseline line after a restart |
| `GET` | `/api/v1/auth/providers` | List OIDC providers |
| `GET` | `/api/v1/auth/{provider}/login` | Start OIDC login (e.g. `google`, `apple`) |
| `GET`, `POST` | `/api/v1/auth/{provider}/callback` | OAuth callback; redirects to client with tokens. `POST` is for providers using `response_mode=form_post` (Apple) |
| `POST` | `/api/v1/auth/refresh` | Refresh tokens (`provider`, `refreshToken` in JSON body) |

### Protected

All routes below require `Authorization: Bearer <id_token>` (or `?token=` for the WebSocket).

| Method | Path | Description |
|--------|------|-------------|
| `GET` | `/api/v1/search?q={query}` | Search users by name or scoped ID (min. 3 characters) |
| `GET` | `/api/v1/user?subject=&oidc_provider_id=` | List users matching filter |
| `POST` | `/api/v1/user` | Create user from auth token (optional body: `{ "skip_profile": true }`) |
| `GET` | `/api/v1/user/{nodeId}/{localId}` | Get user by scoped ID |
| `PATCH` | `/api/v1/user/{nodeId}/{localId}` | Update display name (`name` in JSON body) |
| `PUT` | `/api/v1/user/{nodeId}/{localId}/identity-key` | Upload E2EE identity public key (own user only) |
| `GET` | `/api/v1/user/{nodeId}/{localId}/identity-key` | Fetch a user's identity public key (authenticated) |
| `GET` | `/api/v1/chat?user_id=` | List chats for a user (scoped `user_id`; response `id` is scoped) |
| `POST` | `/api/v1/chat` | Create E2EE chat (`name`, `users_uids`, optional `disappear_after_minutes`, `e2ee.key_id`, `e2ee.wraps`) |
| `GET` | `/api/v1/chat/{nodeId}/{localId}/key-wraps` | List every chat-key wrap the current member holds, oldest first (the last one is the newest key version), plus `rotation_required`: true after a member left or was removed, until a new key version is added |
| `POST` | `/api/v1/chat/{nodeId}/{localId}/key-wraps` | Add a new chat key version (member only): `key_id` plus one `wraps` entry (`user_id`, `wrap`) for every current member. `201` on success, `400` for a missing or extra member wrap, `403` for a non-member, `409` if `key_id` is already used or the chat's members changed (someone left) since the wraps were built; the client retries. Existing versions and wraps are never changed |
| `POST` | `/api/v1/chat/{nodeId}/{localId}/members` | Add one or more users to an existing chat (chat admin only): body `{user_ids: ["node/local", ...], key_id, wraps: [{user_id, wrap}]}` with at most 100 users. The request carries one new chat key version wrapped for every current member and every new user (exactly one wrap each). `204` on success and every new user gets a `chat.added` event; `400` for empty or duplicate `user_ids`, too many users, a missing or extra wrap, or a user with no identity key (the response names them in `user_ids`); `403` for a non-member or non-admin; `409` if any listed user is already a member (named in `user_ids`) or `key_id` is already used. All or nothing: if one user is rejected nobody is added |
| `GET` | `/api/v1/chat/{nodeId}/{localId}/members` | List the chat's members (user fields plus `isAdmin`); caller must be a member (403 otherwise) |
| `DELETE` | `/api/v1/chat/{nodeId}/{localId}/members/{userNodeId}/{userLocalId}` | Remove a member, or leave the chat by passing your own user ID. Removing someone else needs a chat admin; any member may remove themselves (204). 403 if the caller is not a member, is not an admin when removing someone else, or the target is not a member. 400 if the removal would leave the chat without an admin (the only admin cannot leave while other members remain: promote someone first) or without any member (the last member cannot leave). Removals of one chat are serialized with a row lock, so two admins leaving at once cannot empty the chat |
| `GET` | `/api/v1/message?chat_id=` | List messages in a chat (scoped `chat_id`; response `chatId` is scoped) |
| `POST` | `/api/v1/message` | Create message (`chat_id`, `user_id`, `data`; scoped IDs) |
| `PATCH` | `/api/v1/message/{nodeId}/{localId}` | Mark message read (`{"unread": false}`) |
| `GET` | `/api/v1/ws/auth` | Token check for the separate WebSocket service: with a valid bearer token answers `{ "userId": "..." }`, otherwise `401` |

Removing a member deletes their membership, unread state, key wraps and admin row for that chat in one transaction and sends them a `chat.removed` WebSocket event (`{ "type": "chat.removed", "chatId": "{nodeId}/{localId}" }`), so their client drops the chat live. In the client, clicking the chat name in the open chat's header opens the **Chat Settings** window: it lists the members and, for chat admins, shows a Remove button (with a confirm prompt) next to every other member. Leaving a chat uses the same route with your own user ID (same cleanup and the same `chat.removed` event; the chat key is not rotated). In the Chat Settings window every member sees a **Leave chat** button (with a confirm prompt); if the server refuses because you are the last admin or last member, its message is shown and the window stays open.

Scoped resource IDs use the form `{nodeId}/{localId}` (e.g. `99999999-9999-9999-9999-999999999999/11111111-1111-1111-1111-111111111111`).

### Rate limiting

Every route above except `/health` is rate-limited with in-memory token buckets (one bucket per key; this assumes a single server instance — scaling out horizontally would need a shared store instead). A request over the limit gets `429 Too Many Requests` with a `Retry-After` header (seconds) and a JSON body (`{"error": "too many requests"}`).

| Class | Routes | Keyed by |
|-------|--------|----------|
| `auth` | `GET /api/v1/auth/providers`, `/api/v1/auth/{provider}/login`, `/api/v1/auth/{provider}/callback`, `/api/v1/auth/refresh` | Client IP (no user identity yet) |
| `search` | `GET /api/v1/search` | Authenticated user |
| `message` | `/api/v1/message*` | Authenticated user |
| `default` | `/api/v1/user*`, `/api/v1/chat*`, identity-key and key-wraps routes | Authenticated user |
| `ws` | `GET /api/v1/ws` on the WebSocket service (the upgrade handshake only; an established connection isn't throttled per-message) | Client IP |

Each class refills at `requests_per_minute` and allows short bursts up to `burst`. Configure them under `rate_limits` in the JSON file at `CONFIG_PATH` (see `server/config.example.json`); any class omitted from the file falls back to these built-in defaults:

| Class | Local default (`server/config.example.json`) | Production default (`maintenance/ec2/config/config.example.json`) |
|-------|-----------------------------------------------|---------------------------------------------------------------------|
| `auth` | 30/min, burst 10 | 15/min, burst 5 |
| `search` | 60/min, burst 20 | 40/min, burst 10 |
| `message` | 120/min, burst 30 | 80/min, burst 20 |
| `default` | 300/min, burst 60 | 200/min, burst 40 |
| `ws` | 30/min, burst 10 | 20/min, burst 5 |

Omit a class from `rate_limits` entirely to use the default above; include it with `requests_per_minute` or `burst` set to `0` (or any non-positive value) to disable that class outright.

## End-to-end encryption (v1)

Hybrid **ML-KEM-768 + X25519** identity keys wrap a per-chat symmetric key `K_chat`; message bodies are **AES-256-GCM** (max **100 KiB** plaintext). The server stores public identity keys, wrapped chat keys, and opaque ciphertext in `messages.data` — it cannot decrypt content. The public `/encryption` page (`client/src/app/EncryptionPage.tsx`) is the overview. The guide index is `/guides` (`client/src/app/GuidesPage.tsx`), and each question lives under `/guides/` (`client/src/app/guides.tsx`). Update the overview and the guides when the algorithms or parameters below change.

### Algorithm suite

| Purpose | Algorithm |
|---------|-----------|
| Identity KEM | ML-KEM-768 + X25519 hybrid (`ml_kem768_x25519`) |
| Wrap `K_chat` | Hybrid encaps → HKDF-SHA-256 → AES-256-GCM |
| Message body | HKDF-SHA-256 from `K_chat` → AES-256-GCM |

### Wire types (binary fields are base64url)

**IdentityPublicKey** (server): `{ "v": 1, "alg": "hybrid-kem-mlkem768-x25519", "publicKey": "…" }`

**ChatKeyWrap** (per member): `{ "v": 1, "alg": "hybrid-kem-mlkem768-x25519-aes256gcm", "keyId", "kemCiphertext", "nonce", "ciphertext" }`

**MessageEnvelope** (`messages.data`): `{ "v": 1, "alg": "aes256gcm-chat-key", "keyId", "nonce", "ciphertext" }`

### Client flow

1. **Sign-in** — generate identity keypair if missing; `PUT identity-key`.
2. **Create chat** — generate `K_chat` + `keyId`; fetch each member's public key; build wraps; `POST /chat` with `e2ee`.
3. **Open chat** — `GET key-wraps`; unwrap `K_chat`; cache locally (wrapped with the non-extractable device key). Concurrent lookups for the same chat share one in-flight request, so a chat with many messages issues a single `GET key-wraps`.
4. **Send / receive** — encrypt/decrypt `MessageEnvelope` in the client.
5. **Key rotation after a regenerated identity** — if the identity on this device was regenerated (cleared site data, new browser, no backup restored), the older chat-key wraps were made for the old public key and cannot be opened. On the next send in such a chat the client adds a new chat key version: a fresh `K_chat` and `keyId`, wrapped for every current member's current public key (fetched right then), uploaded with `POST key-wraps`, and used for the message. Existing versions and wraps stay, so other members keep reading old messages with their old wraps and pick up the new version when a message with an unknown `keyId` arrives (the client re-fetches the wraps). A message always decrypts with exactly the version named by its `keyId`; only sending falls back to the newest version. On the regenerated device, messages from before the regeneration show "Message encrypted with a previous key" (restore the identity backup to read them). Any chat member can add a key version. If two members do it at once, both versions stay readable and the newest by creation time is used for sending.
6. **Key rotation after a member leaves or is removed** — the server cannot wrap keys, so removing a member (leave or admin Remove) only sets a `key_rotation_needed` flag on the chat, and `GET key-wraps` returns it as `rotation_required`. On the next send the client sees the flag and, instead of using the newest version, adds a new key version wrapped only for the remaining members (same flow as above, `POST key-wraps`), then sends with it. Adding a key version (or adding members) clears the flag; it locks the chat's membership rows and checks the wraps against the members still present, so a member leaving at the same moment cannot keep a wrap (the request gets `409` and a retry rotates again). If the upload fails the send fails and nothing is encrypted under the old key; a retry rotates again. Concurrent sends from one client share one rotation; two members rotating at once both leave readable versions. Messages sent before the departure stay readable with the old key, which the leaver keeps by design.
7. **Adding members to an existing chat** — a chat admin picks one or more users; the client generates a fresh `K_chat` and `keyId` and wraps it for every current member and every new user (public keys fetched right then), then sends it all in one `POST members`. This creates one new key version. New members hold a wrap only for that version, so they cannot read messages sent before they joined (those show "Message encrypted with a previous key"); older versions and wraps are never read, copied or changed, and existing members keep reading everything. Existing members learn of the new version the same way as after a key rotation (a message with an unknown `keyId` triggers a re-fetch).

Private identity ciphertext is stored per account in `localStorage` (`e2ee_identity_v1:{userId}`) and encrypted with a **non-extractable AES-256-GCM** wrapping key kept in IndexedDB (Web Crypto). That blocks XSS from reading raw wrapping-key bytes out of storage. Active same-origin XSS can still invoke decrypt APIs while the tab is unlocked — a passphrase lock or isolated crypto origin would be needed to close that remaining gap. Sign-out clears that account's local E2EE material.

### Private key export / import

The User Settings dialog (opened from the Name button in the header) exposes **Back up key** and **Restore key** buttons whenever a user is signed in, and a one-time prompt offers the same actions immediately after a brand-new local identity keypair is generated (new account, or first sign-in on a new device) — the prompt is not gated on a persisted "seen" flag, so it fires once per generation event and never reappears on later sign-ins.

- **Export** (`exportStoredIdentityBackup(userId, passphrase)` / `exportIdentityBackup(identity, passphrase, userId)`, `client/src/lib/e2ee/crypto.ts`): the caller supplies a dedicated backup passphrase (separate from OIDC sign-in — there is no app password to reuse). There is **no minimum length or complexity requirement**; the UI shows a non-blocking strength indicator only. A 256-bit key is derived with **scrypt** (`@noble/hashes/scrypt`, `N=2^17, r=8, p=1`, random 16-byte salt), then the identity JSON — plus the owning account's `userId`, so each backup is bound to the account it came from — is encrypted with **AES-256-GCM** (random 12-byte nonce). The envelope has no format-version field: `{ "alg": "scrypt-aes256gcm", "kdf": { "n", "r", "p", "salt" }, "nonce", "ciphertext" }`. The file downloads directly (`Blob` + `<a download>`), never through the clipboard.
- **Import** (`importStoredIdentityBackup(userId, raw, passphrase)` / `importIdentityBackup(raw, passphrase, expectedUserId)`): re-derives the key from the embedded salt/params and decrypts. A file missing the `alg`/`kdf`/`nonce`/`ciphertext` shape (including the legacy unencrypted export format this replaces) is rejected up front with "unsupported or legacy backup format"; a wrong passphrase or corrupted ciphertext both fail at the AES-GCM auth tag and surface the same generic "wrong passphrase or corrupted backup file" error, so the message itself is never a passphrase oracle. Once decrypted, an embedded `userId` is checked against the currently signed-in account (backups created before account binding carry no `userId` and are still accepted, guarded by the key-conflict confirmation below); a backup exported from a different account is rejected with a distinct "this backup belongs to a different account" error rather than silently importing (or being lumped in with the generic wrong-passphrase error) — the `userId` binding lives inside the authenticated ciphertext, so it can't be edited around in the plaintext envelope.
- **Multi-device / re-import collision handling**: before overwriting the identity stored on this device, import compares the backup's public key against both the identity currently loaded on this device (`loadStoredIdentity`) and the account's current server-side key (`fetchIdentityPublicKey`, treating a 404/unreachable server as "no conflict"). If either differs, the UI requires an explicit "Overwrite and restore" confirmation and explains that other participants' existing chat-key wraps are bound to the specific public key and may need to be re-shared — restoring from a backup recovers your own identity after device loss, it is not a way to keep multiple devices in sync.

### v1 limits

- All chats require E2EE (`e2ee` payload mandatory on `POST /chat`).
- One device per user (`device_id = default`).
- No key rotation on member remove yet (tracked in #125): a removed member keeps any chat key they already hold and can still read messages they already fetched.
- Chat names remain plaintext.
- Legacy plaintext messages (non-envelope `data`) are shown as-is.

## Disappearing messages

Chat-level TTL only. Column `chats.disappear_after_minutes` (API `disappearAfterMinutes`), **default 60 days (86400 minutes)**. A message is live while:

`messages.created_at + disappear_after_minutes > now()`

There is no per-message `expires_at`. Changing a chat’s TTL retargets existing messages.

- **List / unread** — unchanged queries; expired rows are removed by purge.
- **Purge** — migration `000006_disappear` creates `purge_expired_messages()` and schedules it with **`pg_cron`** every minute. Local Compose and RDS Terraform both set `cron.database_name` to the app DB; on RDS enable `shared_preload_libraries=pg_cron` via a custom parameter group and reboot the instance after apply before migrating. Migration `000009_purge_key_versions` extends it: after deleting expired messages it also deletes every chat key version (and, by cascade, its wraps) that no remaining message names in its envelope `keyId`, except each chat's newest version, so members can still send into a chat whose messages have all expired.
- **Client** — default 60-day TTL on create; countdown from `createdAt` + chat TTL; local drop on a timer.

## Browser notifications

Desktop browsers only. When a `chat.unread` WebSocket event raises a chat's unread count, the client shows a `Notification` titled "New message in {chat name}" (no message text, so plaintext never reaches the OS notification center). It is suppressed for the open chat while the tab is visible. Same-chat notifications share a tag and replace each other; clicking one focuses the tab and selects that chat.

- **Enable** — signed-in users see an "Enable notifications" header button while permission is `default`; it triggers the browser's native prompt. A blocked site can be re-enabled via the address-bar lock icon, Notifications.
- **Requirements** — HTTPS (or `localhost`). The button is hidden when the API is unavailable and on Android/iOS, which need a service worker plus Web Push (tracked separately).
- **OS settings** — Do Not Disturb / Focus Assist must be off and the browser allowed in OS notification settings, or the OS hides the notification.
- **Limits** — only works while a tab is open; multiple open tabs may briefly double-notify.

## Separate WebSocket service

Realtime events are served by a separate service, `server/cmd/ws` (image `e2eetext-ws`, built from `server/Dockerfile.ws`; the container listens on `:8082` on the instance). The API no longer has a socket endpoint or an in-process hub (#178, step 5): it only publishes events to SNS and answers the WS service's token check. CloudFront must route `/api/v1/ws` to the WS service (`ws_service_enabled = true` in `envs/dev` and `envs/prod`); with it `false` that path reaches the API and answers `404`, so clients get no realtime events and fall back to REST.

- **Events.** `ws.SNSPublisher` implements `ws.EventPublisher`: one SNS message per target user and event, body `{v, type, userId, eventId, ts, data}` where `data` is the exact socket frame (IDs and counts only). Publishing is asynchronous through a bounded buffer, so a slow SNS never blocks a response; failures are logged and never become API errors. A `chat.unread` frame over 200 KiB is cut to the most recently updated chats.
- **Fan-out.** Each WS instance creates its own SQS queue (`WS_QUEUE_PREFIX` plus an instance id), lets the topic send to it, subscribes it with raw delivery and long-polls it. `/ready` turns green only after the subscription exists. Delivery is at-least-once and unordered; repeated event ids are dropped (10k ids, 5 minutes). On SIGTERM the instance unsubscribes and deletes its queue. A crashed instance leaves its queue behind (300 s message retention); the reaper Lambda for these is a later step.
- **Auth.** The client opens `/api/v1/ws?token=...` on the WS service (or sends `Authorization: Bearer ...`). The WS service has no database, so it forwards the token to the main service (`GET {WS_API_URL}/api/v1/ws/auth`, 5 second timeout) and upgrades the socket only when that answers `200` with the user id. A rejected token gets `401`; if the main service cannot answer the client gets `503` and retries. Every connect makes one validation request, so a cache can later sit in front of it without touching the database. A socket is closed after 12 hours so the client reconnects and its token is checked again.
- **Endpoints.** `GET /health` (liveness), `GET /ready`, `GET /api/v1/ws`.
- **Terraform.** `terraform/modules/ws-events` (used by `envs/dev` and `envs/prod`) creates the SNS topic `e2eetext-{env}-events` and gives the instance role `sns:Publish` on it plus the queue and subscribe permissions the WS container needs. The `e2eetext-ws` ECR repository is created in `envs/shared`; `maintenance/ecr/build-and-push.sh` pushes the image and fails before building anything if the repository does not exist yet.
- **Publishing.** The API publishes every event to SNS through `ws.SNSPublisher` when `EVENTS_TOPIC_ARN` is set (required on the instances; optional in the `maintenance/ec2` compose files and `.env.example` so local development works without AWS, where events are dropped via `ws.NopPublisher`). The client needs no switch: CloudFront routes the path, so the browser keeps using the same host and the origin check passes. Metrics: the API reports `RealtimeEventsPublished` and `RealtimeEventsFailed`; the WS service reports `WebSocketConnections` and `RealtimeFramesDelivered`.
- **Parity metrics.** With CloudWatch metrics on, each node publishes the per-minute increase of `RealtimeFramesDelivered` (frames written to sockets; the API and every WS instance report it, dimension `NodeId`). The API also publishes `RealtimeEventsPublished` (accepted by SNS) and `RealtimeEventsFailed` (rejected by SNS, dropped from a full buffer, or not encodable). `RealtimeFramesDelivered` counts successful socket writes, so it only compares the two paths when clients are split evenly; event-level parity counters are a later step.
- **CloudFront switch (step 4, dev and prod).** `maintenance/ec2/docker-compose.yml` has a `ws` service (compose profile `ws`, host port 8082, `WS_API_URL=http://server:8080`). `deploy.sh` enables the profile only when both `EVENTS_TOPIC_ARN` and `WS_QUEUE_PREFIX` (Terraform output `ws_queue_prefix`) are set in `.env` or `/etc/e2eetext/deploy.env`, and waits for `/ready`. `terraform/modules/ec2` opens `ws_service_port` to the CloudFront prefix list on a second security group (`<name>-cf-origin-ws`), because a second prefix-list rule does not fit in the 8081 group under the default 60-rule quota. `terraform/modules/static-site` takes `ws_origin_domain`, `ws_origin_http_port` and `ws_path_patterns` (default `/api/v1/ws`); when the domain is set, CloudFront adds a second origin and a behavior for that path ahead of `/api/*`. **Before enabling:** boot deploy only clones a missing checkout, and its fetch of `deploy.sh` and the CloudWatch overlay does not run when the checkout already has the CloudWatch `deploy.sh`, so an existing instance checkout keeps the old `deploy.sh` and compose file and the ws container never starts. Update the checkout on the instance by hand first (`git pull` in the repo root), add `EVENTS_TOPIC_ARN` and `WS_QUEUE_PREFIX` (Terraform outputs `events_topic_arn` and `ws_queue_prefix`; boot deploy does not write them) to `maintenance/ec2/.env` (not `/etc/e2eetext/deploy.env`: boot deploy rewrites that file to `IMAGE_TAG` and `CLOUDWATCH_LOGS_GROUP`, so the next association run drops the keys and a later `deploy.sh --remove-orphans` stops the ws container), and run `deploy.sh`; `wait_for_ws` allows 240 seconds for `/ready`. In `envs/dev` set `ws_service_enabled = true` (default `false`) only once `/ready` is healthy on port 8082, otherwise `/api/v1/ws` goes to a port with nothing listening. There is no rollback to an in-process hub any more (removed in step 5); to stop realtime delivery, stop the ws container.
- **Prod enablement.** `envs/prod` has the same `ws_events` module (topic `e2eetext-prod-events`, queue prefix `e2eetext-prod-ws-`), the same `ws_service_enabled` (default `false`) and `ws_service_port` variables, and outputs `events_topic_arn` and `ws_queue_prefix`. Applying it creates the topic, the IAM permissions and the `<name>-cf-origin-ws` security group; nothing routes to the new service until `ws_service_enabled = true`. Order for prod: apply with `ws_service_enabled = false`; update the checkout on the prod instance by hand (`git pull`), add `EVENTS_TOPIC_ARN` and `WS_QUEUE_PREFIX` from the outputs to `maintenance/ec2/.env` (not `/etc/e2eetext/deploy.env`, which boot deploy rewrites) and run `deploy.sh` (the API then publishes to SNS and the ws container starts); check `/ready` on port 8082 and the metrics `RealtimeEventsPublished`, `RealtimeEventsFailed` and `RealtimeFramesDelivered`; only then set `ws_service_enabled = true` and apply.
- **Not yet.** There are no WS alarms or queue-depth metrics, and the reaper Lambda is missing.

## Metrics

Metrics go to **Amazon CloudWatch**, namespace `E2EEText/Messenger`, at 1 minute resolution. The server exposes **no** `/metrics` endpoint and nothing new is reachable from outside AWS.

| Metric | Dimensions | Published by |
|--------|------------|--------------|
| `Messages` | `Environment` | scheduled Lambda (`lambdas/metrics`) |
| `Chats` | `Environment` | scheduled Lambda |
| `Users` | `Environment` | scheduled Lambda |
| `WebSocketConnections` | `Environment`, `NodeId` | each server node |
| `RealtimeFramesDelivered` | `Environment`, `NodeId` | each server node and WS instance (per-minute increase) |
| `RealtimeEventsPublished`, `RealtimeEventsFailed` | `Environment`, `NodeId` | each server node with `EVENTS_TOPIC_ARN` set (per-minute increase) |

- **Messages / Chats / Users** are dataset-wide counts from the shared PostgreSQL, fetched with one combined `SELECT` per run. A single EventBridge-scheduled Lambda (`rate(1 minute)`) per environment publishes them, so adding nodes never double counts. The Lambda runs in the VPC, reads the DB connection string from a Secrets Manager secret, has no function URL or API Gateway (only the EventBridge rule can invoke it), and its IAM policy allows `cloudwatch:PutMetricData` only for the namespace.
- **WebSocketConnections** is per-process state, so each server node publishes its own count (dimension `NodeId` = the node's ID) using the EC2 instance role. In CloudWatch the cluster total is `SUM` across `NodeId`. Publishing is off unless `AWS_REGION` and `METRICS_CLOUDWATCH_NAMESPACE` are set, so local dev and tests are unaffected. The instance role needs `cloudwatch:PutMetricData` for the namespace (`terraform/modules/ec2`, `metrics_namespace`; requires the module to manage the IAM role).
- **Viewing:** CloudWatch console, Metrics, All metrics, namespace `E2EEText/Messenger`.
- **Deploying the Lambda:** build the package with `lambdas/metrics/build.sh` (writes `lambdas/metrics/build/metrics.zip`; CI builds it too), create a Secrets Manager secret whose string value is the environment's `DATABASE_URL`, then set `metrics_database_url_secret_arn` in the env's tfvars and apply. `metrics_enabled` defaults to `true`, but an empty ARN skips the Lambda instead of planning an IAM policy with `Resource = ""`. Set `metrics_enabled = false` to skip it explicitly (`terraform/modules/metrics`). Dig creates the `monitoring` and `secretsmanager` interface VPC endpoints and allows TCP 443 from the Lambda and from every security group on the EC2 instance (private DNS sends `PutMetricData` to the monitoring endpoint). Prod does not create a second pair (`metrics_create_vpc_endpoints` defaults to false there): AWS allows one private-DNS endpoint per service per VPC. Prod opens the existing group `dev-ec2-metrics-endpoints` instead. The module also opens RDS port 5432 to the Lambda's security group. The RDS module keeps the app and CloudShell rules as standalone rules, not inline on the security group, so that Lambda permission is not revoked on the next apply. Prod keeps the CloudShell self-rule (`rds_ingress_allow_self`, default true).
- A dashboard is not part of this change. The server-error alarm is under [Logs in CloudWatch](#logs-in-cloudwatch).

## Logs in CloudWatch

Production logs are kept in **Amazon CloudWatch Logs**. The server writes structured JSON (`log/slog`) to stdout. On EC2, Docker's `awslogs` driver ships that output to a log group, so the server code has no AWS dependency for logging.

- **Server log group:** `/e2eetext/<env>/server` (for example `/e2eetext/prod/server`), created by `terraform/modules/server-logs` with 30 days of retention (`server_logs_retention_days`) and an optional KMS key (`server_logs_kms_key_id`). Each container writes its own stream, named `<container name>/<container id>`.
- **How it is switched on:** `maintenance/ec2/deploy.sh` adds the overlay `maintenance/ec2/docker-compose.cloudwatch.yml` only when `CLOUDWATCH_LOGS_GROUP` is set. On Terraform-managed instances the boot deploy writes that variable into `/etc/e2eetext/deploy.env` (`log_group_name` on `terraform/modules/ec2`). For a hand-managed instance, set it in `maintenance/ec2/.env`. Without it, Docker keeps the default `json-file` driver. On an existing checkout (boot deploy never pulls one), the boot deploy fetches only the overlay and `deploy.sh` from the configured branch when logging is enabled and the overlay is missing or `deploy.sh` does not yet mention `CLOUDWATCH_LOGS_GROUP`. Once both files are present, later changes to them are not pulled automatically; update the checkout by hand. If that fetch fails the server stays on `json-file`. The overlay sets the log options `mode: non-blocking` and `max-buffer-size: 4m` under `options`, so a CloudWatch outage drops buffered lines instead of stalling the server. `docker logs` and `docker compose logs` keep working on the box.
- **WS service log group (#191):** the separate `ws` container ships to its own group `/e2eetext/<env>/ws` (module `ws_logs` in `envs/dev` and `envs/prod`, same retention and KMS key as the server group, own error alarm (see Error alarm below), created together with the server group by `server_logs_enabled`). `terraform/modules/ec2` takes `log_group_name_ws`; boot deploy writes `CLOUDWATCH_LOGS_GROUP_WS` into `/etc/e2eetext/deploy.env`, and `deploy.sh` then adds the overlay `maintenance/ec2/docker-compose.cloudwatch-ws.yml` (same `non-blocking`, `4m` options). Without the variable, ws stays on `json-file`. The overlay is only applied when `docker-compose.yml` in the checkout defines the `ws` service (`deploy.sh` and boot deploy both check), so an older checkout is left alone. The quiet `/ready` logging ships in the `e2eetext-ws` image: build and push it (`maintenance/ecr/build-and-push.sh`) and redeploy before expecting the probe noise to stop. For a hand-managed instance, set `CLOUDWATCH_LOGS_GROUP_WS` in `maintenance/ec2/.env`. Boot deploy fetches the ws overlay and `deploy.sh` on an existing checkout under the same rule as the server overlay. Apply Terraform as a separate reviewed step.
- **Probe logging:** the request log skips `GET`/`HEAD /health` unless its status changes, and skips `/ready` (any method) while the status is 200. A non-200 `/ready` is logged on every call.
- **Permissions:** the instance role gets `logs:CreateLogStream` and `logs:PutLogEvents` on the server log group and, when set, the ws log group only. The group is pre-created, so `logs:CreateLogGroup` is not granted.
- **Dev:** off by default. Set `server_logs_enabled = true` in `terraform/envs/dev` to opt in (groups `/e2eetext/dev/server` and `/e2eetext/dev/ws`). Prod defaults to on.
- **Database logs:** prod exports the RDS `postgresql` and `upgrade` logs (`rds_enabled_cloudwatch_logs_exports`, set to `[]` to turn off). The groups `/aws/rds/instance/<identifier>/<type>` are managed by `terraform/modules/rds` with `rds_cloudwatch_logs_retention_days` (default 30) so RDS does not create them with no expiry. Enabling exports modifies the live instance: apply it as a separate, reviewed `terraform apply`. If a group already exists, import it first (`terraform import 'module.rds.aws_cloudwatch_log_group.export["postgresql"]' /aws/rds/instance/<identifier>/postgresql`).
- **Error alarm:** a metric filter on `{ $.level = "ERROR" }` publishes `ServerErrorLogs-<env>` (namespace `E2EEText/Messenger`). The alarm `<name_prefix>-server-errors` fires at 1 or more error lines in 5 minutes (`alarm_threshold`, `alarm_period_seconds` in the module) and notifies the SNS topic `<name_prefix>-server-errors`. Set `server_logs_alarm_email` to subscribe an address (AWS emails a confirmation that must be accepted), or subscribe to the topic out of band. `server_logs_alarm_enabled = false` skips the filter, alarm, and topic. The ws group has its own filter and alarm (`<name_prefix>-ws-server-errors`, metric `WsErrorLogs-<env>`) that notifies the same topic, so one subscription covers both; the same switch turns it off.
- **Privacy:** the app is end-to-end encrypted, so logs must not hold message content, tokens, or keys. The server logs only request method, path (no query string), status, duration, node ID, and the internal user ID on WebSocket connect and disconnect. The OIDC subject and provider are no longer logged. Keep that rule when adding log lines.
- **Viewing:** CloudWatch console, Logs, Log groups, or Logs Insights, for example `fields @timestamp, msg | filter level = "ERROR" | sort @timestamp desc`.

## Authentication flow

```
Browser → GET /api/v1/auth/google/login
       → Google consent screen
       → GET /api/v1/auth/google/callback?code=…&state=…
       → Server verifies token
       → Redirect to /oauth/callback#id_token=…&provider=google
       → Client stores ID token in localStorage
       → Client GET /api/v1/user?subject=…&oidc_provider_id=…; POST /api/v1/user if missing (identity from token)
       → Subsequent API calls send Authorization: Bearer <id_token>
```

The server verifies the ID token against the provider issuer on each protected request and reads user claims (`sub`, `email`, `name`) from the token — no server-side sessions.

Apple follows the same flow with two differences, both driven by its `oidc_providers` row rather than special-cased Go code: the consent screen `POST`s back to the callback URL (`response_mode=form_post`) instead of a 302 redirect, and — only on the very first authorization for a given Apple user — that `POST` carries a one-time `user` JSON field (name only; the server requests just the `name` scope, not `email` — it doesn't keep the user's email address); Apple's ID token itself never carries a name claim at all. The server parses that one-time field and forwards the name to the client via the callback redirect (`&name=…`), which relays it on the next `POST /api/v1/user` call; the server only uses it if the verified ID token didn't already carry a name.

## Database

Schema is defined in a single migration:

```
server/internal/database/migrations/000001_init.up.sql
```

Tables:

- **oidc_providers** — `id`, `name`, `link`, `picture` (BYTEA), `scopes` (space-separated, e.g. `openid profile`), `response_mode` (nullable, e.g. `form_post`), `client_secret_strategy` (`static` or `private_key_jwt`)
- **users** — linked to an OIDC provider via `oidc_provider_id` + `subject`

Google and Apple are inserted as the default providers (migrations `000001_init` and `000007_apple_oidc`). Provider-specific OAuth peculiarities (scopes, response mode, client authentication) are data on the row, not hardcoded per-provider branches in Go — a new provider is a migration + `server/config.json` credentials, not a code change.

## Development

### Build

```bash
# Server
cd server && go build ./...

# Client
cd client && npm run build
```

### Test

```bash
# Server
cd server && go test ./...

# Client
cd client && npm test
```

### Integration tests (server, real Postgres)

`server/internal/integration` exercises the real HTTP handlers, real Postgres
repositories, and real auth verification — no mocks — against a mock OIDC
issuer that mints real signed ID tokens, so the exact same middleware chain
production traffic hits gets exercised. It's build-tag gated (`integration`)
so it's never compiled or run by the default `go test ./...`.

```bash
docker run -d --name e2eetext-integration-db \
  -e POSTGRES_USER=messenger -e POSTGRES_PASSWORD=messenger -e POSTGRES_DB=messenger \
  -p 55432:5432 postgres:16-alpine

cd server
INTEGRATION_DATABASE_URL="postgres://messenger:messenger@127.0.0.1:55432/messenger?sslmode=disable" \
  go test -tags=integration ./internal/integration/...
```

Migrations run automatically on first connect. Tests skip (not fail) if
`INTEGRATION_DATABASE_URL` (or `DATABASE_URL`) isn't set.

The API publishes realtime events to SNS, so the harness points it at a
local fake SNS endpoint (`AWS_ENDPOINT_URL`) that records each published
event. The event tests read the frames published for a user from it; the
WebSocket delivery itself is covered by the `ws` and `wsserver` unit tests and
the Playwright suite.

### End-to-end tests (client, real browser)

`client/e2e` drives a real Chromium browser through two independently
signed-in profiles — real OAuth authorization-code flow (against a
throwaway mock identity provider, `mockoidc`), a real Go server,
real Postgres, and real client-side ML-KEM/AES-GCM crypto — creating a chat
and exchanging a message to prove E2EE actually round-trips between two
separate browser identities, not just that the UI renders.

```bash
docker run -d --name e2eetext-e2e-db \
  -e POSTGRES_USER=messenger -e POSTGRES_PASSWORD=messenger -e POSTGRES_DB=messenger \
  -p 55433:5432 postgres:16-alpine

cd client
npx playwright install chromium   # first run only
E2E_DATABASE_URL="postgres://messenger:messenger@127.0.0.1:55433/messenger?sslmode=disable" \
  npm run test:e2e
```

`client/e2e/global-setup.ts` boots the mock identity provider, the Go
server, and `vite dev` itself — no separate `npm run dev` needed. Point it
at a disposable database; each run seeds an "OIDC" sign-in provider and
creates fresh random test users, so it's safe to reuse the same one across
runs. This suite is comprehensive rather than fast (real network round
trips, real crypto, two full sign-ins) — on a loaded machine, prefer the
Go integration suite above for quick iteration and treat this one as a
pre-release sanity check.

Set `E2E_LOCALSTACK_URL` (for example `http://127.0.0.1:4566`), which the
suite requires because the API no longer serves the socket: the separate
WebSocket service delivers events. Start localstack with SNS and SQS
(`docker run -d -p 4566:4566 -e SERVICES=sns,sqs localstack/localstack:3.8.1`),
then `global-setup.ts` creates the SNS topic, starts `server/cmd/ws` on
`:8082`, gives the API `EVENTS_TOPIC_ARN` and `AWS_ENDPOINT_URL`, and
proxies `/api/v1/ws` to the ws service (`E2E_WS_TARGET` in `vite.config.ts`,
the same switch CloudFront makes). The golden-path spec then asserts Bob's
browser receives a realtime frame and that the ws service's request log
(teed to a file by `global-setup.ts`) shows the socket upgrade. CI
(`.github/workflows/e2e.yml`) starts localstack and sets the variable.

`global-setup.ts` also seeds a "GoogleE2E" provider pointing at the same
Google-shaped default mode as "OIDC" (GET-redirect authorize, static client
secret, ID token carries a `name` claim directly), kept as its own
name/slug so `e2e/google-sign-in.spec.ts` — which exercises a person
authorizing via that provider end-to-end, including that the ID token's
`name` claim registers as their initial display name — doesn't share
provider state with `golden-path.spec.ts`'s use of "OIDC".

`mockoidc` also serves an "Apple-like" mode under `/apple` (form_post
response, one-time name/email payload, `private_key_jwt` client
authentication) — `global-setup.ts` seeds a second "AppleE2E" provider
pointing at it and feeds the server a matching EC keypair, so
`e2e/apple-sign-in.spec.ts` exercises the real `private_key_jwt` code path
against the mock rather than a bypass. It leaves the default "OIDC"
provider and `golden-path.spec.ts` untouched.

### Client dev proxy

Vite proxies `/api` and `/health` to `http://localhost:8080`, so the browser uses a single origin (`localhost:5173`) during development. The API no longer serves the WebSocket, so `npm run dev` gets no realtime events (chats and messages show up when refetched over REST) unless the WS service runs too (`server/cmd/ws` with `EVENTS_TOPIC_ARN`, `WS_QUEUE_PREFIX` and `WS_API_URL`, for example against localstack) and `E2E_WS_TARGET=http://localhost:8082` is set for Vite, the same switch the e2e suite uses.

### Ports

| Service    | Port  |
|------------|-------|
| Frontend   | 5173  |
| Backend    | 8080  |
| PostgreSQL | 5432  |

If port 5432 is already in use, change the mapping in `docker-compose.yml` and update `DATABASE_URL` accordingly.

## Production on AWS (single EC2 + CloudFront)

Run the app on **one EC2 instance** with **PostgreSQL outside the instance** (recommended: [Amazon RDS](https://aws.amazon.com/rds/postgresql/)). **CloudFront** terminates HTTPS. The client files come from S3. The API, WebSocket, `/sitemap.xml`, and `/robots.txt` go from CloudFront to the instance on port 8081. See [Static client on S3 + CloudFront](#static-client-on-s3--cloudfront).

```
Browser → CloudFront (HTTPS)
              ├─ /api/*, /sitemap.xml, /robots.txt → EC2:8081 → server
              └─ everything else                   → S3
           RDS PostgreSQL
```

CloudFront sets a custom `X-Forwarded-Proto: https` origin header and also forwards `CloudFront-Forwarded-Proto` (origin request policy `Managed-AllViewerAndCloudFrontHeaders-2022-06`). The server uses `CloudFront-Forwarded-Proto` when present, otherwise `X-Forwarded-Proto`, plus the forwarded `Host`, for OAuth redirects and `Secure` cookies. The hop from CloudFront to the instance is HTTP, and port 8081 accepts traffic only from CloudFront's origin-facing addresses.

### 1. Create RDS PostgreSQL

- Engine: PostgreSQL 16
- Database name: `messenger`
- Note the endpoint, username, and password
- Security group: allow **inbound TCP 5432** from the EC2 security group (or EC2 private IP)
- Keep RDS in the same VPC as EC2; do not expose PostgreSQL to the public internet

`terraform/modules/rds` ([Infrastructure as code (Terraform)](#infrastructure-as-code-terraform) below) can manage this instance's subnet group, security group, and `pg_cron` parameter group going forward, but is not yet imported against either environment — this manual walkthrough remains the documented path until that import is confirmed zero-diff.

**Enable `pg_cron` before the first deploy.** Migration `000006_disappear` runs `CREATE EXTENSION pg_cron` automatically when the server starts, so do all of the following **before** the first `bash maintenance/ec2/deploy.sh`:

1. Check AWS's RDS PostgreSQL extension-version support matrix for the major/minor version and region you are provisioning, and confirm `pg_cron` is supported. Support is version- and region-specific, so re-confirm at provisioning time; this README cannot verify it for you.
2. Create a **custom** DB parameter group for your engine family (the default `postgres*` groups cannot be edited) and set `shared_preload_libraries` to `pg_cron` and `cron.database_name` to `messenger`. Associate the group with the instance (or use `terraform/modules/rds` once imported).
3. **Reboot the RDS instance.** `shared_preload_libraries` is a static parameter and only takes effect after a reboot.
4. Connect as the master user and confirm: `SHOW shared_preload_libraries;` lists `pg_cron`.

If you skip this, the server crash-loops on startup with a `pg_cron` / `shared_preload_libraries` error (see Troubleshooting below).

Connection string example:

```text
postgres://messenger:PASSWORD@your-db.region.rds.amazonaws.com:5432/messenger?sslmode=require
```

The server runs migrations automatically on startup.

### 2. Create ECR repositories

The documented path is now `terraform apply` — see [Infrastructure as code (Terraform)](#infrastructure-as-code-terraform) below, which also codifies the GitHub Actions OIDC role used by `build-images.yml`. The script below remains as a manual fallback/bootstrap option:

On your **local machine** (AWS CLI configured):

```bash
cp maintenance/ecr/.env.example maintenance/ecr/.env
# edit AWS_ACCOUNT_ID and AWS_REGION

bash maintenance/ecr/create-repos.sh
```

Creates `e2eetext-server`, `e2eetext-client` and `e2eetext-ws` repositories in ECR.

### 3. Build images locally and push to ECR

On your **local machine**:

```bash
bash maintenance/ecr/build-and-push.sh
```

This builds the `server` and `e2eetext-ws` Docker images and pushes them to ECR. The client is not an image any more: it is published as static files (see Publishing the client). Set `IMAGE_TAG` in `maintenance/ecr/.env` to version releases (default: `latest`). On Apple Silicon Macs, `DOCKER_PLATFORM=linux/amd64` is set by default for EC2. The script stops before building if `e2eetext-ws` cannot be read; apply `terraform/envs/shared` first so that repository exists.

Requires IAM permissions: `ecr:GetAuthorizationToken`, `ecr:BatchCheckLayerAvailability`, `ecr:BatchGetImage`, `ecr:GetDownloadUrlForLayer`, `ecr:PutImage`, `ecr:InitiateLayerUpload`, `ecr:UploadLayerPart`, `ecr:CompleteLayerUpload`, `ecr:DescribeImages`. Docker 29 checks the manifest with HEAD before uploading it, and ECR returns 403 without `BatchGetImage` and `GetDownloadUrlForLayer`. `DescribeImages` confirms the `e2eetext-ws` repository is readable before either image is built. The CI role also uses it in `build-images.yml` to skip existing tags.

Use the **same client image** on prod and dev. The dev banner is controlled at **deploy time**, not build time:

- Mount `maintenance/ec2/config/instance.json` into the client container (see `docker-compose.yml`).
- **Production EC2:** `cp maintenance/ec2/config/instance.production.example.json maintenance/ec2/config/instance.json`
- **Development EC2:** `cp maintenance/ec2/config/instance.development.example.json maintenance/ec2/config/instance.json`

The client fetches `/instance.json` at runtime.

Nothing in front of the SPA injects that file; it belongs in the client with deploy-time config (same idea as server `config.json`).

### 4. Create EC2

- AMI: Amazon Linux 2023 or Ubuntu
- Instance type: `t3.small` or larger
- IAM role: attach **AmazonEC2ContainerRegistryReadOnly** (so EC2 can pull from ECR). For Terraform-managed boot deploy (below), also **AmazonSSMManagedInstanceCore**.
- Security group inbound:
  - **22** — SSH (your IP only), if you use SSH
  - **8081** — server, from the CloudFront origin-facing prefix list only

Do **not** expose 80/443 or 8081 to the internet. `/health` is not routed through CloudFront (the public site returns the SPA page there); it answers only on the instance and inside the VPC. CloudFront is the public HTTPS endpoint. Terraform adds a separate security group for port 8081 (`<name>-cf-origin`). When `ws_service_port` is set, it adds a second group for that port (`<name>-cf-origin-ws`). The CloudFront prefix list currently has 52 entries and the inbound-rules quota is 60, so each of those groups can hold only one prefix-list rule. If apply reports `RulesPerSecurityGroupLimitExceeded`, raise that quota and apply again.

### 5. Publish the client and point CloudFront at the instance

Request the CloudFront certificate in **us-east-1** (see [Static client on S3 + CloudFront](#static-client-on-s3--cloudfront)). `terraform apply` in `terraform/envs/dev` or `terraform/envs/prod` creates the distribution, allows CloudFront to reach port 8081, and **deletes that environment's Application Load Balancer**. Do that apply when a few minutes of API errors are acceptable: CloudFront switches origin while the load balancer is removed.

### 6. Deploy on EC2

```bash
git clone <your-repo-url> e2eetext
cd e2eetext

sudo bash maintenance/ec2/setup-docker.sh
# log out and back in so docker group applies

# AWS CLI on EC2 (for ECR login) — Amazon Linux:
sudo dnf install -y awscli
# Ubuntu: sudo apt install -y awscli

cp maintenance/ec2/.env.example maintenance/ec2/.env
cp maintenance/ec2/config/config.example.json maintenance/ec2/config/config.json
```

Edit `maintenance/ec2/.env`:

| Variable | Example |
|----------|---------|
| `DATABASE_URL` | RDS connection string above |
| `AWS_ACCOUNT_ID` | same as in `maintenance/ecr/.env` |
| `AWS_REGION` | e.g. `us-east-1` |
| `IMAGE_TAG` | `latest` (or the tag you pushed) |
| `METRICS_CLOUDWATCH_NAMESPACE` | optional, e.g. `E2EEText/Messenger` — enables [CloudWatch metrics](#metrics) |
| `METRICS_ENVIRONMENT` | optional, `dev` or `prod` |
| `CLOUDWATCH_LOGS_GROUP` | optional, e.g. `/e2eetext/prod/server` — ships server logs to [CloudWatch Logs](#logs-in-cloudwatch) |
| `CLOUDWATCH_LOGS_GROUP_WS` | optional, e.g. `/e2eetext/prod/ws` — ships the ws container logs to its own [CloudWatch Logs](#logs-in-cloudwatch) group |

Edit `maintenance/ec2/config/config.json` with Google OAuth `client_id` and `client_secret`. `sitemap.hosts` and `sitemap.paths` in that file are the public names and pages written into `/sitemap.xml`; copy them from `config.example.json` when the file was created before that object existed. Omitting `sitemap` keeps the built-in list (`e2eetext.com`, `.io`, `.net`, `.org`, `dev.e2eetext.com`, and `/`, `/privacy`, `/terms`, `/roadmap`, `/encryption`, plus the `/guides/` pages and `/contact`). An older `sitemap.paths` that stops at `/roadmap` still gains `/encryption`, `/contact`, and any guide path it does not already name. `/robots.txt` allows the whole site and names that sitemap.

Pull images from ECR and start:

```bash
bash maintenance/ec2/deploy.sh
```

To update after a new push:

```bash
# locally
bash maintenance/ecr/build-and-push.sh

# on EC2
IMAGE_TAG=latest bash maintenance/ec2/deploy.sh
```

#### Boot-time pull + start (Terraform-managed)

`terraform/envs/dev` and `terraform/envs/prod` manage boot deploy by default:

- IAM instance profile with **AmazonEC2ContainerRegistryReadOnly** + **AmazonSSMManagedInstanceCore**
- SSM Association installs `e2eetext.service` (ECR login → `deploy.sh`, which pulls the server image and starts it). The EC2 client container is gone; the client is the CloudFront site.
- **One deployed version per environment** (dig and prod may differ). The same string is the server image tag and the CloudFront client directory:

```hcl
# dig — terraform/envs/dev/version.tf
locals {
  deployed_version = "v0.5.17"
}

# prod — terraform/envs/prod/version.tf
locals {
  deployed_version = "v0.5.17"  # may differ from dig
}
```

Edit the relevant `version.tf` and `terraform apply` that env. Apply replaces the SSM association and waits up to 15 minutes for the server health check, and points CloudFront at the directory of the same name. That run writes `/etc/e2eetext/deploy.env`, pulls the server image, and removes a client container left over from the old compose file. A failed rollout fails the apply.

On first launch (and on the SSM association, which runs the same script), the instance installs Docker, git, and the AWS CLI when those commands are missing, and `git clone`s `https://github.com/HrrrXppp/e2eetext.git` branch `main` into `/home/ec2-user/e2eetext` when that path is not already a checkout. An existing checkout is left as-is. `maintenance/ec2/.env`, `config/config.json`, and `config/instance.json` are gitignored, so they are still placed on the box by hand — without them `deploy.sh` exits and `start_now` fails until they exist. After the first apply attaches IAM, wait until the instance is SSM-managed before expecting the association to succeed. `user_data` stays `ignore_changes` for brownfield — dig is not replaced.

Emergency/manual fallback (not the normal path): `sudo IMAGE_TAG=v0.5.17 bash maintenance/ec2/install-boot-service.sh`.

Point DNS `app.example.com` at the CloudFront distribution (`static_site_domain_name`), not at the instance.

### AdSense and SEO static files

The client serves `/contact`, `/privacy` and `/terms` (draft policy pages; review them legally before relying on them), `/roadmap` (four planned milestones with quarter and status badges, edited in `client/src/app/RoadmapPage.tsx`), `/encryption` (plain-language overview of the E2EE design with a technical appendix, `client/src/app/EncryptionPage.tsx`; keep its parameters in step with the section below), `/guides` (the guide index, `client/src/app/GuidesPage.tsx`), and the articles linked from that page (`/guides/what-the-server-can-see`, `/guides/chat-keys`, `/guides/disappearing-messages`, `/guides/identity-backup`, `/guides/who-you-are-talking-to`, edited in `client/src/app/guides.tsx`). The footer links the legal pages, the roadmap, encryption, guides, and Contact (the `/contact` page, `client/src/app/ContactPage.tsx`: help and marketing emails as mailto links with copy buttons, and the GitHub issues link). `client/public/ads.txt` authorizes Google (`pub-8559868695202171`) to sell ads on this site. The AdSense script is added when `/encryption` or an individual guide mounts and removed when it unmounts, so the home page, the guide index, the legal pages, the chat app, and the roadmap do not carry it. The server generates `/sitemap.xml` and `/robots.txt` from the request `Host`, so those two files are not in the client image. Which hosts and pages are listed comes from `sitemap` in the JSON file at `CONFIG_PATH` (`sitemap.hosts`, `sitemap.paths`; the first host is used when the request host is not in the list). `server/config.example.json` and `maintenance/ec2/config/config.example.json` set `e2eetext.com`, `e2eetext.io`, `e2eetext.net`, `e2eetext.org`, and `dev.e2eetext.com`, and the paths `/`, `/privacy`, `/terms`, `/roadmap`, `/encryption`, `/guides`, the five guide articles, and `/contact`. Omitting `sitemap` uses that same built-in list, so an existing `config.json` still starts. Each response lists only the host that was requested. A sitemap that names a different host is rejected by search consoles. CloudFront serves `/privacy`, `/terms`, `/roadmap`, `/encryption`, and `/ads.txt` from S3, and forwards `/robots.txt` and `/sitemap.xml` to the server. A cookie-consent mechanism is still needed once ads are actually served.

### 7. Google OAuth

In [Google Cloud Console](https://console.cloud.google.com/) → Credentials, add **Authorized redirect URI**:

`https://app.example.com/api/v1/auth/google/callback`

(Use your real domain. Local dev uses `http://localhost:5173/api/v1/auth/google/callback`.)

### 8. Verify

```bash
curl https://app.example.com/api/v1/auth/providers
```

Open `https://app.example.com` in the browser and sign in.

Then confirm the disappearing-messages purge job on RDS (connect with `psql "$DATABASE_URL"`):

```sql
SELECT jobname, schedule, active FROM cron.job;
SELECT status, return_message, start_time FROM cron.job_run_details ORDER BY start_time DESC LIMIT 5;
```

The first query should list `purge-expired-messages` as active. The second should show recent runs (about one per minute) with status `succeeded`; repeated `failed` rows mean the purge is erroring.

### Files

| Path | Purpose |
|------|---------|
| `maintenance/ecr/.env.example` | AWS account, region, image tag |
| `maintenance/ecr/create-repos.sh` | Create ECR repositories |
| `maintenance/ecr/build-and-push.sh` | Build locally and push to ECR |
| `maintenance/ec2/docker-compose.yml` | Pull ECR images; expose 8080/8081 for ALB |
| `maintenance/ec2/docker-compose.cloudwatch.yml` | Optional overlay: ship server logs to CloudWatch ([Logs in CloudWatch](#logs-in-cloudwatch)) |
| `maintenance/ec2/docker-compose.cloudwatch-ws.yml` | Optional overlay: ship ws container logs to their own CloudWatch group |
| `maintenance/ec2/deploy.sh` | ECR login, pull, and start on EC2 |
| `maintenance/ec2/e2eetext.service` | systemd unit template (boot pull + start) |
| `maintenance/ec2/install-boot-service.sh` | Install/enable the boot unit on the instance |
| `maintenance/ec2/.env.example` | `DATABASE_URL`, ECR settings |
| `maintenance/ec2/setup-docker.sh` | Install Docker on a fresh EC2 |

`maintenance/ec2/.env` and `maintenance/ecr/.env` are gitignored — do not commit credentials.

### Troubleshooting deploy

**`not a directory` when mounting config:** Docker created a folder at `server/config.json` because the file did not exist on the first run. Fix:

```bash
docker compose --env-file maintenance/ec2/.env -f maintenance/ec2/docker-compose.yml down
rm -rf server/config.json
cp maintenance/ec2/config/config.example.json maintenance/ec2/config/config.json
# edit OAuth credentials in maintenance/ec2/config/config.json
bash maintenance/ec2/deploy.sh
```

**Server won't start:** `docker compose --env-file maintenance/ec2/.env -f maintenance/ec2/docker-compose.yml logs server`

| Log message | Fix |
|-------------|-----|
| `database unavailable` | `DATABASE_URL`, RDS security group port 5432 from EC2 |
| `load config` | `CONFIG_PATH` must point to a valid JSON file (e.g. `maintenance/ec2/config/config.json` on EC2) |
| `exec format error` | Rebuild with `DOCKER_PLATFORM=linux/amd64` |
| `can only create extension in database postgres` / `run migrations` on `000006` | `DATABASE_URL` must be the **app** DB. On RDS, use a custom parameter group with `cron.database_name` = that app DB and `shared_preload_libraries=pg_cron`, then reboot the instance after apply before deploy. If `schema_migrations` is dirty at version 6, set `version=5, dirty=false` and redeploy. |

## Static client on S3 + CloudFront

The client is plain static files, so it does not need a running container. [#28](https://github.com/HrrrXppp/e2eetext/issues/28) moves it to a private S3 bucket behind CloudFront, defined in `terraform/modules/static-site` and instantiated by `terraform/envs/dev` and `terraform/envs/prod`:

```
Browser → CloudFront (your hostnames, us-east-1 ACM certificate)
              ├─ /assets/*                    → S3 <version>/assets/ (hashed files, cached one year)
              ├─ /api/*, /sitemap.xml,
              │  /robots.txt                  → EC2:8081 → server (HTTP, no cache, Host and cookies forwarded)
              └─ everything else              → S3 <version>/ (index.html, ads.txt, instance.json)
```

- **SPA routes.** A CloudFront Function rewrites extension-less paths (`/chats`, `/roadmap`, `/oauth/callback`) to `/index.html`. Paths with a file extension are not rewritten, and the server paths never run the function, so an unknown API path still returns the server's own 404.
- **One host.** The browser keeps talking to one hostname, so there are no CORS or cookie changes. WebSocket upgrades on `/api/v1/ws` work through CloudFront. The viewer `Host` is forwarded to the instance, so the server still builds the sitemap for the requested host. The origin hop is HTTP, so the server takes the scheme from `CloudFront-Forwarded-Proto` or, failing that, `X-Forwarded-Proto`. The chat client sends a heartbeat every 30 seconds, inside CloudFront's 60-second origin timeout.
- **Versioned directories.** Each release is uploaded to its own directory in the bucket, named like the server image tag: `vX.Y.Z` when published from `main`, the short commit otherwise. CloudFront serves that directory through the S3 origin path. The path and the server image are the same `deployed_version` in `terraform/envs/{dev,prod}/version.tf`. Publishing a release does not change what visitors get: set that local and `terraform apply` to switch (and to roll back). That apply also pulls the server image of the same name. Old directories are not deleted automatically; remove them from the bucket by hand once they are no longer needed.
- **Caching.** `/assets/*` is uploaded with `max-age=31536000, immutable`. `index.html`, `ads.txt` and `instance.json` are uploaded with `no-cache`, so the files that keep their name are always revalidated.
- **`instance.json`** (the dev banner) is an S3 object written at publish time from `maintenance/ec2/config/instance.development.example.json` (dev) or `instance.production.example.json` (prod). No bind mount is involved.
- **Certificate.** CloudFront only accepts certificates from `us-east-1`. Leave `static_site_certificate_arn` empty and `terraform apply` requests one for `static_site_aliases` plus a `www` name for each of them (dev: `dev.e2eetext.com` and `www.dev.e2eetext.com`; prod: `e2eetext.com`, `.org`, `.net`, `.io`, and `www` on each). A request for a `www` name redirects to the same host without that prefix. This account has no Route 53 zones, so while apply waits (up to 45 minutes) add the CNAMEs from output `static_site_certificate_dns_validation` at the DNS host. Until those `www` names are on the certificate, Cloudflare's connection to CloudFront fails the TLS handshake and visitors see HTTP 525.
- **Buckets.** Defaults are `e2eetext-dev-static-site` and `e2eetext-prod-static-site` (`static_site_bucket_name` in each env). Bucket names are global, so change them if taken, and keep `static_site_bucket_names` in `terraform/envs/shared` identical so the GitHub Actions role can upload to them. Apply `envs/shared` first; it also grants `cloudfront:CreateInvalidation` and gives the plan role read access.

### Publishing the client

**Deploy client (S3 + CloudFront)** (`.github/workflows/deploy-client.yml`) starts by itself when a version bump (`VERSION`) lands on `main`, like `build-images.yml`, and uploads that directory to both the dev and prod buckets. To re-publish one environment, run it from the Actions tab and pick `dev` or `prod` (prod runs from `main` only). It builds `client/dist`, syncs hashed assets, then the remaining files, and writes `instance.json`, all into the `vX.Y.Z` (or short-commit) directory, then invalidates `/index.html`, `/ads.txt`, and `/instance.json`. The run summary prints the directory name to put in `deployed_version`. It assumes the existing `AWS_ROLE_ARN` role and needs four more repository secrets, taken from the Terraform outputs `static_site_bucket_name` and `static_site_distribution_id`:

`STATIC_SITE_BUCKET_DEV`, `STATIC_SITE_DISTRIBUTION_ID_DEV`, `STATIC_SITE_BUCKET_PROD`, `STATIC_SITE_DISTRIBUTION_ID_PROD`

### Cutover

The change is staged so nothing breaks while it is rolled out:

1. Apply `envs/shared`, then `envs/dev` / `envs/prod`. The distribution serves the client from S3 and the API from the instance. That apply deletes the environment's load balancer, so do it when a few minutes of API errors are acceptable. Public hostnames that already point at CloudFront stay pointed there.
2. Run the publish workflow, set `deployed_version` in that env's `version.tf` to the directory it printed and apply, then check the distribution on its `*.cloudfront.net` name (output `static_site_domain_name`): `/`, `/chats`, `/roadmap` and `/oauth/callback` return the SPA, `/assets/<file>` returns the file, `/instance.json` shows the right environment. The same apply pulls the server image of that name.
3. Switch each public hostname's DNS (CNAME / ALIAS) to `static_site_domain_name` at the DNS host if it is not already. Check `/sitemap.xml` and `/robots.txt` on every hostname, a WebSocket connection, and the dev banner.
4. There is no load balancer to point DNS back at. The instance no longer runs a client container.

## Infrastructure as code (Terraform)

AWS infrastructure is being migrated from the manual/scripted setup above to Terraform, in phases tracked by [#27](https://github.com/HrrrXppp/e2eetext/issues/27):

- **Phase 1 (done):** `terraform/envs/shared` — the two ECR repositories and the GitHub Actions OIDC role/policy, all account-wide with no dev/prod split.
- **Phase 2 (done):** `terraform/envs/{dev,prod}` — networking and EC2, which are genuinely per-environment. The Application Load Balancer that phase imported is removed by the next apply.
- **Phase 3 (module built, not yet imported):** `terraform/modules/rds` and `terraform/envs/{dev,prod}` — RDS PostgreSQL, its subnet group, security group, and a parameter group carrying the `pg_cron` settings from [#20](https://github.com/HrrrXppp/e2eetext/issues/20)'s plan (`shared_preload_libraries=pg_cron`, `cron.database_name`). Unlike Phases 1/2, this phase was implemented with **no AWS credentials available**, so none of the live RDS instance's real config (engine version, instance class, storage, subnet/parameter group names, ...) could be audited or verified. Every identifying RDS variable in `terraform/envs/{dev,prod}` is therefore required with no default — see [Phase 3 — RDS: not yet imported](#phase-3--rds-not-yet-imported) below for what's needed before the first `terraform import`/`apply`.

This repo is the last phase tracked by #27 — once Phase 3's import is confirmed zero-diff and merged, #27 closes.

```
terraform/
├── modules/
│   ├── ecr/            # the e2eetext-server / e2eetext-client repos
│   ├── github-oidc/    # OIDC provider + IAM role/policy for build-images.yml
│   ├── network/         # data-source lookup of the VPC/subnets to deploy into
│   ├── ec2/              # instance + security groups + IAM instance profile
│   ├── static-site/      # S3 bucket + CloudFront for the client and the API origin
│   ├── server-logs/      # server (and ws) CloudWatch log group, error metric filter, alarm, SNS topic
│   └── rds/              # DB instance + subnet group + security group + pg_cron parameter group
└── envs/
    ├── shared/          # root config instantiating ecr + github-oidc (Phase 1)
    ├── dev/              # root config instantiating network + ec2 + rds + static-site for dev (Phase 2/3, #28)
    └── prod/             # same, for prod (Phase 2/3, #28)
```

`terraform/modules/network` is deliberately data-source-only (it never creates/modifies/destroys a VPC or subnets) — it looks up the account's default VPC and subnets unless overridden, since nothing in this repo's scripts or docs ever creates a custom VPC. `terraform/modules/ec2` keeps pre-existing instance security groups when they are passed in, and always adds one more group that allows port 8081 from CloudFront only. `terraform/modules/rds` has no audited defaults for identifying attributes (engine version, instance class, storage, subnet/parameter group names, master username, ...) — every one is a required variable, the same "describe reality, don't guess" pattern `modules/ec2` uses for `ami_id`/`instance_type`, because no live RDS audit was possible while writing it.

### One-time backend bootstrap

State is stored in S3 with native S3 state locking (Terraform >= 1.10, no DynamoDB table needed). The bucket referenced in `terraform/envs/shared/versions.tf` (`e2eetext-terraform-state`) does not exist yet — create it once, with versioning enabled, before the first `terraform init`:

```bash
aws s3api create-bucket --bucket e2eetext-terraform-state --region us-east-2 \
  --create-bucket-configuration LocationConstraint=us-east-2
aws s3api put-bucket-versioning --bucket e2eetext-terraform-state \
  --versioning-configuration Status=Enabled

# State holds IAM/ECR topology (and later more sensitive env data) — keep
# the bucket private and encrypted at rest from the start:
aws s3api put-public-access-block --bucket e2eetext-terraform-state \
  --public-access-block-configuration \
  BlockPublicAcls=true,IgnorePublicAcls=true,BlockPublicPolicy=true,RestrictPublicBuckets=true
aws s3api put-bucket-encryption --bucket e2eetext-terraform-state \
  --server-side-encryption-configuration \
  '{"Rules":[{"ApplyServerSideEncryptionByDefault":{"SSEAlgorithm":"AES256"}}]}'
```

### One-time import bootstrap (`envs/shared` — Phase 1)

The ECR repos and the GitHub OIDC provider/role/policy already exist — they were created by hand (`maintenance/ecr/create-repos.sh`, and a manual OIDC setup for `build-images.yml`). Terraform must **import** them, not create them, or `apply` will try to recreate live resources and fail/conflict. Before the first `terraform apply`:

```bash
cd terraform/envs/shared
cp terraform.tfvars.example terraform.tfvars
# edit terraform.tfvars if names differ from defaults
# (role github-actions-ecr-role, inline policy github-actions-ecr-rolePolicy)

terraform init

# ECR repositories
terraform import 'module.ecr.aws_ecr_repository.this["e2eetext-server"]' e2eetext-server
terraform import 'module.ecr.aws_ecr_repository.this["e2eetext-client"]' e2eetext-client
# e2eetext-ws (#178) is new and does not exist yet: do not import it, the
# first apply creates it.

# GitHub Actions OIDC identity provider
terraform import module.github_oidc.aws_iam_openid_connect_provider.github \
  arn:aws:iam::<AWS_ACCOUNT_ID>:oidc-provider/token.actions.githubusercontent.com

# IAM role assumed by build-images.yml (secrets.AWS_ROLE_ARN)
terraform import module.github_oidc.aws_iam_role.github_actions_ecr_push github-actions-ecr-role

# Inline ECR push policy on that role (not a managed customer policy)
terraform import module.github_oidc.aws_iam_role_policy.ecr_push \
  'github-actions-ecr-role:github-actions-ecr-rolePolicy'

# terraform.yml plan role (also an inline policy)
terraform import module.terraform_plan_role.aws_iam_role.this terraform-plan-role
terraform import module.terraform_plan_role.aws_iam_role_policy.this \
  'terraform-plan-role:terraform-plan-rolePolicy'
```

Replace `<AWS_ACCOUNT_ID>` with the real account (`aws sts get-caller-identity`). After import, `terraform plan` may show in-place updates: trust-policy `Sid` tidy-ups, ECR inline policy scoped to the two repository ARNs (live was `Resource: "*"` for push actions), and the expanded `terraform-plan-role` reads (dig/prod EC2 + SSM). Review, then `terraform apply` in `envs/shared` with admin credentials (not CI).

### One-time import bootstrap (`envs/dev` — Phase 2)

A live dev EC2/VPC stack already exists (confirmed by the repo owner on [#27](https://github.com/HrrrXppp/e2eetext/issues/27)). The instance uses hand-made security groups (`launch-wizard-2` + `ec2-rds-1`). The load balancer `dev-e2eetext` is still in Terraform state from the earlier import; the next apply deletes it. `terraform/envs/dev` resolves those security groups by name, so no account-specific IDs are committed.

As with Phase 1, Terraform must **import** the live resources, not create them:

```bash
cd terraform/envs/dev
terraform init

# Required for import only (not for a plain plan): the live instance's real
# subnet — module.network's subnet ordering isn't guaranteed, and a
# subnet_id mismatch on aws_instance forces a replace.
echo 'ec2_subnet_id = "<DEV_INSTANCE_SUBNET_ID>"' > terraform.tfvars

# VPC/subnets are data-sourced, not managed resources — nothing to import
# there. Same for the instance's pre-existing SGs (resolved by name).
# The live instance historically had no IAM instance profile — Terraform
# creates/attaches one (plus the boot-deploy SSM unit) on the first apply
# after import; do not import a missing profile.

# EC2 instance
terraform import module.ec2.aws_instance.this <DEV_INSTANCE_ID>
```

The load balancer is no longer in this configuration. If it is still in state, apply destroys it; do not import it again. Imported resources must be diff-free aside from the deliberate adds (the CloudFront origin security group, IAM instance profile, and boot-deploy SSM). If plan shows unexpected churn on imported resources, fix the `.tf`/`.tfvars` to match reality rather than accepting the diff.

Known follow-ups: other tags default to `{}` (only the EC2 `Name` tag is set via `name_prefix`, default `dev-ec2`). IAM instance profile and boot-time deploy are Terraform-managed by default for dig and prod (see "Boot-time pull + start" above).

### `envs/prod` (Phase 2) — live status not yet confirmed

Unlike dev, whether a live prod EC2/ALB/VPC stack already exists has **not** been confirmed as part of this issue. This README's "Production on AWS" walkthrough only documents a procedure — every value in it (account ID, region, domain, VPC/subnet/security-group IDs, ACM cert ARN) is an obvious placeholder, not a recorded real identifier, so the repo alone doesn't prove a prod stack has actually been stood up.

Before running anything against `terraform/envs/prod`, confirm which situation applies:

```bash
aws ec2 describe-instances --filters "Name=tag:Name,Values=e2eetext-prod*"
aws elbv2 describe-load-balancers --names e2eetext-prod
```

- **If real resources come back:** follow the same import bootstrap as dev above, substituting prod's real identifiers.
- **If nothing comes back:** `terraform apply` can create the stack fresh. Leave `acm_certificate_arn` empty: prod still requests a us-east-2 certificate for `e2eetext.com`, `e2eetext.org`, `e2eetext.net`, and `e2eetext.io`, which is kept even though no listener attaches it. CloudFront uses the separate us-east-1 certificate (`static_site_certificate_arn`). This account has no Route 53 hosted zones, so while apply waits (up to 45 minutes) add the CNAME records from the pending certificate (ACM console, or output `acm_dns_validation` once the certificate resource is in state). Do not reuse the dig certificate. Boot deploy on the new instance installs Docker, git, and the AWS CLI and clones the repo; `.env` and the JSON config files are still copied on by hand.

### Phase 3 — RDS: not yet imported

`terraform/modules/rds` and its wiring in `terraform/envs/{dev,prod}` are written, `terraform fmt`/`validate` clean, but **not yet imported against either environment** — this phase was implemented with no AWS credentials available, so unlike dev's EC2/ALB/VPC stack in Phase 2, nothing about either environment's live RDS instance could actually be audited. Phase 2's dev audit did turn up circumstantial evidence a live dev RDS instance exists (the dev EC2 instance's hand-made `ec2-rds-1` security group, whose own description warns that detaching it can cut RDS connectivity), but that's not a substitute for reading the instance's real config.

Before running `terraform import` or `terraform apply` against either environment's `rds` module, audit the live instance (if one exists) and fill in `terraform.tfvars` accordingly:

```bash
aws rds describe-db-instances \
  --query 'DBInstances[].[DBInstanceIdentifier,EngineVersion,DBInstanceClass,AllocatedStorage,StorageType,StorageEncrypted,MasterUsername,DBName,MultiAZ,PubliclyAccessible,BackupRetentionPeriod,PreferredBackupWindow,PreferredMaintenanceWindow,DBSubnetGroup.DBSubnetGroupName,VpcSecurityGroups]'
aws rds describe-db-parameter-groups
aws rds describe-db-subnet-groups
```

- **If real resources come back:** fill in `terraform/envs/<env>/terraform.tfvars` with the audited values (see `terraform.tfvars.example` in each env for the full list and an `aws rds describe-db-instances` one-liner), pass the real master password out-of-band (`TF_VAR_rds_password`, never in `.tfvars`), confirm `terraform plan` is zero-diff, then import:

  ```bash
  cd terraform/envs/dev   # or prod
  terraform init

  terraform import 'module.rds.aws_db_subnet_group.this[0]' <SUBNET_GROUP_NAME>   # only if rds_create_subnet_group = true (default) — see below if the live instance uses the account's implicit "default" group
  terraform import module.rds.aws_security_group.this[0] <RDS_SECURITY_GROUP_ID>   # only if letting the module create/manage the SG
  terraform import 'module.rds.aws_db_parameter_group.this[0]' <PARAMETER_GROUP_NAME>  # only if rds_create_parameter_group = true
  terraform import module.rds.aws_db_instance.this <DB_INSTANCE_IDENTIFIER>
  ```

  If `aws rds describe-db-subnet-groups` shows the live instance in the account's implicit **default** DB subnet group (name literally `default` — every default VPC has one), set `rds_subnet_group_name = "default"` and `rds_create_subnet_group = false`, and skip the `aws_db_subnet_group` import above entirely — the AWS provider refuses to *create* a group named `default` (`"Default" is not allowed as "name"`), since it isn't a resource Terraform can own, only reference by name. This surfaced as a real `terraform plan (dev)` failure once live tfvars were configured against dev (PR #32).

  If `describe-db-instances` shows **`DBName` null** (instance created with no initial database), leave `rds_db_name` unset / `null`. Setting a name is ForceNew and will propose destroy/recreate of the live instance (observed on live-dev after import). Put the real PostgreSQL database the app uses in `rds_app_database_name` instead (live-dev: `dev_e2eetext`) — that attribute is not ForceNew.

  For `pg_cron`, set `rds_create_parameter_group = true` (AWS **default** parameter groups like `default.postgres18` cannot take `shared_preload_libraries` / `cron.database_name`) and `rds_enable_pg_cron = true`. After apply, **reboot the RDS instance** (static parameters) before deploying the app — migration `000006` creates the extension and schedules the purge job in the app DB. Do not leave dig on `default.postgres18` with `rds_enable_pg_cron = true`.
- **If nothing comes back:** `terraform apply` can create the instance fresh — but get sign-off on instance class/storage/Multi-AZ choices first, same as any other production infrastructure decision, and doubly so for a database holding real user data.

### CI

`.github/workflows/terraform.yml` runs on PRs touching `terraform/`: `terraform fmt -check` always (whole tree), and `terraform init -backend=false` + `terraform validate` for each of `envs/shared`, `envs/dev`, `envs/prod` (matrixed — validate doesn't need variable values, so this needs no secrets). A `terraform plan` (never `apply`, given the blast radius) runs too, matrixed the same way, but only once repo secrets are configured and only against the state already bootstrapped above. The plan job deliberately uses its own `AWS_TERRAFORM_PLAN_ROLE_ARN` secret rather than reusing `build-images.yml`'s `AWS_ROLE_ARN` — that role is scoped to ECR push only (matching the manually-created policy exactly, for a zero-diff import) and does not have the IAM/ECR/S3 read access `terraform plan` needs. Provision a separate, read-only `terraform-plan` IAM role/OIDC trust and set it as `AWS_TERRAFORM_PLAN_ROLE_ARN` to enable this job. The `AWS_TERRAFORM_PLAN_ROLE_ARN`/`AWS_REGION` credentials step keeps `continue-on-error` so a misconfigured/under-scoped role doesn't abort the job on that one step alone, but the job as a whole is **not** allowed to report green when `terraform plan` doesn't actually run: a final "Fail if terraform plan did not run" step fails the job whenever `AWS_TERRAFORM_PLAN_ROLE_ARN`/`AWS_REGION`, or (for dev/prod) `DEV_TFVARS`/`PROD_TFVARS`, aren't configured — a skipped plan on a live-infra PR should block a reviewer's attention, not hide behind a green check (owner feedback on PR #32). Once tfvars *and* credentials are both present, `terraform init`/`terraform plan` themselves run **without** `continue-on-error` (PR #32 review) — a real failure there (bad tfvars, an under-scoped role, a genuine config error) fails the check the same way. The `plan` job also runs under the `terraform-plan` GitHub Environment — create it in repo Settings > Environments (ideally with required reviewers) so that, once real AWS credentials are wired up, a same-repo PR can't abuse edits to the workflow file itself to run arbitrary steps with those credentials ahead of review.

`DEV_TFVARS` / `PROD_TFVARS` are read with an explicit three-way expression (`matrix.environment == 'dev' && secrets.DEV_TFVARS || (matrix.environment == 'prod' && secrets.PROD_TFVARS || '')`), not the shorter `dev && X || Y` form — the shorter form treats an empty/unset `DEV_TFVARS` as falsy and falls through to `secrets.PROD_TFVARS`, which would plan **dev** state using **prod's** tfvars (including prod's RDS identity). This bug was introduced in Phase 2 and fixed there; PR #32's review caught the same bug reintroduced for the `dev`/`prod` RDS block and it's now fixed in both places the same way.

The live RDS master password is intentionally **not** part of `DEV_TFVARS`/`PROD_TFVARS` (each `rds_password` variable's own description already says never put it in a `.tfvars` file) — it's sourced from its own dedicated `DEV_RDS_PASSWORD` / `PROD_RDS_PASSWORD` secret instead, exported as `TF_VAR_rds_password` only for the `terraform plan` step. This keeps the full tfvars-blob secret shareable/rotatable without also carrying the database password.

CI plans run with `-lock=false`: the job never writes state, but Terraform's native S3 locking (`use_lockfile`) wants to `PutObject` a `.tflock` object even for a plan, which a read-only role must not be allowed to do (this surfaced as `Error acquiring the state lock` / `s3:PutObject AccessDenied` the first time the plan job ran with real credentials). Skipping the lock is safe precisely because CI never applies. The plan role is managed in `terraform/modules/terraform-plan-role` (wired from `envs/shared`); this is the policy document that module applies (state reads for every `envs/*` key; ECR/IAM reads for Phase 1 OIDC plus dig/prod EC2 instance profiles and the metrics Lambda roles; EC2/ELBv2/ACM describes for Phase 2; RDS describes for Phase 3; SSM document/association reads for boot deploy; Lambda, CloudWatch Logs, and EventBridge reads for the metrics module; CloudWatch alarm, metric filter, and SNS reads for the server-logs module). Apply `envs/shared` after changing this policy — CI keeps using the live role until that apply.

```json
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Sid": "TerraformStateBucket",
      "Effect": "Allow",
      "Action": ["s3:ListBucket", "s3:GetBucketVersioning", "s3:GetBucketLocation"],
      "Resource": "arn:aws:s3:::e2eetext-terraform-state"
    },
    {
      "Sid": "TerraformStateReadOnly",
      "Effect": "Allow",
      "Action": ["s3:GetObject"],
      "Resource": "arn:aws:s3:::e2eetext-terraform-state/envs/*/terraform.tfstate"
    },
    {
      "Sid": "ECRRead",
      "Effect": "Allow",
      "Action": [
        "ecr:DescribeRepositories", "ecr:ListTagsForResource", "ecr:GetLifecyclePolicy",
        "ecr:GetRepositoryPolicy", "ecr:DescribeImageScanFindings"
      ],
      "Resource": [
        "arn:aws:ecr:*:<AWS_ACCOUNT_ID>:repository/e2eetext-server",
        "arn:aws:ecr:*:<AWS_ACCOUNT_ID>:repository/e2eetext-client"
      ]
    },
    {
      "Sid": "IAMReadManaged",
      "Effect": "Allow",
      "Action": [
        "iam:GetRole", "iam:GetRolePolicy", "iam:ListRolePolicies", "iam:ListAttachedRolePolicies",
        "iam:GetInstanceProfile", "iam:ListInstanceProfilesForRole",
        "iam:GetPolicy", "iam:GetPolicyVersion", "iam:ListPolicyVersions",
        "iam:GetOpenIDConnectProvider", "iam:ListOpenIDConnectProviders",
        "iam:ListRoleTags", "iam:ListPolicyTags", "iam:ListInstanceProfileTags"
      ],
      "Resource": [
        "arn:aws:iam::<AWS_ACCOUNT_ID>:role/github-actions-ecr-role",
        "arn:aws:iam::<AWS_ACCOUNT_ID>:oidc-provider/token.actions.githubusercontent.com",
        "arn:aws:iam::<AWS_ACCOUNT_ID>:role/terraform-plan-role",
        "arn:aws:iam::<AWS_ACCOUNT_ID>:role/e2eetext-dev-ec2-role",
        "arn:aws:iam::<AWS_ACCOUNT_ID>:role/e2eetext-prod-ec2-role",
        "arn:aws:iam::<AWS_ACCOUNT_ID>:role/*-metrics",
        "arn:aws:iam::<AWS_ACCOUNT_ID>:instance-profile/e2eetext-dev-ec2-profile",
        "arn:aws:iam::<AWS_ACCOUNT_ID>:instance-profile/e2eetext-prod-ec2-profile",
        "arn:aws:iam::aws:policy/AmazonEC2ContainerRegistryReadOnly",
        "arn:aws:iam::aws:policy/AmazonSSMManagedInstanceCore",
        "arn:aws:iam::aws:policy/service-role/AWSLambdaVPCAccessExecutionRole"
      ]
    },
    {
      "Sid": "MetricsLambdaRead",
      "Effect": "Allow",
      "Action": ["lambda:Get*", "lambda:List*"],
      "Resource": [
        "arn:aws:lambda:*:<AWS_ACCOUNT_ID>:function:*-metrics",
        "arn:aws:lambda:*:<AWS_ACCOUNT_ID>:function:*-metrics:*"
      ]
    },
    {
      "Sid": "MetricsLogsRead",
      "Effect": "Allow",
      "Action": ["logs:DescribeLogGroups", "logs:DescribeMetricFilters", "logs:ListTagsForResource"],
      "Resource": "*"
    },
    {
      "Sid": "ServerLogsAlarmRead",
      "Effect": "Allow",
      "Action": [
        "cloudwatch:DescribeAlarms",
        "cloudwatch:ListTagsForResource",
        "sns:GetTopicAttributes",
        "sns:ListTagsForResource",
        "sns:ListSubscriptionsByTopic"
      ],
      "Resource": "*"
    },
    {
      "Sid": "MetricsEventsRead",
      "Effect": "Allow",
      "Action": ["events:DescribeRule", "events:ListTagsForResource", "events:ListTargetsByRule"],
      "Resource": "arn:aws:events:*:<AWS_ACCOUNT_ID>:rule/*-metrics"
    },
    {
      "Sid": "IAMListAccount",
      "Effect": "Allow",
      "Action": ["iam:ListRoles", "iam:ListPolicies", "iam:ListInstanceProfiles"],
      "Resource": "*"
    },
    {
      "Sid": "NetworkAlbEc2AcmRead",
      "Effect": "Allow",
      "Action": [
        "ec2:Describe*", "elasticloadbalancing:Describe*",
        "acm:DescribeCertificate", "acm:ListCertificates", "acm:ListTagsForCertificate"
      ],
      "Resource": "*"
    },
    {
      "Sid": "RdsRead",
      "Effect": "Allow",
      "Action": [
        "rds:DescribeDBInstances", "rds:DescribeDBSubnetGroups",
        "rds:DescribeDBParameterGroups", "rds:DescribeDBParameters",
        "rds:ListTagsForResource"
      ],
      "Resource": "*"
    },
    {
      "Sid": "StaticSiteBucketRead",
      "Effect": "Allow",
      "Action": [
        "s3:ListBucket", "s3:GetBucket*", "s3:GetEncryptionConfiguration",
        "s3:GetAccelerateConfiguration", "s3:GetLifecycleConfiguration",
        "s3:GetReplicationConfiguration"
      ],
      "Resource": [
        "arn:aws:s3:::e2eetext-dev-static-site",
        "arn:aws:s3:::e2eetext-prod-static-site"
      ]
    },
    {
      "Sid": "StaticSiteCloudFrontRead",
      "Effect": "Allow",
      "Action": ["cloudfront:Get*", "cloudfront:List*", "cloudfront:DescribeFunction"],
      "Resource": "*"
    },
    {
      "Sid": "SsmBootDeployRead",
      "Effect": "Allow",
      "Action": [
        "ssm:DescribeDocument", "ssm:DescribeDocumentPermission",
        "ssm:ListTagsForResource", "ssm:GetDocument",
        "ssm:DescribeAssociation", "ssm:ListAssociations",
        "ssm:DescribeAssociationExecutions"
      ],
      "Resource": [
        "arn:aws:ssm:*:<AWS_ACCOUNT_ID>:document/e2eetext-boot-deploy",
        "arn:aws:ssm:*:<AWS_ACCOUNT_ID>:document/e2eetext-*-boot-deploy",
        "arn:aws:ssm:*:<AWS_ACCOUNT_ID>:association/*"
      ]
    }
  ]
}
```

## Containerized Claude ticket-processing runner

`maintenance/claude-runner/` packages the recurring "GitHub ticket processing" cycle described in `CLAUDE.md` (list changed issues/PRs, dispatch one agent per ticket, report) into a self-contained Docker image that runs unattended in a loop instead of needing someone to type the cycle prompt interactively.

```
maintenance/claude-runner/
├── Dockerfile          # node:22-bookworm-slim + go, docker CLI, aws-cli, git, curl, the claude-code npm package
├── entrypoint.sh        # clone/fetch main, run `claude -p` on a timer, exec passthrough for ad hoc/interactive commands
├── docker-compose.yml   # standalone compose service (not the app's root docker-compose.yml)
└── .env.example          # runtime config template
```

Build and run:

```bash
cp maintenance/claude-runner/.env.example maintenance/claude-runner/.env
# edit maintenance/claude-runner/.env: GITHUB_TOKEN, CLAUDE_CODE_OAUTH_TOKEN, GIT_AUTHOR_EMAIL, ...

docker compose -f maintenance/claude-runner/docker-compose.yml up -d --build
docker compose -f maintenance/claude-runner/docker-compose.yml logs -f
```

`docker run --rm <image> <cmd>` (or any command passed to the container) is exec'd directly instead of starting the loop — e.g. `docker run --rm claude-runner claude --version` — which is how the image itself is smoke-tested. With no command, the entrypoint clones/fetches the repo into a persistent `/workspace` volume and runs `claude -p "Run the GitHub issue/PR ticket-processing cycle described in CLAUDE.md."` every `CYCLE_INTERVAL_SECONDS` (default 300), logging and retrying on the next interval if a cycle fails rather than crash-looping the container. Before each cycle (and once at startup), the checkout is reset hard to `origin/main` and any untracked files are cleaned — `/workspace` is a disposable mirror, not a place for durable state, so leftover local changes (e.g. from a killed cycle) are discarded rather than left to break the next `git checkout` with a conflict.

`interactive` is the one non-passthrough command: `docker compose -f maintenance/claude-runner/docker-compose.yml run --rm claude-runner interactive` (or `docker run -it --rm --env-file .env -v claude-runner-workspace:/workspace -v claude-runner-state:/home/claude/.claude claude-runner interactive`) runs the same setup the loop uses — env var checks, git config, clone/fetch, workspace-trust seeding — and then drops into an interactive `claude` session (instead of the unattended `claude -p` loop) in that same `/workspace/e2eetext` checkout, so the ticket-processing prompt (or anything else) can be driven by hand. Needs a tty/stdin attached, which both `docker run -it` and `docker compose run` allocate by default.

The container runs with `docker.sock` mounted from the host (Docker-outside-of-Docker, not a nested `dockerd`) so `maintenance/ecr/build-and-push.sh` can build/push images using the host's Docker daemon and build cache — this grants the container host-root-equivalent access via that socket, which is acceptable only because this is the repo owner's own trusted automation on their own host.

### Permissions

Claude Code needs to run non-interactively (no "may I run this?" prompt blocking the loop), which this repo handles two ways:

- **`.claude/settings.json`** (committed, not a secret — it's tool-call patterns, not credentials) carries a curated `permissions.allow` allowlist for the `gh`/`git`/`go`/`npm`/`docker`/`aws`/`terraform`/`maintenance/*` commands the ticket-processing workflow actually uses, plus `worktree.bgIsolation: "worktree"` (per-agent isolated git worktrees) and `attribution.commit: ""` (no commit-message attribution trailer). `.claude/settings.local.json` stays gitignored for personal/machine-specific overrides — it can and does accumulate literal secrets (e.g. exact `curl -H "Authorization: Bearer <token>" ...` invocations get allow-listed verbatim), which is exactly why only the generalized, secret-free patterns from it were promoted into the committed file, not its content wholesale.
- `entrypoint.sh` runs `claude -p` with `--permission-mode dontAsk` **by default**, which relies on that allowlist rather than disabling the permission system. `CLAUDE_PERMISSION_MODE=bypassPermissions` (`--dangerously-skip-permissions`) is available as an explicit, owner-chosen opt-in escape hatch via the `.env` file if the allowlist ever proves too narrow for some new ticket shape — it is never the container's default.
- That allowlist only applies once the workspace is marked trusted, which normally requires clicking through an interactive one-time dialog recorded in `~/.claude.json`. The unattended loop never runs `claude` interactively, so `entrypoint.sh` pre-seeds `hasTrustDialogAccepted: true` for `/workspace/e2eetext` in `~/.claude.json` before starting the loop (and before handing off to `interactive` mode, so `permissions.allow` isn't silently ignored there either, and a human running `interactive` isn't stopped by the trust dialog).

`envs/dev`'s network and EC2 variables still default to the audited live values. As of Phase 3, its `rds_*` variables (`rds_identifier`, `rds_engine_version`, `rds_instance_class`, ...) are required with no default, the same as `envs/prod`'s `ami_id`/`instance_type` (plus prod's own `rds_*` set) — deliberately not defaulted, since neither environment's live RDS status was confirmed while writing Phase 3, and a wrong guess for an import target risks a forced replace on live resources. Prod's `acm_certificate_arn` defaults to empty, which creates a DNS-validated us-east-2 certificate instead of requiring an ARN in tfvars. Both environments now need their tfvars supplied for `terraform plan` to run at all: the plan job reads them from the optional `DEV_TFVARS` / `PROD_TFVARS` secrets (full `.tfvars`-file contents, written to a gitignored `ci.auto.tfvars` before planning); until the relevant secret is populated — which for dev's `rds_*` values requires first auditing the live dev RDS instance, and for prod requires first confirming prod's real, live resource identifiers, per the sections above — that environment's `terraform plan` step is skipped, the same way the unconfigured-`AWS_TERRAFORM_PLAN_ROLE_ARN` case is — and, per the CI section above, the job now fails rather than reporting green in that case.
