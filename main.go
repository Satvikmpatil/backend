package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/hibiken/asynq"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/golang-migrate/migrate/v4"
	_ "github.com/golang-migrate/migrate/v4/database/pgx/v5"
	_ "github.com/golang-migrate/migrate/v4/source/file"
	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rakyll/statik/fs"
	"github.com/redis/go-redis/v9"
	"github.com/satvikmpatil/simplebank/api"
	db "github.com/satvikmpatil/simplebank/db/sqlc"
	_ "github.com/satvikmpatil/simplebank/doc/statik"
	"github.com/satvikmpatil/simplebank/gapi"
	"github.com/satvikmpatil/simplebank/mail"
	"github.com/satvikmpatil/simplebank/pb"
	"github.com/satvikmpatil/simplebank/ratelimit"
	"github.com/satvikmpatil/simplebank/util"
	"github.com/satvikmpatil/simplebank/worker"
	"golang.org/x/sync/errgroup"
	"google.golang.org/grpc"
	"google.golang.org/grpc/reflection"
	"google.golang.org/protobuf/encoding/protojson"
)

// shutdownTimeout bounds how long in-flight requests and tasks get to finish after
// SIGINT/SIGTERM. Kubernetes waits 30s by default before SIGKILL, so stay below that.
const shutdownTimeout = 20 * time.Second

func main() {
	config, err := util.LoadConfig(".")
	if err != nil {
		log.Fatal().Err(err).Msg("cannot load config")
	}
	if config.Env == "dev" {
		log.Logger = log.Output(zerolog.ConsoleWriter{Out: os.Stderr})
	}

	// ctx is cancelled on Ctrl+C (SIGINT) or SIGTERM (docker stop, kubectl delete pod, rollouts)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	connPool, err := pgxpool.New(ctx, config.DBSource)
	if err != nil {
		log.Fatal().Err(err).Msg("cannot connect to db")
	}

	// Run DB migrations
	runDBMigration(config.MigrationURL, config.DBSource)

	store := db.NewStore(connPool)

	redisOpt := asynq.RedisClientOpt{
		Addr: config.RedisAddress,
	}
	taskDistributor := worker.NewRedisTaskDistributor(redisOpt)
	taskProcessor := startTaskProcessor(config, redisOpt, store)

	// Redis also holds the rate-limit counters (failed logins, verification resends),
	// so the limits hold across all replicas.
	redisClient := redis.NewClient(&redis.Options{Addr: config.RedisAddress})
	limiter := ratelimit.NewRedisLimiter(redisClient)

	// one server instance answers both gRPC and the HTTP gateway
	server, err := gapi.NewServer(config, store, taskDistributor, limiter)
	if err != nil {
		log.Fatal().Err(err).Msg("cannot create server")
	}

	waitGroup, ctx := errgroup.WithContext(ctx)
	runGrpcServer(ctx, waitGroup, config, server)
	runGatewayServer(ctx, waitGroup, config, server)

	// Blocks until a signal arrives (or a server fails), and the servers have drained.
	err = waitGroup.Wait()

	// Order matters: stop taking new requests first (done above), then let running
	// background tasks finish, then close the database they use.
	log.Info().Msg("stopping task processor")
	taskProcessor.Shutdown()
	if closeErr := taskDistributor.Close(); closeErr != nil {
		log.Error().Err(closeErr).Msg("failed to close task distributor")
	}
	if closeErr := redisClient.Close(); closeErr != nil {
		log.Error().Err(closeErr).Msg("failed to close redis client")
	}
	connPool.Close()

	if err != nil {
		log.Error().Err(err).Msg("server stopped with error")
		os.Exit(1)
	}
	log.Info().Msg("shutdown complete")

	// Or run HTTP server
	// runGinServer(config, store)
}

func startTaskProcessor(config util.Config, redisOpt asynq.RedisClientOpt, store db.Store) worker.TaskProcessor {
	// VERIFY_EMAIL_BASE_URL format is checked by config.Validate at startup.
	var mailer mail.EmailSender
	if config.EmailSenderPassword != "" {
		mailer = mail.NewGmailSender(config.EmailSenderName, config.EmailSenderAddress, config.EmailSenderPassword)
		log.Info().Msg("email sending enabled")
	} else {
		log.Warn().Msg("EMAIL_SENDER_PASSWORD not set: emails will only be logged")
	}
	taskProcessor := worker.NewRedisTaskProcessor(redisOpt, store, mailer, config.VerifyEmailBaseURL)
	log.Info().Msg("start task processor")
	if err := taskProcessor.Start(); err != nil {
		log.Fatal().Err(err).Msg("failed to start task processor")
	}
	return taskProcessor
}

func runDBMigration(migrationURL string, dbSource string) {
	migration, err := migrate.New(migrationURL, migrateDatabaseURL(dbSource))
	if err != nil {
		log.Fatal().Err(err).Msg("cannot create new migrate instance")
	}

	if err = migration.Up(); err != nil && err != migrate.ErrNoChange {
		log.Fatal().Err(err).Msg("failed to run migrate up")
	}

	log.Info().Msg("db migrated successfully")
}

