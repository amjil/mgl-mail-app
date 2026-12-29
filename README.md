# mgl-mail

MGL Mail backend. Go + chi + pgx/v5 + PostgreSQL + mgl-id (OIDC PKCE + JWKS).

Phase 1: user mapping, sessions, and OIDC login.
Phase 2: mailbox provider presets, multi-account management, credential encryption, IMAP/SMTP probing, and Gmail/Outlook OAuth bind.
Phase 3: IMAP connection pool, incremental sync, on-demand message reading, streaming attachment download, and batch flag/move actions.
Phase 4: SMTP send with MIME assembly, conditional IMAP APPEND to Sent, one-time WebSocket tickets, and realtime mailbox events.
Frontend Phase 1: vertical-lr app shell, Mgl ID PKCE login, Pinia session, Dexie per-user cache, IME, and settings.

The server stores users, session hashes, OIDC/OAuth login state, mailbox account config, encrypted credentials, and sync cursors. Message bodies are not persisted.

## Run

```sh
cd backend
go mod tidy
go test ./...

createdb mgl_mail
cp .env.example .env
# Edit .env with local PG, mgl-id credentials, and MGL_MAIL_CRED_KEYS
set -a && source .env && set +a
go run ./cmd/server
```

```sh
cd frontend
cp .env.example .env
npm install
npm run typecheck
npm run dev
```

Embedded SQL migrations run automatically on startup.

```sh
curl -s http://127.0.0.1:8085/ready
curl -s http://127.0.0.1:8085/api/auth/oidc/config
curl -s -H "Authorization: Bearer $TOKEN" http://127.0.0.1:8085/api/providers
curl -s -H "Authorization: Bearer $TOKEN" "http://127.0.0.1:8085/api/accounts/$ACC_ID/folders"
curl -s -X POST -H "Authorization: Bearer $TOKEN" http://127.0.0.1:8085/api/ws/ticket
```

## Layout

| Path | Description |
| --- | --- |
| `backend/cmd/server` | Server entrypoint |
| `backend/internal/config` | Environment configuration |
| `backend/internal/database` | pgx connection and migrations |
| `backend/internal/auth` | mgl-id OIDC PKCE, JWKS, sessions |
| `backend/internal/crypto` | Mail credential AES-256-GCM encryption and key rotation |
| `backend/internal/security` | SSRF-safe dialer |
| `backend/internal/account` | Provider presets, account CRUD, probing, OAuth bind |
| `backend/internal/mail` | Charset decoding, MIME parsing, attachment safety |
| `backend/internal/imap` | Connection pool, folder sync, message read, streaming download, Sent APPEND |
| `backend/internal/smtp` | MIME assembly, SMTP send state machine, send HTTP handler |
| `backend/internal/ws` | Per-user WebSocket hub, one-time tickets, event emitter |
| `backend/internal/httpserver` | Routes, CORS, security headers |
| `backend/migrations` | Embedded PostgreSQL migrations |
| `frontend` | Vue 3 vertical-lr web client |
| `deploy/nginx/mail.amjil.net.conf` | HTTPS reverse proxy and PWA static hosting |

## Deploy

Register a confidential **Mail** client in mgl-id (`make seed` creates it; override callbacks with `MAIL_REDIRECT_URIS`). The production redirect URI is `https://mail.amjil.net/api/auth/oidc/callback`. Put the printed client id/secret into `MGL_ID_CLIENT_ID` and `MGL_ID_CLIENT_SECRET`.

On the API host (`100.64.0.8`), copy `backend/.env.example` to `backend/.env`, then set:

```sh
LISTEN_ADDR=100.64.0.8:8085
CORS_ORIGINS=https://mail.amjil.net
MGL_ID_CALLBACK_URL=https://mail.amjil.net/api/auth/oidc/callback
MAIL_OAUTH_CALLBACK_URL=https://mail.amjil.net/api/accounts/oauth/callback
```

Start the production API:

```sh
cd backend
./run.sh
```

Install `deploy/nginx/mail.amjil.net.conf` on the HTTPS edge, then publish the frontend:

```sh
cd frontend
npm run deploy
```

`frontend/.env.production` leaves `VITE_API_BASE` empty so the built app uses the page origin. `npm run deploy` builds `dist/` and rsyncs it to `root@100.64.0.1:/var/www/mail/`, keeping `/.well-known/` for certificate renewal.

## API

| Method | Path | Description |
| --- | --- | --- |
| GET | `/health` | Process liveness |
| GET | `/ready` | Database readiness |
| GET | `/api/auth/oidc/config` | Whether OIDC is enabled |
| POST | `/api/auth/oidc/start` | Start login |
| GET | `/api/auth/oidc/callback` | mgl-id callback |
| POST | `/api/auth/oidc/exchange` | Exchange PKCE for a session token |
| POST | `/api/auth/logout` | Revoke the current session (Bearer required) |
| GET | `/api/users/me` | Current user (Bearer required) |
| GET | `/api/providers` | Mailbox provider presets (Bearer required) |
| GET/POST | `/api/accounts` | List / create mailbox accounts (Bearer required) |
| GET/PUT/DELETE | `/api/accounts/{id}` | Get / update / delete an account (Bearer required) |
| POST | `/api/accounts/{id}/test` | Probe IMAP and SMTP (Bearer required) |
| POST | `/api/accounts/{id}/reconnect` | Evict pooled connections and probe again (Bearer required) |
| POST | `/api/accounts/oauth/start` | Start Gmail/Outlook bind (Bearer required) |
| GET | `/api/accounts/oauth/callback` | Mailbox OAuth callback |
| GET | `/api/accounts/{id}/folders` | Folder tree with unread counts (Bearer required) |
| POST | `/api/accounts/{id}/sync` | Incremental folder sync (Bearer required) |
| GET | `/api/accounts/{id}/sync/status` | Stored sync cursors (Bearer required) |
| GET | `/api/accounts/{id}/messages` | Paged message headers (Bearer required) |
| GET | `/api/accounts/{id}/messages/{uid}/body` | On-demand message body (Bearer required) |
| GET | `/api/accounts/{id}/messages/{uid}/attachments` | Attachment metadata (Bearer required) |
| GET | `/api/accounts/{id}/messages/{uid}/attachments/{partId}` | Stream an attachment (Bearer required) |
| POST | `/api/accounts/{id}/messages/actions` | Batch read/star/move/trash/expunge (Bearer required) |
| POST | `/api/accounts/{id}/send` | Send a message as JSON or multipart/form-data (Bearer required) |
| POST | `/api/ws/ticket` | Issue a 30s single-use WebSocket ticket (Bearer required) |
| GET | `/ws` | WebSocket events (`?ticket=` or `Authorization: Bearer`) |
