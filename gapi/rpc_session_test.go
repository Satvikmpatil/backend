package gapi

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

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

// sessionFor issues a refresh token with the server's key and the session row
// the database would hold for it.
func sessionFor(t *testing.T, server *Server, user db.User) (string, db.Session) {
	refreshToken, payload, err := server.tokenMaker.CreateToken(user.Username, user.Role, time.Hour)
	require.NoError(t, err)
	return refreshToken, db.Session{
		ID:           payload.ID,
		Username:     user.Username,
		RefreshToken: refreshToken,
		ExpiresAt:    payload.ExpiredAt,
	}
}

func TestRenewAccessTokenAPI(t *testing.T) {
	user, _ := randomUser(t)

	testCases := []struct {
		name       string
		modify     func(session *db.Session, refreshToken *string)
		buildStubs func(store *mockdb.MockStore, session db.Session)
		wantCode   codes.Code
	}{
		{
			name: "OK",
			buildStubs: func(store *mockdb.MockStore, session db.Session) {
				store.EXPECT().GetSession(gomock.Any(), session.ID).Return(session, nil)
				store.EXPECT().GetUser(gomock.Any(), user.Username).Return(user, nil)
			},
			wantCode: codes.OK,
		},
		{
			name:   "BlockedSession",
			modify: func(s *db.Session, _ *string) { s.IsBlocked = true },
			buildStubs: func(store *mockdb.MockStore, session db.Session) {
				store.EXPECT().GetSession(gomock.Any(), session.ID).Return(session, nil)
				store.EXPECT().GetUser(gomock.Any(), gomock.Any()).Times(0)
			},
			wantCode: codes.Unauthenticated,
		},
		{
			name:   "TokenDoesNotMatchSession",
			modify: func(s *db.Session, _ *string) { s.RefreshToken = "another-token" },
			buildStubs: func(store *mockdb.MockStore, session db.Session) {
				store.EXPECT().GetSession(gomock.Any(), session.ID).Return(session, nil)
			},
			wantCode: codes.Unauthenticated,
		},
		{
			name:   "ExpiredSession",
			modify: func(s *db.Session, _ *string) { s.ExpiresAt = time.Now().Add(-time.Minute) },
			buildStubs: func(store *mockdb.MockStore, session db.Session) {
				store.EXPECT().GetSession(gomock.Any(), session.ID).Return(session, nil)
			},
			wantCode: codes.Unauthenticated,
		},
		{
			name: "SessionNotFound",
			buildStubs: func(store *mockdb.MockStore, session db.Session) {
				store.EXPECT().GetSession(gomock.Any(), session.ID).Return(db.Session{}, db.ErrRecordNotFound)
			},
			wantCode: codes.Unauthenticated,
		},
		{
			name: "SessionDBError",
			buildStubs: func(store *mockdb.MockStore, session db.Session) {
				store.EXPECT().GetSession(gomock.Any(), session.ID).Return(db.Session{}, sql.ErrConnDone)
			},
			wantCode: codes.Internal,
		},
		{
			name: "UserDeleted",
			buildStubs: func(store *mockdb.MockStore, session db.Session) {
				store.EXPECT().GetSession(gomock.Any(), session.ID).Return(session, nil)
				store.EXPECT().GetUser(gomock.Any(), user.Username).Return(db.User{}, db.ErrRecordNotFound)
			},
			wantCode: codes.Unauthenticated,
		},
		{
			name:   "GarbageToken",
			modify: func(_ *db.Session, token *string) { *token = "garbage" },
			buildStubs: func(store *mockdb.MockStore, _ db.Session) {
				store.EXPECT().GetSession(gomock.Any(), gomock.Any()).Times(0)
			},
			wantCode: codes.Unauthenticated,
		},
		{
			name:   "EmptyToken",
			modify: func(_ *db.Session, token *string) { *token = "" },
			buildStubs: func(store *mockdb.MockStore, _ db.Session) {
				store.EXPECT().GetSession(gomock.Any(), gomock.Any()).Times(0)
			},
			wantCode: codes.InvalidArgument,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			store := mockdb.NewMockStore(ctrl)
			server := newTestServer(t, store, nil)
			refreshToken, session := sessionFor(t, server, user)
			if tc.modify != nil {
				tc.modify(&session, &refreshToken)
			}
			tc.buildStubs(store, session)

			res, err := server.RenewAccessToken(context.Background(), &pb.RenewAccessTokenRequest{RefreshToken: refreshToken})
			require.Equal(t, tc.wantCode, status.Code(err), "error: %v", err)
			if tc.wantCode != codes.OK {
				return
			}
			payload, err := server.tokenMaker.VerifyToken(res.GetAccessToken())
			require.NoError(t, err)
			require.Equal(t, user.Username, payload.Username)
			require.Equal(t, user.Role, payload.Role)
		})
	}
}

