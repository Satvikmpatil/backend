package gapi

import (
	"context"

	"github.com/satvikmpatil/simplebank/pb"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// LogoutUser blocks the session, so its refresh token can no longer renew access
// tokens. Access tokens already issued stay valid until they expire. Logging out
// twice is fine.
func (server *Server) LogoutUser(ctx context.Context, req *pb.LogoutUserRequest) (*pb.LogoutUserResponse, error) {
	if req.GetRefreshToken() == "" {
		return nil, status.Error(codes.InvalidArgument, "refresh_token is required")
	}

	_, session, err := server.loadRefreshSession(ctx, req.GetRefreshToken(), true)
	if err != nil {
		return nil, err
	}

	if !session.IsBlocked {
		if err := server.store.BlockSession(ctx, session.ID); err != nil {
			return nil, internalError("failed to block session", err)
		}
	}
	return &pb.LogoutUserResponse{}, nil
}
