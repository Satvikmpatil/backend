package gapi

import (
	"context"
	"errors"

	db "github.com/satvikmpatil/simplebank/db/sqlc"
	"github.com/satvikmpatil/simplebank/pb"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func (server *Server) RenewAccessToken(ctx context.Context, req *pb.RenewAccessTokenRequest) (*pb.RenewAccessTokenResponse, error) {
	if req.GetRefreshToken() == "" {
		return nil, status.Error(codes.InvalidArgument, "refresh_token is required")
	}

	_, session, err := server.loadRefreshSession(ctx, req.GetRefreshToken(), false)
	if err != nil {
		return nil, err
	}

	// Read the user again instead of copying the role from the refresh token,
	// so a role change (or a deleted user) takes effect on the next renewal.
	user, err := server.store.GetUser(ctx, session.Username)
	if err != nil {
		if errors.Is(err, db.ErrRecordNotFound) {
			return nil, status.Error(codes.Unauthenticated, "user no longer exists")
		}
		return nil, internalError("failed to get user", err)
	}

	accessToken, accessPayload, err := server.tokenMaker.CreateToken(user.Username, user.Role, server.config.AccessTokenDuration)
	if err != nil {
		return nil, internalError("failed to create access token", err)
	}

	return &pb.RenewAccessTokenResponse{
		AccessToken:          accessToken,
		AccessTokenExpiresAt: timestamppb.New(accessPayload.ExpiredAt),
	}, nil
}