func TestRenewAccessTokenUsesCurrentRole(t *testing.T) {
	user, _ := randomUser(t) // logged in as depositor
	ctrl := gomock.NewController(t)
	store := mockdb.NewMockStore(ctrl)
	server := newTestServer(t, store, nil)
	refreshToken, session := sessionFor(t, server, user)

	promoted := user
	promoted.Role = util.BankerRole // role changed after login
	store.EXPECT().GetSession(gomock.Any(), session.ID).Return(session, nil)
	store.EXPECT().GetUser(gomock.Any(), user.Username).Return(promoted, nil)

	res, err := server.RenewAccessToken(context.Background(), &pb.RenewAccessTokenRequest{RefreshToken: refreshToken})
	require.NoError(t, err)
	payload, err := server.tokenMaker.VerifyToken(res.GetAccessToken())
	require.NoError(t, err)
	require.Equal(t, util.BankerRole, payload.Role)
}

func TestLogoutUserAPI(t *testing.T) {
	user, _ := randomUser(t)

	t.Run("BlocksSession", func(t *testing.T) {
		store := mockdb.NewMockStore(gomock.NewController(t))
		server := newTestServer(t, store, nil)
		refreshToken, session := sessionFor(t, server, user)
		store.EXPECT().GetSession(gomock.Any(), session.ID).Return(session, nil)
		store.EXPECT().BlockSession(gomock.Any(), session.ID).Return(nil)

		_, err := server.LogoutUser(context.Background(), &pb.LogoutUserRequest{RefreshToken: refreshToken})
		require.NoError(t, err)
	})

	t.Run("AlreadyLoggedOutIsFine", func(t *testing.T) {
		store := mockdb.NewMockStore(gomock.NewController(t))
		server := newTestServer(t, store, nil)
		refreshToken, session := sessionFor(t, server, user)
		session.IsBlocked = true
		store.EXPECT().GetSession(gomock.Any(), session.ID).Return(session, nil)
		store.EXPECT().BlockSession(gomock.Any(), gomock.Any()).Times(0)

		_, err := server.LogoutUser(context.Background(), &pb.LogoutUserRequest{RefreshToken: refreshToken})
		require.NoError(t, err)
	})

	t.Run("WrongTokenForSession", func(t *testing.T) {
		store := mockdb.NewMockStore(gomock.NewController(t))
		server := newTestServer(t, store, nil)
		refreshToken, session := sessionFor(t, server, user)
		session.RefreshToken = "someone-elses"
		store.EXPECT().GetSession(gomock.Any(), session.ID).Return(session, nil)
		store.EXPECT().BlockSession(gomock.Any(), gomock.Any()).Times(0)

		_, err := server.LogoutUser(context.Background(), &pb.LogoutUserRequest{RefreshToken: refreshToken})
		require.Equal(t, codes.Unauthenticated, status.Code(err))
	})

	t.Run("DBError", func(t *testing.T) {
		store := mockdb.NewMockStore(gomock.NewController(t))
		server := newTestServer(t, store, nil)
		refreshToken, session := sessionFor(t, server, user)
		store.EXPECT().GetSession(gomock.Any(), session.ID).Return(session, nil)
		store.EXPECT().BlockSession(gomock.Any(), session.ID).Return(sql.ErrConnDone)

		_, err := server.LogoutUser(context.Background(), &pb.LogoutUserRequest{RefreshToken: refreshToken})
		require.Equal(t, codes.Internal, status.Code(err))
		require.NotContains(t, err.Error(), "conn", "database details must not reach the client")
	})
}

