package gapi

import (
	"context"
	"database/sql"
	"testing"

	"github.com/golang/mock/gomock"
	mockdb "github.com/satvikmpatil/simplebank/db/mock"
	db "github.com/satvikmpatil/simplebank/db/sqlc"
	"github.com/satvikmpatil/simplebank/pb"
	"github.com/satvikmpatil/simplebank/util"
	mockwk "github.com/satvikmpatil/simplebank/worker/mock"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestVerifyEmailAPI(t *testing.T) {
	user, _ := randomUser(t)
	emailID := util.RandomInt(1, 1000)
	secretCode := util.RandomString(32)

	testCases := []struct {
		name          string
		req           *pb.VerifyEmailRequest
		buildStubs    func(store *mockdb.MockStore)
		checkResponse func(t *testing.T, res *pb.VerifyEmailResponse, err error)
	}{
		{
			name: "OK",
			req:  &pb.VerifyEmailRequest{EmailId: emailID, SecretCode: secretCode},
			buildStubs: func(store *mockdb.MockStore) {
				store.EXPECT().
					VerifyEmailTx(gomock.Any(), db.VerifyEmailTxParams{EmailId: emailID, SecretCode: secretCode}).
					Times(1).
					Return(db.VerifyEmailTxResult{User: user}, nil)
			},
			checkResponse: func(t *testing.T, res *pb.VerifyEmailResponse, err error) {
				require.NoError(t, err)
				require.True(t, res.GetIsVerified())
			},
		},
		{
			name: "InvalidUsedOrExpired",
			req:  &pb.VerifyEmailRequest{EmailId: emailID, SecretCode: secretCode},
			buildStubs: func(store *mockdb.MockStore) {
				store.EXPECT().
					VerifyEmailTx(gomock.Any(), gomock.Any()).
					Times(1).
					Return(db.VerifyEmailTxResult{}, db.ErrRecordNotFound)
			},
			checkResponse: func(t *testing.T, res *pb.VerifyEmailResponse, err error) {
				require.Error(t, err)
				require.Nil(t, res)
				require.Equal(t, codes.InvalidArgument, status.Code(err))
			},
		},
		{
			name: "InternalError",
			req:  &pb.VerifyEmailRequest{EmailId: emailID, SecretCode: secretCode},
			buildStubs: func(store *mockdb.MockStore) {
				store.EXPECT().
					VerifyEmailTx(gomock.Any(), gomock.Any()).
					Times(1).
					Return(db.VerifyEmailTxResult{}, sql.ErrConnDone)
			},
			checkResponse: func(t *testing.T, res *pb.VerifyEmailResponse, err error) {
				require.Error(t, err)
				require.Nil(t, res)
				require.Equal(t, codes.Internal, status.Code(err))
			},
		},
		{
			name: "InvalidEmailID",
			req:  &pb.VerifyEmailRequest{EmailId: 0, SecretCode: secretCode},
			buildStubs: func(store *mockdb.MockStore) {
				store.EXPECT().VerifyEmailTx(gomock.Any(), gomock.Any()).Times(0)
			},
			checkResponse: func(t *testing.T, res *pb.VerifyEmailResponse, err error) {
				require.Error(t, err)
				require.Nil(t, res)
				require.Equal(t, codes.InvalidArgument, status.Code(err))
			},
		},
		{
			name: "ShortSecretCode",
			req:  &pb.VerifyEmailRequest{EmailId: emailID, SecretCode: "short"},
			buildStubs: func(store *mockdb.MockStore) {
				store.EXPECT().VerifyEmailTx(gomock.Any(), gomock.Any()).Times(0)
			},
			checkResponse: func(t *testing.T, res *pb.VerifyEmailResponse, err error) {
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
			res, err := server.VerifyEmail(context.Background(), tc.req)
			tc.checkResponse(t, res, err)
		})
	}
}
