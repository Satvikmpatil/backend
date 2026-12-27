package gapi

import (
	"context"
	"errors"
	"time"

	db "github.com/satvikmpatil/simplebank/db/sqlc"
	"github.com/satvikmpatil/simplebank/token"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// loadRefreshSession checks a refresh token and returns its session. It returns gRPC
// status errors. A blocked (logged-out) session is an error unless allowBlocked is set.
func (server *Server) loadRefreshSession(ctx context.Context, refreshToken string, allowBlocked bool) (*token.Payload, db.Session, error) {
	payload, err := server.tokenMaker.VerifyToken(refreshToken)
	if err != nil {
		return nil, db.Session{}, status.Errorf(codes.Unauthenticated, "invalid refresh token: %s", err)
	}

	session, err := server.store.GetSession(ctx, payload.ID)
	if err != nil {
		if errors.Is(err, db.ErrRecordNotFound) {
			return nil, db.Session{}, status.Error(codes.Unauthenticated, "session not found")
		}
		return nil, db.Session{}, internalError("failed to get session", err)
	}

	// the token must be the exact one issued for this session, for this user
	if session.RefreshToken != refreshToken || session.Username != payload.Username {
		return nil, db.Session{}, status.Error(codes.Unauthenticated, "refresh token does not match the session")
	}
	if session.IsBlocked && !allowBlocked {
		return nil, db.Session{}, status.Error(codes.Unauthenticated, "session is blocked")
	}
	if time.Now().After(session.ExpiresAt) {
		return nil, db.Session{}, status.Error(codes.Unauthenticated, "session has expired")
	}
	return payload, session, nil
}