func TestLoginRateLimit(t *testing.T) {
	user, password := randomUser(t)
	store := mockdb.NewMockStore(gomock.NewController(t))
	server := newTestServer(t, store, nil)
	ctx := context.Background()

	store.EXPECT().GetUser(gomock.Any(), user.Username).Return(user, nil).Times(maxFailedLogins)
	for i := 0; i < maxFailedLogins; i++ {
		_, err := server.LoginUser(ctx, &pb.LoginUserRequest{Username: user.Username, Password: "wrong-password"})
		require.Equal(t, codes.Unauthenticated, status.Code(err))
	}

	// now locked: even the right password is refused, without touching the database
	_, err := server.LoginUser(ctx, &pb.LoginUserRequest{Username: user.Username, Password: password})
	require.Equal(t, codes.ResourceExhausted, status.Code(err))

	// other usernames are not affected
	other, otherPassword := randomUser(t)
	store.EXPECT().GetUser(gomock.Any(), other.Username).Return(other, nil)
	store.EXPECT().CreateSession(gomock.Any(), gomock.Any()).Return(db.Session{}, nil)
	_, err = server.LoginUser(ctx, &pb.LoginUserRequest{Username: other.Username, Password: otherPassword})
	require.NoError(t, err)
}

func TestLoginSuccessResetsFailures(t *testing.T) {
	user, password := randomUser(t)
	store := mockdb.NewMockStore(gomock.NewController(t))
	server := newTestServer(t, store, nil)
	ctx := context.Background()
	store.EXPECT().GetUser(gomock.Any(), user.Username).Return(user, nil).AnyTimes()
	store.EXPECT().CreateSession(gomock.Any(), gomock.Any()).Return(db.Session{}, nil).AnyTimes()

	for round := 0; round < 3; round++ {
		for i := 0; i < maxFailedLogins-1; i++ {
			_, err := server.LoginUser(ctx, &pb.LoginUserRequest{Username: user.Username, Password: "wrong-password"})
			require.Equal(t, codes.Unauthenticated, status.Code(err))
		}
		_, err := server.LoginUser(ctx, &pb.LoginUserRequest{Username: user.Username, Password: password})
		require.NoError(t, err, "round %d", round)
	}
}

func TestResendVerifyEmailAPI(t *testing.T) {
	user, _ := randomUser(t)

	t.Run("SendsAndIsLimited", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		store := mockdb.NewMockStore(ctrl)
		distributor := mockwk.NewMockTaskDistributor(ctrl)
		server := newTestServer(t, store, distributor)
		ctx := newContextWithBearerToken(t, server.tokenMaker, user.Username, user.Role, time.Minute)

		store.EXPECT().GetUser(gomock.Any(), user.Username).Return(user, nil).Times(resendVerifyEmailLimit + 1)
		distributor.EXPECT().DistributeTaskSendVerifyEmail(gomock.Any(), gomock.Any(), gomock.Any()).
			Times(resendVerifyEmailLimit).Return(nil)

		for i := 0; i < resendVerifyEmailLimit; i++ {
			res, err := server.ResendVerifyEmail(ctx, &pb.ResendVerifyEmailRequest{})
			require.NoError(t, err)
			require.True(t, res.GetIsSent())
		}
		_, err := server.ResendVerifyEmail(ctx, &pb.ResendVerifyEmailRequest{})
		require.Equal(t, codes.ResourceExhausted, status.Code(err))
	})

	t.Run("AlreadyVerified", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		store := mockdb.NewMockStore(ctrl)
		distributor := mockwk.NewMockTaskDistributor(ctrl)
		server := newTestServer(t, store, distributor)
		ctx := newContextWithBearerToken(t, server.tokenMaker, user.Username, user.Role, time.Minute)

		verified := user
		verified.IsEmailVerified = true
		store.EXPECT().GetUser(gomock.Any(), user.Username).Return(verified, nil)
		distributor.EXPECT().DistributeTaskSendVerifyEmail(gomock.Any(), gomock.Any(), gomock.Any()).Times(0)

		_, err := server.ResendVerifyEmail(ctx, &pb.ResendVerifyEmailRequest{})
		require.Equal(t, codes.FailedPrecondition, status.Code(err))
	})

	t.Run("NoToken", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		store := mockdb.NewMockStore(ctrl)
		server := newTestServer(t, store, mockwk.NewMockTaskDistributor(ctrl))
		_, err := server.ResendVerifyEmail(context.Background(), &pb.ResendVerifyEmailRequest{})
		require.Equal(t, codes.Unauthenticated, status.Code(err))
	})

	t.Run("QueueError", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		store := mockdb.NewMockStore(ctrl)
		distributor := mockwk.NewMockTaskDistributor(ctrl)
		server := newTestServer(t, store, distributor)
		ctx := newContextWithBearerToken(t, server.tokenMaker, user.Username, user.Role, time.Minute)

		store.EXPECT().GetUser(gomock.Any(), user.Username).Return(user, nil)
		distributor.EXPECT().DistributeTaskSendVerifyEmail(gomock.Any(), gomock.Any(), gomock.Any()).
			Return(errors.New("redis down"))
		_, err := server.ResendVerifyEmail(ctx, &pb.ResendVerifyEmailRequest{})
		require.Equal(t, codes.Internal, status.Code(err))
	})
}

