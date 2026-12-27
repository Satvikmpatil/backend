# Build stage
FROM golang:1.27-alpine AS builder
WORKDIR /app
# download modules in their own layer so code changes don't re-download them
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o main main.go

# Run stage
FROM alpine:3.24
WORKDIR /app

# run as an unprivileged user (uid 10001), not root
RUN addgroup -S -g 10001 app && adduser -S -u 10001 -G app app

COPY --from=builder /app/main .
COPY start.sh .
# Config comes from environment variables (Kubernetes Secret, docker --env-file)
# or an app.env mounted at /app/app.env. Secrets are never baked into the image.
COPY db/migration ./db/migration

USER 10001

EXPOSE 8080 9090
CMD ["/app/main"]
ENTRYPOINT ["/app/start.sh"]
