package gapi

import (
	"context"
	"database/sql"
	"testing"

	"github.com/golang/mock/gomock"
	"github.com/google/uuid"
	mockdb "github.com/satvikmpatil/simplebank/db/mock"
	db "github.com/satvikmpatil/simplebank/db/sqlc"
	"github.com/satvikmpatil/simplebank/pb"
	"github.com/satvikmpatil/simplebank/util"
	mockwk "github.com/satvikmpatil/simplebank/worker/mock"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestLoginUserAPI(t *testing.T) {
	user, password := randomUser(t)

	testCases := []struct {
		name          string
		req           *pb.LoginUserRequest
		buildStubs    func(store *mockdb.MockStore)
		checkResponse func(t *testing.T, res *pb.LoginUserResponse, err error)
	}{
		{
			name: "OK",
			req:  &pb.LoginUserRequest{Username: user.Username, Password: password},
			buildStubs: func(store *mockdb.MockStore) {
				store.EXPECT().GetUser(gomock.Any(), user.Username).Times(1).Return(user, nil)
				store.EXPECT().CreateSession(gomock.Any(), gomock.Any()).Times(1).
					Return(db.Session{ID: uuid.New(), Username: user.Username}, nil)
			},
			checkResponse: func(t *testing.T, res *pb.LoginUserResponse, err error) {
				require.NoError(t, err)
				require.Equal(t, user.Username, res.GetUser().Username)
				require.NotEmpty(t, res.GetAccessToken())
				require.NotEmpty(t, res.GetRefreshToken())
				require.NotEmpty(t, res.GetSessionId())
			},
		},
		{
			// Same answer as a wrong password, so usernames cannot be probed.
			name: "UserNotFound",
			req:  &pb.LoginUserRequest{Username: user.Username, Password: password},
			buildStubs: func(store *mockdb.MockStore) {
				store.EXPECT().GetUser(gomock.Any(), gomock.Any()).Times(1).Return(db.User{}, db.ErrRecordNotFound)
				store.EXPECT().CreateSession(gomock.Any(), gomock.Any()).Times(0)
			},
			checkResponse: func(t *testing.T, res *pb.LoginUserResponse, err error) {
				require.Error(t, err)
				require.Nil(t, res)
				require.Equal(t, codes.Unauthenticated, status.Code(err))
			},
		},
		{
			name: "WrongPassword",
			req:  &pb.LoginUserRequest{Username: user.Username, Password: "not-the-password"},
			buildStubs: func(store *mockdb.MockStore) {
				store.EXPECT().GetUser(gomock.Any(), user.Username).Times(1).Return(user, nil)
				store.EXPECT().CreateSession(gomock.Any(), gomock.Any()).Times(0)
			},
			checkResponse: func(t *testing.T, res *pb.LoginUserResponse, err error) {
				require.Error(t, err)
				require.Nil(t, res)
				require.Equal(t, codes.Unauthenticated, status.Code(err))
			},
		},
		{
			name: "DatabaseErrorOnGetUser",
			req:  &pb.LoginUserRequest{Username: user.Username, Password: password},
			buildStubs: func(store *mockdb.MockStore) {
				store.EXPECT().GetUser(gomock.Any(), gomock.Any()).Times(1).Return(db.User{}, sql.ErrConnDone)
				store.EXPECT().CreateSession(gomock.Any(), gomock.Any()).Times(0)
			},
			checkResponse: func(t *testing.T, res *pb.LoginUserResponse, err error) {
				require.Error(t, err)
				require.Nil(t, res)
				require.Equal(t, codes.Internal, status.Code(err))
			},
		},
		{
			name: "DatabaseErrorOnCreateSession",
			req:  &pb.LoginUserRequest{Username: user.Username, Password: password},
			buildStubs: func(store *mockdb.MockStore) {
				store.EXPECT().GetUser(gomock.Any(), user.Username).Times(1).Return(user, nil)
				store.EXPECT().CreateSession(gomock.Any(), gomock.Any()).Times(1).Return(db.Session{}, sql.ErrConnDone)
			},
			checkResponse: func(t *testing.T, res *pb.LoginUserResponse, err error) {
				require.Error(t, err)
				require.Nil(t, res)
				require.Equal(t, codes.Internal, status.Code(err))
			},
		},
		{
			name: "InvalidUsername",
			req:  &pb.LoginUserRequest{Username: "x!", Password: password},
			buildStubs: func(store *mockdb.MockStore) {
				store.EXPECT().GetUser(gomock.Any(), gomock.Any()).Times(0)
			},
			checkResponse: func(t *testing.T, res *pb.LoginUserResponse, err error) {
				require.Error(t, err)
				require.Nil(t, res)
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
			res, err := server.LoginUser(context.Background(), tc.req)
			tc.checkResponse(t, res, err)
		})
	}
}

// The access and refresh tokens must carry the role stored on the user row.
func TestLoginUserTokensCarryRole(t *testing.T) {
	user, password := randomUser(t)
	user.Role = util.BankerRole

	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	store := mockdb.NewMockStore(ctrl)
	store.EXPECT().GetUser(gomock.Any(), user.Username).Times(1).Return(user, nil)
	store.EXPECT().CreateSession(gomock.Any(), gomock.Any()).Times(1).
		Return(db.Session{ID: uuid.New(), Username: user.Username}, nil)

	server := newTestServer(t, store, mockwk.NewMockTaskDistributor(ctrl))
	res, err := server.LoginUser(context.Background(), &pb.LoginUserRequest{Username: user.Username, Password: password})
	require.NoError(t, err)

	for _, tokenStr := range []string{res.GetAccessToken(), res.GetRefreshToken()} {
		payload, err := server.tokenMaker.VerifyToken(tokenStr)
		require.NoError(t, err)
		require.Equal(t, user.Username, payload.Username)
		require.Equal(t, util.BankerRole, payload.Role)
	}
}