func TestVerifyEmailPage(t *testing.T) {
	secret := util.RandomString(32)

	t.Run("GetOnlyShowsConfirmButton", func(t *testing.T) {
		store := mockdb.NewMockStore(gomock.NewController(t))
		store.EXPECT().VerifyEmailTx(gomock.Any(), gomock.Any()).Times(0) // GET must not use the code
		server := newTestServer(t, store, nil)

		rec := httptest.NewRecorder()
		server.VerifyEmailPage().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/verify_email?email_id=7&secret_code="+secret, nil))
		require.Equal(t, http.StatusOK, rec.Code)
		require.Contains(t, rec.Body.String(), `method="post"`)
		require.Contains(t, rec.Body.String(), secret)
		require.Equal(t, "no-referrer", rec.Header().Get("Referrer-Policy"))
	})

	t.Run("GetEscapesInput", func(t *testing.T) {
		store := mockdb.NewMockStore(gomock.NewController(t))
		server := newTestServer(t, store, nil)
		rec := httptest.NewRecorder()
		evil := url.QueryEscape(`"><script>alert(1)</script>`)
		server.VerifyEmailPage().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/verify_email?email_id=1&secret_code="+evil, nil))
		require.NotContains(t, rec.Body.String(), "<script>alert(1)</script>")
	})

	post := func(server *Server, form url.Values) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/verify_email", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		server.VerifyEmailPage().ServeHTTP(rec, req)
		return rec
	}

	t.Run("PostVerifies", func(t *testing.T) {
		store := mockdb.NewMockStore(gomock.NewController(t))
		store.EXPECT().
			VerifyEmailTx(gomock.Any(), db.VerifyEmailTxParams{EmailId: 7, SecretCode: secret}).
			Return(db.VerifyEmailTxResult{}, nil)
		server := newTestServer(t, store, nil)
		rec := post(server, url.Values{"email_id": {"7"}, "secret_code": {secret}})
		require.Equal(t, http.StatusOK, rec.Code)
		require.Contains(t, rec.Body.String(), "verified")
	})

	t.Run("PostUsedOrExpired", func(t *testing.T) {
		store := mockdb.NewMockStore(gomock.NewController(t))
		store.EXPECT().VerifyEmailTx(gomock.Any(), gomock.Any()).Return(db.VerifyEmailTxResult{}, db.ErrRecordNotFound)
		server := newTestServer(t, store, nil)
		rec := post(server, url.Values{"email_id": {"7"}, "secret_code": {secret}})
		require.Equal(t, http.StatusBadRequest, rec.Code)
		require.Contains(t, rec.Body.String(), "expired")
	})

	t.Run("PostBadID", func(t *testing.T) {
		store := mockdb.NewMockStore(gomock.NewController(t))
		store.EXPECT().VerifyEmailTx(gomock.Any(), gomock.Any()).Times(0)
		server := newTestServer(t, store, nil)
		rec := post(server, url.Values{"email_id": {"abc"}, "secret_code": {secret}})
		require.Equal(t, http.StatusBadRequest, rec.Code)
	})

	t.Run("OtherMethod", func(t *testing.T) {
		server := newTestServer(t, mockdb.NewMockStore(gomock.NewController(t)), nil)
		rec := httptest.NewRecorder()
		server.VerifyEmailPage().ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/verify_email", nil))
		require.Equal(t, http.StatusMethodNotAllowed, rec.Code)
	})
}
