package gapi

import (
	"context"
	"errors"
	"time"

	"github.com/rs/zerolog/log"

	db "github.com/satvikmpatil/simplebank/db/sqlc"
	"github.com/satvikmpatil/simplebank/pb"
	"github.com/satvikmpatil/simplebank/util"
	"github.com/satvikmpatil/simplebank/val"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	maxFailedLogins   = 5
	failedLoginWindow = 15 * time.Minute
)

func (server *Server) LoginUser(ctx context.Context, req *pb.LoginUserRequest) (*pb.LoginUserResponse, error) {
	violations := ValidateLoginUserReq(req)
	if violations != nil {
		return nil, invalidArgumentError(violations)
	}

	// Too many failed attempts lock the username for a while, whatever the password.
	failKey := "login_failed:" + req.GetUsername()
	blocked, err := server.limiter.Blocked(ctx, failKey, maxFailedLogins)
	if err != nil {
		// Redis trouble must not lock everyone out; log it and continue
		log.Error().Err(err).Msg("rate limiter unavailable")
	}
	if blocked {
		return nil, status.Error(codes.ResourceExhausted, "too many failed login attempts, try again later")
	}
	recordFailure := func() {
		if err := server.limiter.Hit(ctx, failKey, failedLoginWindow); err != nil {
			log.Error().Err(err).Msg("rate limiter unavailable")
		}
	}

	mtdt, err := server.extractMetadata(ctx)
	if err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "failed to get metadata: %s", err)
	}

	user, err := server.store.GetUser(ctx, req.GetUsername())
	if err != nil {
		if errors.Is(err, db.ErrRecordNotFound) {
			// same answer and same bcrypt delay as a wrong password, so usernames cannot be probed
			util.CheckPasswordForMissingUser(req.GetPassword())
			recordFailure()
			return nil, status.Errorf(codes.Unauthenticated, "incorrect username or password")
		}
		return nil, internalError("failed to find user", err)
	}

	err = util.CheckPassword(req.Password, user.HashedPassword)
	if err != nil {
		recordFailure()
		return nil, status.Errorf(codes.Unauthenticated, "incorrect username or password")
	}

	if err := server.limiter.Reset(ctx, failKey); err != nil {
		log.Error().Err(err).Msg("rate limiter unavailable")
	}

	accessToken, accessPayload, err := server.tokenMaker.CreateToken(
		user.Username,
		user.Role,
		server.config.AccessTokenDuration,
	)
	if err != nil {
		return nil, internalError("failed to create access token", err)
	}
	refreshToken, refreshPayload, err := server.tokenMaker.CreateToken(
		user.Username,
		user.Role,
		server.config.RefreshTokenDuration,
	)
	if err != nil {
		return nil, internalError("failed to create refresh token", err)
	}
	session, err := server.store.CreateSession(ctx, db.CreateSessionParams{
		ID:           refreshPayload.ID,
		Username:     user.Username,
		RefreshToken: refreshToken,
		UserAgent:    mtdt.UserAgent,
		ClientIp:     mtdt.ClientIp,
		IsBlocked:    false,
		ExpiresAt:    refreshPayload.ExpiredAt,
	})
	if err != nil {
		return nil, internalError("failed to create session", err)
	}

	rsp := &pb.LoginUserResponse{
		User:                  convertUser(user),
		SessionId:             session.ID.String(),
		AccessToken:           accessToken,
		RefreshToken:          refreshToken,
		AccessTokenExpiresAt:  timestamppb.New(accessPayload.ExpiredAt),
		RefreshTokenExpiresAt: timestamppb.New(refreshPayload.ExpiredAt),
	}
	return rsp, nil
}

func ValidateLoginUserReq(req *pb.LoginUserRequest) (violations []*errdetails.BadRequest_FieldViolation) {
	if err := val.ValidateUserName(req.GetUsername()); err != nil {
		violations = append(violations, fieldViolation("username", err))
	}
	if err := val.ValidatePassword(req.GetPassword()); err != nil {
		violations = append(violations, fieldViolation("password", err))
	}
	return violations
}
