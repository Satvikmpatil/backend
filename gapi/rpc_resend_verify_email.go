package gapi

import (
	"context"
	"errors"
	"time"

	"github.com/hibiken/asynq"
	"github.com/rs/zerolog/log"
	db "github.com/satvikmpatil/simplebank/db/sqlc"
	"github.com/satvikmpatil/simplebank/pb"
	"github.com/satvikmpatil/simplebank/worker"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const (
	resendVerifyEmailLimit  = 3
	resendVerifyEmailWindow = time.Hour
)

// ResendVerifyEmail sends a new verification link to the logged-in user, for example
// when the first link expired. Limited per user so it can't be used to spam an inbox.
func (server *Server) ResendVerifyEmail(ctx context.Context, req *pb.ResendVerifyEmailRequest) (*pb.ResendVerifyEmailResponse, error) {
	authPayload, err := server.authorizeUser(ctx, nil)
	if err != nil {
		return nil, unauthenticatedError(err)
	}

	user, err := server.store.GetUser(ctx, authPayload.Username)
	if err != nil {
		if errors.Is(err, db.ErrRecordNotFound) {
			return nil, status.Error(codes.NotFound, "user not found")
		}
		return nil, internalError("failed to get user", err)
	}
	if user.IsEmailVerified {
		return nil, status.Error(codes.FailedPrecondition, "email is already verified")
	}

	key := "resend_verify_email:" + user.Username
	blocked, err := server.limiter.Blocked(ctx, key, resendVerifyEmailLimit)
	if err != nil {
		// Redis trouble must not stop users; log it and allow the request
		log.Error().Err(err).Msg("rate limiter unavailable")
	}
	if blocked {
		return nil, status.Error(codes.ResourceExhausted, "too many verification emails requested, try again later")
	}
	if err := server.limiter.Hit(ctx, key, resendVerifyEmailWindow); err != nil {
		log.Error().Err(err).Msg("rate limiter unavailable")
	}

	payload := &worker.PayloadSendVerifyEmail{Username: user.Username, Email: user.Email}
	err = server.taskDistributor.DistributeTaskSendVerifyEmail(ctx, payload,
		asynq.MaxRetry(10),
		asynq.Queue("critical"),
	)
	if err != nil {
		return nil, internalError("failed to queue verification email", err)
	}
	return &pb.ResendVerifyEmailResponse{IsSent: true}, nil
}
