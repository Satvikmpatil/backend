#!/usr/bin/env bash
# Local setup for Simple Bank (macOS, Homebrew). Safe to re-run.
#   ./install.sh            install tools, create app.env, start the stack
#   ./install.sh --no-run   install tools and app.env only
set -euo pipefail
cd "$(dirname "$0")"

RUN=1
[ "${1:-}" = "--no-run" ] && RUN=0

say() { printf '\n==> %s\n' "$*"; }
have() { command -v "$1" >/dev/null 2>&1; }

if ! have brew; then
  echo "Homebrew is required: https://brew.sh" >&2
  exit 1
fi

say "Checking tools"
have go      || brew install go
have migrate || brew install golang-migrate
have protoc  || brew install protobuf
have kubectl || echo "(optional) kubectl not installed: brew install kubectl"

if ! have docker; then
  echo "Docker is required. Install Docker Desktop: brew install --cask docker" >&2
  echo "Then open it once and re-run ./install.sh" >&2
  exit 1
fi
docker info >/dev/null 2>&1 || { echo "Docker is installed but not running. Start Docker Desktop and re-run." >&2; exit 1; }

say "Installing Go tools"
export PATH="$PATH:$(go env GOPATH)/bin"
have sqlc    || go install github.com/sqlc-dev/sqlc/cmd/sqlc@latest
# must match github.com/golang/mock in go.mod, or generated mocks won't compile
have mockgen || go install github.com/golang/mock/mockgen@v1.6.0
have statik  || go install github.com/rakyll/statik@latest
for p in google.golang.org/protobuf/cmd/protoc-gen-go@latest \
         google.golang.org/grpc/cmd/protoc-gen-go-grpc@latest \
         github.com/grpc-ecosystem/grpc-gateway/v2/protoc-gen-grpc-gateway@latest \
         github.com/grpc-ecosystem/grpc-gateway/v2/protoc-gen-openapiv2@latest; do
  go install "$p"
done
# the Makefile calls the gateway plugin with an underscore
GOBIN="$(go env GOPATH)/bin"
[ -e "$GOBIN/protoc-gen-grpc_gateway" ] || ln -s "$GOBIN/protoc-gen-grpc-gateway" "$GOBIN/protoc-gen-grpc_gateway"
echo "Go tools in $GOBIN (add it to your PATH: export PATH=\$PATH:$GOBIN)"

say "Go dependencies"
go mod download

say "app.env"
if [ -f app.env ]; then
  echo "app.env already exists, leaving it alone"
else
  cp app.env.example app.env
  KEY="$(openssl rand -hex 16)"
  sed -i '' "s/^TOKEN_SYMMETRIC_KEY=.*/TOKEN_SYMMETRIC_KEY=$KEY/" app.env
  echo "Created app.env with a random TOKEN_SYMMETRIC_KEY."
  echo "Emails are only logged until you set EMAIL_SENDER_ADDRESS/PASSWORD (Gmail App Password)."
fi

if [ "$RUN" = 1 ]; then
  say "Starting Postgres, Redis and the API (docker compose)"
  docker compose up -d --build
  echo
  echo "HTTP:    http://localhost:8080"
  echo "gRPC:    localhost:9090"
  echo "Swagger: http://localhost:8080/swagger/"
  echo "Logs:    docker compose logs -f api"
  echo "Stop:    docker compose down   (keeps data; never add -v unless you want it wiped)"
fi
