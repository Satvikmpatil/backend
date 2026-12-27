package gapi

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
	"time"

	"github.com/golang/mock/gomock"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	mockdb "github.com/satvikmpatil/simplebank/db/mock"
	db "github.com/satvikmpatil/simplebank/db/sqlc"
	"github.com/satvikmpatil/simplebank/pb"
	"github.com/satvikmpatil/simplebank/token"
	"github.com/satvikmpatil/simplebank/util"
	mockwk "github.com/satvikmpatil/simplebank/worker/mock"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

// newContextWithBearerToken builds an incoming gRPC context carrying
// "authorization: bearer <token>", the way a real client request arrives.
func newContextWithBearerToken(t *testing.T, tokenMaker token.Maker, username string, role string, duration time.Duration) context.Context {
	accessToken, _, err := tokenMaker.CreateToken(username, role, duration)
	require.NoError(t, err)

	md := metadata.MD{
		authorizationHeader: []string{fmt.Sprintf("%s %s", authorizationBearer, accessToken)},
	}
	return metadata.NewIncomingContext(context.Background(), md)
}

func TestUpdateUserAPI(t *testing.T) {
	user, _ := randomUser(t)

	newName := util.RandomOwner()
	newEmail := util.RandomEmail()

	updatedUser := user
	updatedUser.FullName = newName
	updatedUser.Email = newEmail

	validReq := func() *pb.UpdateUserRequest {
		return &pb.UpdateUserRequest{
			Username: user.Username,
			FullName: &newName,
			Email:    &newEmail,
		}
	}

	testCases := []struct {
		name          string
		req           *pb.UpdateUserRequest
		buildContext  func(t *testing.T, tokenMaker token.Maker) context.Context
		buildStubs    func(store *mockdb.MockStore)
		checkResponse func(t *testing.T, res *pb.UpdateUserResponse, err error)
	}{
		{
			name: "OK",
			req:  validReq(),
			buildContext: func(t *testing.T, tokenMaker token.Maker) context.Context {
				return newContextWithBearerToken(t, tokenMaker, user.Username, util.DepositorRole, time.Minute)
			},
			buildStubs: func(store *mockdb.MockStore) {
				arg := db.UpdateUserParams{
					Username: user.Username,
					FullName: pgtype.Text{String: newName, Valid: true},
					Email:    pgtype.Text{String: newEmail, Valid: true},
				}
				store.EXPECT().UpdateUser(gomock.Any(), gomock.Eq(arg)).Times(1).Return(updatedUser, nil)
			},
			checkResponse: func(t *testing.T, res *pb.UpdateUserResponse, err error) {
				require.NoError(t, err)
				require.NotNil(t, res)
				require.Equal(t, user.Username, res.GetUser().Username)
				require.Equal(t, newName, res.GetUser().FullName)
				require.Equal(t, newEmail, res.GetUser().Email)
			},
		},
		{
			name: "UserNotFound",
			req:  validReq(),
			buildContext: func(t *testing.T, tokenMaker token.Maker) context.Context {
				return newContextWithBearerToken(t, tokenMaker, user.Username, util.DepositorRole, time.Minute)
			},
			buildStubs: func(store *mockdb.MockStore) {
				store.EXPECT().UpdateUser(gomock.Any(), gomock.Any()).Times(1).Return(db.User{}, db.ErrRecordNotFound)
			},
			checkResponse: func(t *testing.T, res *pb.UpdateUserResponse, err error) {
				require.Error(t, err)
				require.Equal(t, codes.NotFound, status.Code(err))
			},
		},
		{
			name: "EmailAlreadyUsed",
			req:  validReq(),
			buildContext: func(t *testing.T, tokenMaker token.Maker) context.Context {
				return newContextWithBearerToken(t, tokenMaker, user.Username, util.DepositorRole, time.Minute)
			},
			buildStubs: func(store *mockdb.MockStore) {
				store.EXPECT().UpdateUser(gomock.Any(), gomock.Any()).Times(1).
					Return(db.User{}, &pgconn.PgError{Code: db.UniqueViolation})
			},
			checkResponse: func(t *testing.T, res *pb.UpdateUserResponse, err error) {
				require.Error(t, err)
				require.Equal(t, codes.AlreadyExists, status.Code(err))
			},
		},
		{
			name: "InternalError",
			req:  validReq(),
			buildContext: func(t *testing.T, tokenMaker token.Maker) context.Context {
				return newContextWithBearerToken(t, tokenMaker, user.Username, util.DepositorRole, time.Minute)
			},
			buildStubs: func(store *mockdb.MockStore) {
				store.EXPECT().UpdateUser(gomock.Any(), gomock.Any()).Times(1).Return(db.User{}, sql.ErrConnDone)
			},
			checkResponse: func(t *testing.T, res *pb.UpdateUserResponse, err error) {
				require.Error(t, err)
				require.Equal(t, codes.Internal, status.Code(err))
			},
		},
		{
			name: "ExpiredToken",
			req:  validReq(),
			buildContext: func(t *testing.T, tokenMaker token.Maker) context.Context {
				return newContextWithBearerToken(t, tokenMaker, user.Username, util.DepositorRole, -time.Minute)
			},
			buildStubs: func(store *mockdb.MockStore) {
				store.EXPECT().UpdateUser(gomock.Any(), gomock.Any()).Times(0)
			},
			checkResponse: func(t *testing.T, res *pb.UpdateUserResponse, err error) {
				require.Error(t, err)
				require.Equal(t, codes.Unauthenticated, status.Code(err))
			},
		},
		{
			name: "NoAuthorization",
			req:  validReq(),
			buildContext: func(t *testing.T, tokenMaker token.Maker) context.Context {
				return context.Background()
			},
			buildStubs: func(store *mockdb.MockStore) {
				store.EXPECT().UpdateUser(gomock.Any(), gomock.Any()).Times(0)
			},
			checkResponse: func(t *testing.T, res *pb.UpdateUserResponse, err error) {
				require.Error(t, err)
				require.Equal(t, codes.Unauthenticated, status.Code(err))
			},
		},
		{
			name: "UnsupportedAuthType",
			req:  validReq(),
			buildContext: func(t *testing.T, tokenMaker token.Maker) context.Context {
				md := metadata.MD{authorizationHeader: []string{"basic dXNlcjpwYXNz"}}
				return metadata.NewIncomingContext(context.Background(), md)
			},
			buildStubs: func(store *mockdb.MockStore) {
				store.EXPECT().UpdateUser(gomock.Any(), gomock.Any()).Times(0)
			},
			checkResponse: func(t *testing.T, res *pb.UpdateUserResponse, err error) {
				require.Error(t, err)
				require.Equal(t, codes.Unauthenticated, status.Code(err))
			},
		},
		{
			name: "GarbageToken",
			req:  validReq(),
			buildContext: func(t *testing.T, tokenMaker token.Maker) context.Context {
				md := metadata.MD{authorizationHeader: []string{"bearer not-a-real-token"}}
				return metadata.NewIncomingContext(context.Background(), md)
			},
			buildStubs: func(store *mockdb.MockStore) {
				store.EXPECT().UpdateUser(gomock.Any(), gomock.Any()).Times(0)
			},
			checkResponse: func(t *testing.T, res *pb.UpdateUserResponse, err error) {
				require.Error(t, err)
				require.Equal(t, codes.Unauthenticated, status.Code(err))
			},
		},
		{
			// A banker may update any user.
			name: "BankerCanUpdateOtherUser",
			req:  validReq(),
			buildContext: func(t *testing.T, tokenMaker token.Maker) context.Context {
				return newContextWithBearerToken(t, tokenMaker, "a_banker", util.BankerRole, time.Minute)
			},
			buildStubs: func(store *mockdb.MockStore) {
				arg := db.UpdateUserParams{
					Username: user.Username,
					FullName: pgtype.Text{String: newName, Valid: true},
					Email:    pgtype.Text{String: newEmail, Valid: true},
				}
				store.EXPECT().UpdateUser(gomock.Any(), gomock.Eq(arg)).Times(1).Return(updatedUser, nil)
			},
			checkResponse: func(t *testing.T, res *pb.UpdateUserResponse, err error) {
				require.NoError(t, err)
				require.Equal(t, user.Username, res.GetUser().Username)
			},
		},
		{
			// A role the endpoint does not list is refused, even for the user's own record.
			name: "UnknownRole",
			req:  validReq(),
			buildContext: func(t *testing.T, tokenMaker token.Maker) context.Context {
				return newContextWithBearerToken(t, tokenMaker, user.Username, "guest", time.Minute)
			},
			buildStubs: func(store *mockdb.MockStore) {
				store.EXPECT().UpdateUser(gomock.Any(), gomock.Any()).Times(0)
			},
			checkResponse: func(t *testing.T, res *pb.UpdateUserResponse, err error) {
				require.Error(t, err)
				require.Equal(t, codes.PermissionDenied, status.Code(err))
			},
		},
		{
			// Tokens issued before roles existed have no role and must be refused.
			name: "TokenWithoutRole",
			req:  validReq(),
			buildContext: func(t *testing.T, tokenMaker token.Maker) context.Context {
				return newContextWithBearerToken(t, tokenMaker, user.Username, "", time.Minute)
			},
			buildStubs: func(store *mockdb.MockStore) {
				store.EXPECT().UpdateUser(gomock.Any(), gomock.Any()).Times(0)
			},
			checkResponse: func(t *testing.T, res *pb.UpdateUserResponse, err error) {
				require.Error(t, err)
				require.Equal(t, codes.PermissionDenied, status.Code(err))
			},
		},
		{
			name: "WrongUser",
			req:  validReq(),
			buildContext: func(t *testing.T, tokenMaker token.Maker) context.Context {
				return newContextWithBearerToken(t, tokenMaker, "someone_else", util.DepositorRole, time.Minute)
			},
			buildStubs: func(store *mockdb.MockStore) {
				store.EXPECT().UpdateUser(gomock.Any(), gomock.Any()).Times(0)
			},
			checkResponse: func(t *testing.T, res *pb.UpdateUserResponse, err error) {
				require.Error(t, err)
				require.Equal(t, codes.PermissionDenied, status.Code(err))
			},
		},
		{
			name: "InvalidEmail",
			req: func() *pb.UpdateUserRequest {
				bad := "invalid-email"
				return &pb.UpdateUserRequest{Username: user.Username, Email: &bad}
			}(),
			buildContext: func(t *testing.T, tokenMaker token.Maker) context.Context {
				return newContextWithBearerToken(t, tokenMaker, user.Username, util.DepositorRole, time.Minute)
			},
			buildStubs: func(store *mockdb.MockStore) {
				store.EXPECT().UpdateUser(gomock.Any(), gomock.Any()).Times(0)
			},
			checkResponse: func(t *testing.T, res *pb.UpdateUserResponse, err error) {
				require.Error(t, err)
				require.Equal(t, codes.InvalidArgument, status.Code(err))
			},
		},
	}

	for i := range testCases {
		tc := testCases[i]

		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			defer ctrl.Finish()

			store := mockdb.NewMockStore(ctrl)
			tc.buildStubs(store)

			server := newTestServer(t, store, mockwk.NewMockTaskDistributor(ctrl))
			ctx := tc.buildContext(t, server.tokenMaker)

			res, err := server.UpdateUser(ctx, tc.req)
			tc.checkResponse(t, res, err)
		})
	}
}