// migrateDatabaseURL turns a postgres:// or postgresql:// URL into the pgx5:// scheme
// that golang-migrate's pgx driver is registered under.
func migrateDatabaseURL(dbSource string) string {
	for _, scheme := range []string{"postgresql://", "postgres://"} {
		if strings.HasPrefix(dbSource, scheme) {
			return "pgx5://" + strings.TrimPrefix(dbSource, scheme)
		}
	}
	return dbSource
}

func runGrpcServer(ctx context.Context, waitGroup *errgroup.Group, config util.Config, server *gapi.Server) {
	grpcLogger := grpc.UnaryInterceptor(gapi.GrpcLogger)
	grpcServer := grpc.NewServer(grpcLogger)
	pb.RegisterSimplebankServer(grpcServer, server)
	reflection.Register(grpcServer)

	listener, err := net.Listen("tcp", config.GRPCServerAddress)
	if err != nil {
		log.Fatal().Err(err).Msg("cannot create listener")
	}

	waitGroup.Go(func() error {
		log.Info().Msgf("start gRPC server at %s", listener.Addr().String())
		err := grpcServer.Serve(listener)
		if err != nil && !errors.Is(err, grpc.ErrServerStopped) {
			log.Error().Err(err).Msg("gRPC server failed to serve")
			return err
		}
		return nil
	})

	waitGroup.Go(func() error {
		<-ctx.Done()
		log.Info().Msg("graceful shutdown gRPC server")

		// GracefulStop waits for in-flight RPCs; fall back to a hard stop if they hang.
		stopped := make(chan struct{})
		go func() {
			grpcServer.GracefulStop()
			close(stopped)
		}()
		select {
		case <-stopped:
		case <-time.After(shutdownTimeout):
			log.Warn().Msg("gRPC graceful stop timed out, forcing stop")
			grpcServer.Stop()
		}
		log.Info().Msg("gRPC server is stopped")
		return nil
	})
}

func runGatewayServer(ctx context.Context, waitGroup *errgroup.Group, config util.Config, server *gapi.Server) {
	grpcMux := runtime.NewServeMux(
		runtime.WithMarshalerOption(runtime.MIMEWildcard, &runtime.JSONPb{
			MarshalOptions: protojson.MarshalOptions{
				UseProtoNames: true,
			},
			UnmarshalOptions: protojson.UnmarshalOptions{
				DiscardUnknown: true,
			},
		}),
	)
	// Deliberately not tied to ctx: handlers must keep working while we drain requests.
	handlerCtx, cancelHandlers := context.WithCancel(context.Background())
	err := pb.RegisterSimplebankHandlerServer(handlerCtx, grpcMux, server)
	if err != nil {
		log.Fatal().Err(err).Msg("cannot register handler server")
	}

	mux := http.NewServeMux()
	mux.Handle("/", grpcMux)
	// page opened from the link in the verification email
	mux.Handle("/verify_email", server.VerifyEmailPage())

	// Serve swagger documentation using statik
	statikFS, err := fs.New()
	if err != nil {
		log.Fatal().Err(err).Msg("cannot create statik fs")
	}
	swaggerHandler := http.StripPrefix("/swagger/", http.FileServer(statikFS))
	mux.Handle("/swagger/", swaggerHandler)

	httpServer := &http.Server{
		// timeouts stop slow or idle clients from holding connections open forever
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
		Handler:           gapi.HttpLogger(gapi.CORS(gapi.ParseAllowedOrigins(config.AllowedOrigins), mux)),
	}

	listener, err := net.Listen("tcp", config.HTTPServerAddress)
	if err != nil {
		log.Fatal().Err(err).Msg("cannot create listener")
	}

	waitGroup.Go(func() error {
		log.Info().Msgf("start HTTP gateway server at %s", listener.Addr().String())
		err := httpServer.Serve(listener)
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error().Err(err).Msg("HTTP gateway server failed to serve")
			return err
		}
		return nil
	})

	waitGroup.Go(func() error {
		<-ctx.Done()
		log.Info().Msg("graceful shutdown HTTP gateway server")

		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		err := httpServer.Shutdown(shutdownCtx)
		cancelHandlers()
		if err != nil {
			log.Error().Err(err).Msg("failed to shutdown HTTP gateway server")
			return err
		}
		log.Info().Msg("HTTP gateway server is stopped")
		return nil
	})
}

//lint:ignore U1000 kept as the alternative to the gRPC gateway; switch to it in main()
func runGinServer(config util.Config, store db.Store) {
	server, err := api.NewServer(config, store)
	if err != nil {
		log.Fatal().Err(err).Msg("cannot create server")
	}
	err = server.Start(config.HTTPServerAddress)
	if err != nil {
		log.Fatal().Err(err).Msg("cannot start server")
	}
}
