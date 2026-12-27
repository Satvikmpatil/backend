# Bank Backend

![Go](https://img.shields.io/badge/Go-00ADD8?style=for-the-badge&logo=go&logoColor=white)
![Postgres](https://img.shields.io/badge/PostgreSQL-316192?style=for-the-badge&logo=postgresql&logoColor=white)
![Redis](https://img.shields.io/badge/Redis-DC382D?style=for-the-badge&logo=redis&logoColor=white)
![gRPC](https://img.shields.io/badge/gRPC-244c5a?style=for-the-badge&logo=google&logoColor=white)
![Docker](https://img.shields.io/badge/Docker-2496ED?style=for-the-badge&logo=docker&logoColor=white)
![Kubernetes](https://img.shields.io/badge/Kubernetes-326CE5?style=for-the-badge&logo=kubernetes&logoColor=white)
![AWS](https://img.shields.io/badge/AWS-232F3E?style=for-the-badge&logo=amazon-aws&logoColor=white)

A banking backend in Go: gRPC API with a REST gateway, PASETO auth with roles,
email verification through a Redis task queue, and deployment to AWS EKS.

![Backend architecture](doc/backend-architecture.png)

![AWS architecture](doc/architecture.png)

## Features

- REST (gRPC-Gateway) and gRPC from one set of handlers, with Swagger UI
- PASETO access/refresh tokens, sessions, token renewal and logout
- Roles: `depositor` (default) and `banker`
- Email verification with Asynq + Redis, Gmail sender, confirm page, rate-limited resend
- Login lockout after 5 failed attempts in 15 minutes
- Input validation, DB errors mapped to gRPC codes, CORS, graceful shutdown
- Config validated at startup, migrations run on startup
- Non-root Docker image, Kubernetes manifests, CI/CD with GitHub Actions

## Quick start

Needs Docker.

```bash
git clone https://github.com/Satvikmpatil/backend.git
cd backend
./install.sh            # macOS: installs tools, creates app.env, starts everything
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

Stop with `docker compose down`. (`docker compose down -v` also **deletes** the database.)

## API

| Method | REST endpoint | gRPC | Auth |
|--------|---------------|------|------|
| POST | `/v1/create_user` | `CreateUser` | – |
| POST | `/v1/login_user` | `LoginUser` | – |
| PATCH | `/v1/update_user` | `UpdateUser` | Access token |
| POST | `/v1/renew_access_token` | `RenewAccessToken` | Refresh token |
| POST | `/v1/logout_user` | `LogoutUser` | Refresh token |
| POST | `/v1/resend_verify_email` | `ResendVerifyEmail` | Access token |
| GET | `/v1/verify_email` | `VerifyEmail` | – |

The link in the verification email opens `/verify_email`, a page with a confirm button.

```bash
B=http://localhost:8080
curl -X POST $B/v1/create_user \
  -d '{"username":"john","full_name":"John Doe","email":"john@example.com","password":"secret123"}'
curl -X POST $B/v1/login_user -d '{"username":"john","password":"secret123"}'
curl -X PATCH $B/v1/update_user -H "Authorization: Bearer <access_token>" \
  -d '{"username":"john","full_name":"John Smith"}'

grpcurl -plaintext localhost:9090 list pb.Simplebank
```

### Swagger

Open **http://localhost:8080/swagger/** to read and try every REST endpoint in the
browser. The page is built from [doc/swagger/simple_bank.swagger.json](doc/swagger/simple_bank.swagger.json),
which `make proto` regenerates from the `.proto` files and embeds into the binary
(`doc/statik`). Endpoints that need a token are easier to call with curl
(`-H "Authorization: Bearer <access_token>"`).

### Roles

Make a user a banker (no API for this on purpose):

```bash
docker compose exec postgres psql -U root -d simple_bank \
  -c "UPDATE users SET role = 'banker' WHERE username = 'john';"
```

## Configuration

Settings come from `app.env` and/or environment variables (environment wins). All keys
are in [app.env.example](app.env.example). The server refuses to start if a setting is
missing or invalid.

| Variable | Notes |
|----------|-------|
| `DB_SOURCE` | Postgres URL. `sslmode=disable` is only allowed when `ENVIRONMENT=dev` |
| `REDIS_ADDRESS` | Task queue and rate limits |
| `TOKEN_SYMMETRIC_KEY` | 32 characters: `openssl rand -hex 16` |
| `EMAIL_SENDER_PASSWORD` | Gmail App Password. Empty = emails are only logged |
| `VERIFY_EMAIL_BASE_URL` | Link sent in the email (your HTTPS domain in production) |
| `ALLOWED_ORIGINS` | Comma-separated browser origins for CORS |

**Never commit `app.env`.**

## Development

```bash
make network postgres redis    # once: local containers
make createdb                  # once: create the database
make server                    # run the server
make test                      # run tests
```

| After changing | Run |
|----------------|-----|
| SQL in `db/query/` | `make sqlc mock` |
| `.proto` files | `make proto` |
| Database schema | `make new_migrateup name=<description>` |

Tools (installed by `./install.sh`): Go 1.26+, migrate, sqlc, protoc + plugins, statik,
mockgen **v1.6.0** (`github.com/golang/mock`).

Most tests use mocks; `db/sqlc` tests need Postgres on `localhost:5432`.

## Deployment (AWS EKS)

Full guide: **[eks/SETUP.md](eks/SETUP.md)** (ECR, RDS, Secrets Manager, cluster, ingress, TLS, teardown).

Every push to `main` runs the tests, pushes the image to ECR, syncs the secret from
Secrets Manager and rolls out the new version.

## Project structure

```
main.go              starts gRPC, HTTP gateway and worker
gapi/                gRPC handlers (also served as REST)
proto/, pb/          protobuf definitions and generated code
db/                  migrations, sqlc queries, transactions, mocks
worker/              Asynq task distributor and processor
ratelimit/           Redis and in-memory rate limiters
mail/                Gmail sender
token/               PASETO and JWT makers
util/, val/          config, passwords, roles, validators
api/                 older Gin server (accounts, transfers), not started by main.go
doc/                 Swagger UI + JSON, statik, db.dbml, architecture images
eks/                 Kubernetes manifests and SETUP.md
.github/workflows/   test.yml, deploy.yml

Dockerfile           multi-stage build, non-root, no secrets
docker-compose.yaml  postgres, redis, api
start.sh             container entrypoint
install.sh           local setup for macOS
Makefile             dev commands
sqlc.yaml            sqlc config (pgx/v5)
app.env.example      config template (copy to app.env, never commit app.env)
```

## Author

**Satvik Patil** · [@satvikmpatil](https://github.com/satvikmpatil)

## License

MIT
