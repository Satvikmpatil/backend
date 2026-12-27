# Simple Bank Backend

![Go](https://img.shields.io/badge/Go-00ADD8?style=for-the-badge&logo=go&logoColor=white)
![Postgres](https://img.shields.io/badge/PostgreSQL-316192?style=for-the-badge&logo=postgresql&logoColor=white)
![Redis](https://img.shields.io/badge/Redis-DC382D?style=for-the-badge&logo=redis&logoColor=white)
![Docker](https://img.shields.io/badge/Docker-2496ED?style=for-the-badge&logo=docker&logoColor=white)
![gRPC](https://img.shields.io/badge/gRPC-244c5a?style=for-the-badge&logo=google&logoColor=white)
![Kubernetes](https://img.shields.io/badge/Kubernetes-326CE5?style=for-the-badge&logo=kubernetes&logoColor=white)
![AWS](https://img.shields.io/badge/AWS-232F3E?style=for-the-badge&logo=amazon-aws&logoColor=white)

A banking backend in Go with a gRPC API and a REST gateway, PASETO auth with roles,
email verification through a Redis task queue, and deployment to AWS EKS.

## Contents

- [Quick start](#quick-start)
- [Architecture](#architecture)
- [Features](#features)
- [API](#api)
- [Configuration](#configuration)
- [Development](#development)
- [Testing](#testing)
- [Deployment (AWS EKS)](#deployment-aws-eks)
- [Security notes](#security-notes)
- [Project structure](#project-structure)

## Quick start

Needs Docker. On macOS with Homebrew, one script installs the tools, creates `app.env`
and starts everything:

```bash
git clone https://github.com/Satvikmpatil/backend.git
cd backend
./install.sh
```

Or by hand:

```bash
cp app.env.example app.env
sed -i '' "s/^TOKEN_SYMMETRIC_KEY=.*/TOKEN_SYMMETRIC_KEY=$(openssl rand -hex 16)/" app.env
docker compose up -d --build
```

| Service | Address |
|---------|---------|
| REST API | http://localhost:8080 |
| Swagger UI | http://localhost:8080/swagger/ |
| gRPC | localhost:9090 |

```bash
docker compose logs -f api   # follow the server log
docker compose down          # stop (data is kept in Docker volumes)
```

> `docker compose down -v` **deletes** the database and Redis volumes. Only use it to start over.

Emails are only logged until you put a Gmail App Password in `app.env`
(see [Configuration](#configuration)).

## Architecture

```
                 Web / mobile (REST)            gRPC clients (grpcurl, Evans)
                         │                                  │
                         ▼                                  ▼
┌──────────────────────────────────────────────────────────────────────────────┐
│ Kubernetes (AWS EKS)                                                         │
│                                                                              │
│   Ingress api.<domain> → :80                Ingress grpc.<domain> → :9090    │
│                         │                                  │                 │
│                         ▼                                  ▼                 │
│   ┌──────────────────────────────────────────────────────────────────────┐   │
│   │ simple-bank-api  (2 pods, non-root, probes, resource limits)         │   │
│   │                                                                      │   │
│   │   HTTP :8080                          gRPC :9090                     │   │
│   │   logger → CORS → gRPC-Gateway ─┐     logger interceptor ─┐          │   │
│   │   /verify_email page            │                         │          │   │
│   │   /swagger/                     ▼                         ▼          │   │
│   │                      gapi.Server (one instance, both ports)          │   │
│   │                      auth · roles · validation · rate limits         │   │
│   │                                 │                                    │   │
│   │        ┌────────────────────────┼─────────────────────┐              │   │
│   │        ▼                        ▼                     ▼              │   │
│   │   db.Store (sqlc, pgx)    task distributor      task processor       │   │
│   │        │                        │  enqueue            ▲ dequeue      │   │
│   └────────┼────────────────────────┼─────────────────────┼──────────────┘   │
│            │                        ▼                     │                  │
│            │               ┌──────────────────────────────┴─┐                │
│            │               │ Redis (eks/redis.yaml)         │                │
│            │               │ task queue + rate-limit counts │                │
│            │               └────────────────────────────────┘                │
│   Secret simple-bank-env  ──▶  pods read it as environment variables         │
└────────────┼─────────────────────────────────────────────────────────────────┘
             ▼
      AWS RDS PostgreSQL        AWS Secrets Manager "simple_bank"   AWS ECR (images)
      (migrations run on        (copied into simple-bank-env on     Gmail SMTP
       server start)             every deploy)                      (verification emails)
```

### Authentication

```
Client                                   Server                              Postgres / Redis
  │  POST /v1/login_user {user, pass}      │                                        │
  │ ─────────────────────────────────────▶ │  locked? (5 failures / 15 min) ──────▶ │ Redis
  │                                        │  bcrypt check ───────────────────────▶ │ users
  │                                        │  store session (refresh token) ──────▶ │ sessions
  │ ◀───────────────────────────────────── │  access token (15m), refresh (24h)     │
  │                                        │                                        │
  │  any call, Authorization: Bearer <access_token>                                 │
  │ ─────────────────────────────────────▶ │  verify PASETO, check role             │
  │                                        │                                        │
  │  POST /v1/renew_access_token {refresh} │  session exists, not blocked, not      │
  │ ─────────────────────────────────────▶ │  expired, token matches; reads the     │
  │ ◀───────────────────────────────────── │  user's current role                   │
  │                                        │                                        │
  │  POST /v1/logout_user {refresh}        │  session.is_blocked = true             │
  │ ─────────────────────────────────────▶ │  (access tokens expire on their own)   │
```

Roles (`users.role`, migration 000005): `depositor` (default) may only update itself;
`banker` may update any user. The role travels in the token and is re-read from the
database on every token renewal.

### Email verification

```
1. POST /v1/create_user
     └─ CreateUserTx (one DB transaction): insert user, then enqueue the task in Redis.
        If enqueueing fails, the user is rolled back.

2. Task processor (queue "critical", up to 10 retries)
     └─ create verify_emails row with a random 32-hex secret code (valid 15 minutes)
     └─ send the link by Gmail, or only log it when no password is configured

3. The link opens GET /verify_email?email_id=..&secret_code=..
     └─ an HTML page with a "Verify my email" button. GET changes nothing, so email
        scanners that pre-open links cannot use the code up.
   Clicking the button POSTs the code
     └─ VerifyEmailTx: code must match, be unused and unexpired; it is marked used and
        users.is_email_verified = true for the address the code was sent to.

Expired link? A logged-in user calls POST /v1/resend_verify_email (max 3 per hour).
Changing the email with update_user sets is_email_verified back to false.
```

### Database

```
users                          sessions                    verify_emails
─────────────────────          ─────────────────────       ─────────────────────
username (PK)        ◀──────── username (FK)               username (FK → users)
hashed_password                id (PK, uuid)               id (PK)
full_name                      refresh_token               email
email (UNIQUE)                 user_agent                  secret_code
role ('depositor')             client_ip                   is_used
is_email_verified              is_blocked                  created_at
password_changed_at            expires_at                  expired_at (+15 min)
created_at                     created_at
     ▲
     │ owner (FK)
accounts                       entries                     transfers
─────────────────────          ─────────────────────       ─────────────────────
id (PK)              ◀──────── account_id (FK)             id (PK)
owner                          id (PK)                     from_account_id (FK)
balance                        amount (+/-)                to_account_id (FK)
currency                       created_at                  amount (> 0)
created_at                                                 created_at
UNIQUE (owner, currency)
```

Migrations live in [db/migration/](db/migration/) and run automatically when the server
starts. The schema is also described in [doc/db.dbml](doc/db.dbml).

### CI/CD

```
Pull request to main ──▶ test.yml: Postgres service, migrations, go test

Push to main ──▶ deploy.yml
                   1. test   (runs test.yml; nothing below runs if it fails)
                   2. build  Docker image, push to ECR (tag = commit SHA and latest)
                   3. sync   Secrets Manager "simple_bank" → Kubernetes Secret simple-bank-env
                   4. deploy kubectl set image + kubectl rollout status
```

## Features

- REST (gRPC-Gateway) and native gRPC served by one handler implementation, with Swagger UI
- PASETO access and refresh tokens, sessions, token renewal and logout
- Roles: `depositor` and `banker`
- Login lockout after 5 failed attempts (Redis counters, shared by all replicas)
- Email verification with a background task queue (Asynq + Redis), Gmail sender,
  a confirm page and a rate-limited resend
- Input validation with per-field error details
- Database errors mapped to proper gRPC codes; internal details are logged, never returned
- CORS for browser clients, HTTP server timeouts
- Graceful shutdown of both servers and the worker
- Config from `app.env` and/or environment variables, validated at startup
- Database migrations on startup
- Docker image runs as a non-root user and contains no secrets
- Kubernetes manifests with probes, resource limits, security context, Redis and gRPC ingress
- CI/CD with GitHub Actions (deploy only after tests pass)

> **Accounts and transfers** (create/list/delete accounts, money transfers) exist in the
> older Gin REST server in [api/](api/), which `main.go` does not start (see
> `runGinServer`). The transfer transaction in [db/sqlc/tx_transfer.go](db/sqlc/tx_transfer.go)
> prevents deadlocks and overdrafts (the balance check runs inside the transaction).
> They are not in the gRPC API yet.

## Tech stack

| Category | Technology |
|----------|------------|
| Language | Go 1.26+ |
| Database | PostgreSQL 14 (AWS RDS in production), pgx/v5 driver |
| SQL | sqlc (type-safe generated code), golang-migrate |
| Auth | PASETO v2 (JWT maker also available) |
| Queue and rate limits | Redis, Asynq, go-redis |
| Email | jordan-wright/email (Gmail SMTP) |
| API | gRPC, gRPC-Gateway, OpenAPI/Swagger |
| Logging | zerolog |
| Testing | testify, gomock |
| Runtime | Docker, Docker Compose, Kubernetes (AWS EKS) |
| CI/CD | GitHub Actions, AWS ECR, AWS Secrets Manager |

## API

### REST (gRPC-Gateway), port 8080

| Method | Endpoint | Description | Auth |
|--------|----------|-------------|------|
| POST | `/v1/create_user` | Create a user and send the verification email | No |
| POST | `/v1/login_user` | Log in, get access and refresh tokens | No |
| PATCH | `/v1/update_user` | Update full name, email or password | Access token |
| POST | `/v1/renew_access_token` | New access token from a refresh token | Refresh token |
| POST | `/v1/logout_user` | Block the session of a refresh token | Refresh token |
| POST | `/v1/resend_verify_email` | Send a new verification link (max 3 per hour) | Access token |
| GET | `/v1/verify_email` | Verify an email, JSON API (`email_id`, `secret_code` query params) | No |
| GET/POST | `/verify_email` | HTML page that the email link opens | No |
| GET | `/swagger/` | Swagger UI | No |

### gRPC, port 9090

Service `pb.Simplebank`: `CreateUser`, `LoginUser`, `UpdateUser`, `RenewAccessToken`,
`LogoutUser`, `VerifyEmail`, `ResendVerifyEmail`. Server reflection is on, so grpcurl
and Evans can list them.

### Rules and limits

| Rule | Detail |
|------|--------|
| Login lockout | 5 failed logins for a username lock it for 15 minutes (`RESOURCE_EXHAUSTED`, HTTP 429). A successful login resets the count. Unknown usernames and wrong passwords get the same answer and take the same time. |
| Resend limit | 3 verification emails per user per hour |
| Logout | The refresh token stops working at once. Access tokens already issued stay valid until they expire (15 minutes by default). |
| Update permissions | A depositor may update only itself; a banker may update anyone. Changing the email resets `is_email_verified`. |
| Emails | Stored in lowercase, so `Alice@Mail.com` and `alice@mail.com` are the same address |
| Duplicates | Existing username or email returns `ALREADY_EXISTS` (HTTP 409) |

### Examples (curl)

```bash
B=http://localhost:8080

curl -X POST $B/v1/create_user \
  -d '{"username":"john","full_name":"John Doe","email":"john@example.com","password":"secret123"}'

curl -X POST $B/v1/login_user -d '{"username":"john","password":"secret123"}'

curl -X PATCH $B/v1/update_user -H "Authorization: Bearer <access_token>" \
  -d '{"username":"john","full_name":"John Smith"}'

curl -X POST $B/v1/renew_access_token -d '{"refresh_token":"<refresh_token>"}'
curl -X POST $B/v1/logout_user        -d '{"refresh_token":"<refresh_token>"}'

curl -X POST $B/v1/resend_verify_email -H "Authorization: Bearer <access_token>" -d '{}'
curl "$B/v1/verify_email?email_id=1&secret_code=<secret_code>"
```

### Examples (gRPC)

```bash
grpcurl -plaintext localhost:9090 list pb.Simplebank

grpcurl -plaintext -d '{"username":"john","password":"secret123"}' \
  localhost:9090 pb.Simplebank/LoginUser

# Evans interactive client
make evans
# then: package pb / service Simplebank / call LoginUser
```

### Making a user a banker

There is no API for this on purpose. Run it in the database:

```bash
docker compose exec postgres psql -U root -d simple_bank \
  -c "UPDATE users SET role = 'banker' WHERE username = 'john';"
```

The new role is used from the user's next login or token renewal.

## Configuration

Settings come from `app.env` in the working directory and from environment variables.
Environment variables win, and the file is optional (Docker Compose and Kubernetes pass
everything as environment variables). Write lines as `KEY=value`, without spaces around `=`.

The server checks every setting at startup. If anything is missing or invalid it refuses
to start and lists all the problems at once.

| Variable | Example | Notes |
|----------|---------|-------|
| `ENVIRONMENT` | `dev` | `dev` gives readable console logs and allows `sslmode=disable` |
| `DB_SOURCE` | `postgresql://root:secret@localhost:5432/simple_bank?sslmode=disable` | Required. Outside `dev`, `sslmode=disable` is refused. |
| `MIGRATION_URL` | `file://db/migration` | Required |
| `HTTP_SERVER_ADDRESS` | `0.0.0.0:8080` | Required |
| `GRPC_SERVER_ADDRESS` | `0.0.0.0:9090` | Required |
| `REDIS_ADDRESS` | `localhost:6379` | Required. Task queue and rate limits. |
| `TOKEN_SYMMETRIC_KEY` | output of `openssl rand -hex 16` | Required, exactly 32 characters |
| `ACCESS_TOKEN_DURATION` | `15m` | Required, positive |
| `REFRESH_TOKEN_DURATION` | `24h` | Required, not shorter than the access token |
| `EMAIL_SENDER_NAME` | `Simple Bank` | |
| `EMAIL_SENDER_ADDRESS` | `you@gmail.com` | Required when a password is set |
| `EMAIL_SENDER_PASSWORD` | Gmail App Password | Empty = emails are only logged, not sent |
| `VERIFY_EMAIL_BASE_URL` | `http://localhost:8080/verify_email?email_id=%d&secret_code=%s` | Exactly one `%d` and one `%s`. In production use your public HTTPS domain. |
| `ALLOWED_ORIGINS` | `http://localhost:3000,https://app.example.com` | Browser origins allowed by CORS. Empty = same-origin only. Does not affect gRPC or curl. |

To send real email, create a Gmail **App Password** (Google Account > Security >
App passwords) and put it in `app.env`.

**Never commit `app.env`.** It is listed in `.gitignore` and `.dockerignore`; share
`app.env.example` instead. If a token key ever reaches git, treat it as public and
generate a new one: anyone who has it can create valid login tokens, including banker ones.

## Development

### Tools

`./install.sh` installs all of these with Homebrew and `go install`:

- Go 1.26+, Docker
- golang-migrate, sqlc, protoc, statik
- protoc plugins: `protoc-gen-go`, `protoc-gen-go-grpc`, `protoc-gen-grpc-gateway`, `protoc-gen-openapiv2`
- mockgen **v1.6.0** from `github.com/golang/mock` (the `go.uber.org/mock` fork generates incompatible mocks)
- optional: grpcurl or Evans, kubectl

### Running the server outside Docker

```bash
make network      # once: Docker network for the containers
make postgres     # once: Postgres container on localhost:5432
make redis        # once: Redis container on localhost:6379
make createdb     # once: create the simple_bank database

make server       # go run main.go (reads app.env, runs migrations, starts both servers)
```

On later days, `docker start postgres redis` (or `make startdb`) brings the containers back.
Don't run this and `docker compose up` at the same time: both use ports 5432, 6379, 8080 and 9090.

### Code generation

| Change | Then run |
|--------|----------|
| SQL in `db/query/` | `make sqlc`, then `make mock` |
| `.proto` files | `make proto` (Go code, gateway, Swagger, embedded docs) |
| `db.Store` or `worker.TaskDistributor` interface | `make mock` |
| New migration | `make new_migrateup name=<description>` |

### Makefile commands

| Command | Description |
|---------|-------------|
| `make server` | Run the server |
| `make test` | Run tests (`-short`: skips the real-email test) |
| `make sqlc` / `make proto` / `make mock` | Generate code |
| `make network` / `make postgres` / `make redis` | Create the local containers |
| `make startdb` / `make stopdb` | Start or stop the Postgres container |
| `make createdb` / `make dropdb` | Create or drop the database |
| `make migrateup` / `make migratedown` | Apply or roll back all migrations |
| `make migrateup1` / `make migratedown1` | Apply or roll back one migration |
| `make new_migrateup name=x` | Create a new migration |
| `make docker-build` / `make docker-run` / `make docker-rm` | Build and run the image by hand (`--env-file app.env`) |
| `make db_docs` / `make db_schema` | dbdocs page / SQL from `doc/db.dbml` |
| `make evans` | Interactive gRPC client |

`make migratedown` and `make dropdb` delete data.

### Graceful shutdown

On Ctrl+C or SIGTERM (`docker stop`, Kubernetes rollouts) the server:

1. stops accepting new gRPC and HTTP requests and lets running ones finish (up to 20s),
2. stops taking background tasks and lets running ones finish (up to 15s; unfinished
   tasks go back to the queue),
3. closes Redis and the database pool.

The Kubernetes deployment allows 45 seconds for this (`terminationGracePeriodSeconds`).

## Testing

```bash
make test                       # everything (go test -v -cover -short ./...)
go test ./gapi -run TestLogin   # one package / test
go test -race ./...             # with the race detector
```

| Package | What it tests | Needs |
|---------|---------------|-------|
| `gapi` | gRPC handlers, sessions, rate limits, verify page, CORS | nothing (mock DB, mock queue, in-memory limiter) |
| `api` | Gin handlers, including the account and transfer rules | nothing (mock DB) |
| `worker` | Verification-email task | nothing (mock DB, fake mailer) |
| `db/sqlc` | Queries and transactions, incl. concurrent transfers | Postgres on localhost:5432 with migrations |
| `ratelimit` | Memory and Redis limiters | Redis on localhost:6379 (the Redis test skips if unreachable) |
| `token`, `util`, `mail` | Tokens, config validation, passwords, email | nothing |

Send a real test email (skipped unless the variables are set; don't save the password in a file):

```bash
EMAIL_SENDER_ADDRESS=you@gmail.com EMAIL_SENDER_PASSWORD=<app-password> \
  go test ./mail -run TestSendEmailWithGmail -v
```

CI (`test.yml`) runs the tests on every pull request against a Postgres service, with an
`app.env` generated from `app.env.example`.

## Deployment (AWS EKS)

The full from-scratch guide (ECR, RDS, Secrets Manager, cluster, IAM, ingress, TLS) is in
**[eks/SETUP.md](eks/SETUP.md)**. In short:

```bash
aws eks update-kubeconfig --name simple_bank --region ap-south-1

kubectl apply -f eks/redis.yaml
kubectl apply -f eks/deployment.yaml
kubectl apply -f eks/service.yaml
kubectl apply -f eks/ingress.yaml
kubectl apply -f eks/ingress-grpc.yaml   # after setting your gRPC host

kubectl get pods
kubectl logs deploy/simple-bank-api-deployment
```

After the first setup, every push to `main` tests, builds, syncs the secret and rolls out
the new image.

| Manifest | Contents |
|----------|----------|
| `deployment.yaml` | 2 replicas, ports 8080/9090, TCP probes, CPU/memory limits, non-root uid 10001, all capabilities dropped, settings from Secret `simple-bank-env` |
| `service.yaml` | ClusterIP: port 80 → HTTP, 9090 → gRPC |
| `ingress.yaml` / `ingress-grpc.yaml` | nginx ingress for REST and for gRPC (`backend-protocol: GRPC`), TLS ready |
| `redis.yaml` | Redis with a persistent volume, service `simple-bank-redis:6379` |
| `issuer.yaml` | cert-manager Let's Encrypt issuer |
| `aws-auth.yaml` | Lets the CI user deploy. Read the warning in the file before applying. |

Production settings live in the AWS Secrets Manager secret `simple_bank`. Use
`sslmode=require` in `DB_SOURCE`, your public HTTPS domain in `VERIFY_EMAIL_BASE_URL`,
and a token key that has never been in git.

The AWS resources cost money while they exist. SETUP.md lists the teardown order.

## Security notes

- Passwords are hashed with bcrypt. Secret codes come from `crypto/rand`.
- Clients get generic messages for internal errors; the details are only logged.
- Logs contain no passwords, tokens, secret codes or email addresses.
- User names are HTML-escaped in the verification email; the verify page escapes all
  input and sends `Content-Security-Policy`, `Referrer-Policy: no-referrer` and
  `X-Frame-Options: DENY`.
- The image runs as a non-root user and contains no configuration or secrets.
- In Docker Compose, Postgres and Redis only listen on 127.0.0.1.

## Project structure

```
backend/
├── main.go                  # starts the gRPC server, HTTP gateway and task processor; graceful shutdown
├── gapi/                    # gRPC handlers (also served as REST by the gateway)
│   ├── server.go            # Server and its dependencies
│   ├── rpc_*.go             # one file per RPC
│   ├── session.go           # refresh-token / session checks
│   ├── verify_email_page.go # HTML page opened by the email link
│   ├── authorization.go     # bearer token and role checks
│   ├── cors.go, logger.go, metadata.go, error.go, converter.go
│   └── *_test.go
├── api/                     # older Gin REST server (accounts, transfers); not started by main.go
├── proto/                   # .proto definitions          → generated into pb/
├── pb/                      # generated protobuf / gRPC / gateway code
├── db/
│   ├── migration/           # SQL migrations (run on startup)
│   ├── query/               # SQL for sqlc
│   ├── sqlc/                # generated queries, transactions (tx_*.go), error helpers
│   └── mock/                # generated mock Store
├── worker/                  # Asynq task distributor and processor, verification-email task
├── ratelimit/               # Redis and in-memory rate limiters
├── mail/                    # Gmail sender
├── token/                   # PASETO (and JWT) token makers
├── util/                    # config loading and validation, passwords, roles, helpers
├── val/                     # input validators
├── doc/                     # Swagger JSON, embedded statik files, db.dbml
├── eks/                     # Kubernetes manifests and SETUP.md
├── .github/workflows/       # test.yml, deploy.yml
├── Dockerfile               # multi-stage, non-root, no secrets
├── docker-compose.yaml      # postgres, redis, api
├── install.sh               # local setup for macOS
├── app.env.example          # configuration template
└── Makefile
```

## License

MIT License

## Author

**Satvik Patil**
- GitHub: [@satvikmpatil](https://github.com/satvikmpatil)
- Email: 7satvikpatil@gmail.com
