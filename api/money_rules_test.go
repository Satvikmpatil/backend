package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/golang/mock/gomock"
	"github.com/jackc/pgx/v5/pgconn"
	mockdb "github.com/satvikmpatil/simplebank/db/mock"
	db "github.com/satvikmpatil/simplebank/db/sqlc"
	"github.com/satvikmpatil/simplebank/token"
	"github.com/satvikmpatil/simplebank/util"
	"github.com/stretchr/testify/require"
)

// Tests for the rules that protect money: who may set balances, delete accounts,
// and transfer, and how refresh tokens are checked.

func authAs(t *testing.T, request *http.Request, maker token.Maker, username, role string) {
	tokenStr, _, err := maker.CreateToken(username, role, time.Minute)
	require.NoError(t, err)
	request.Header.Set(authorizationHeaderKey, fmt.Sprintf("%s %s", authorizationTypeBearer, tokenStr))
}

func serve(t *testing.T, store *mockdb.MockStore, method, url string, body any, auth func(*http.Request, token.Maker)) *httptest.ResponseRecorder {
	server := newTestServer(t, store)
	var reader *bytes.Reader
	if body != nil {
		data, err := json.Marshal(body)
		require.NoError(t, err)
		reader = bytes.NewReader(data)
	} else {
		reader = bytes.NewReader(nil)
	}
	request, err := http.NewRequest(method, url, reader)
	require.NoError(t, err)
	if auth != nil {
		auth(request, server.tokenMaker)
	}
	recorder := httptest.NewRecorder()
	server.router.ServeHTTP(recorder, request)
	return recorder
}

func TestUpdateAccountAPI(t *testing.T) {
	user, _ := randomUser(t)
	account := randomAccount(user.Username)
	url := fmt.Sprintf("/accounts/%d", account.ID)

	t.Run("DepositorCannotSetOwnBalance", func(t *testing.T) {
		store := mockdb.NewMockStore(gomock.NewController(t))
		store.EXPECT().UpdateAccount(gomock.Any(), gomock.Any()).Times(0)
		rec := serve(t, store, http.MethodPut, url, jsonBody{"balance": 1_000_000}, func(r *http.Request, m token.Maker) {
			authAs(t, r, m, user.Username, util.DepositorRole)
		})
		require.Equal(t, http.StatusForbidden, rec.Code)
	})

	t.Run("BankerCanSetBalance", func(t *testing.T) {
		store := mockdb.NewMockStore(gomock.NewController(t))
		updated := account
		updated.Balance = 500
		store.EXPECT().
			UpdateAccount(gomock.Any(), gomock.Eq(db.UpdateAccountParams{ID: account.ID, Balance: 500})).
			Times(1).Return(updated, nil)
		rec := serve(t, store, http.MethodPut, url, jsonBody{"balance": 500}, func(r *http.Request, m token.Maker) {
			authAs(t, r, m, "the_banker", util.BankerRole)
		})
		require.Equal(t, http.StatusOK, rec.Code)
	})

	t.Run("BankerCanSetZero", func(t *testing.T) {
		store := mockdb.NewMockStore(gomock.NewController(t))
		store.EXPECT().
			UpdateAccount(gomock.Any(), gomock.Eq(db.UpdateAccountParams{ID: account.ID, Balance: 0})).
			Times(1).Return(account, nil)
		rec := serve(t, store, http.MethodPut, url, jsonBody{"balance": 0}, func(r *http.Request, m token.Maker) {
			authAs(t, r, m, "the_banker", util.BankerRole)
		})
		require.Equal(t, http.StatusOK, rec.Code)
	})

	t.Run("NegativeBalanceRejected", func(t *testing.T) {
		store := mockdb.NewMockStore(gomock.NewController(t))
		store.EXPECT().UpdateAccount(gomock.Any(), gomock.Any()).Times(0)
		rec := serve(t, store, http.MethodPut, url, jsonBody{"balance": -5}, func(r *http.Request, m token.Maker) {
			authAs(t, r, m, "the_banker", util.BankerRole)
		})
		require.Equal(t, http.StatusBadRequest, rec.Code)
	})
}

func TestDeleteAccountAPI(t *testing.T) {
	owner, _ := randomUser(t)
	empty := randomAccount(owner.Username)
	empty.Balance = 0
	funded := randomAccount(owner.Username)
	funded.Balance = 100

	asOwner := func(r *http.Request, m token.Maker) { authAs(t, r, m, owner.Username, util.DepositorRole) }

	testCases := []struct {
		name       string
		account    db.Account
		auth       func(*http.Request, token.Maker)
		buildStubs func(store *mockdb.MockStore, account db.Account)
		wantCode   int
	}{
		{
			name:    "OwnerDeletesEmptyAccount",
			account: empty,
			auth:    asOwner,
			buildStubs: func(store *mockdb.MockStore, a db.Account) {
				store.EXPECT().GetAccount(gomock.Any(), a.ID).Return(a, nil)
				store.EXPECT().DeleteAccount(gomock.Any(), a.ID).Return(nil)
			},
			wantCode: http.StatusOK,
		},
		{
			name:    "OtherUserForbidden",
			account: empty,
			auth:    func(r *http.Request, m token.Maker) { authAs(t, r, m, "someone_else", util.DepositorRole) },
			buildStubs: func(store *mockdb.MockStore, a db.Account) {
				store.EXPECT().GetAccount(gomock.Any(), a.ID).Return(a, nil)
				store.EXPECT().DeleteAccount(gomock.Any(), gomock.Any()).Times(0)
			},
			wantCode: http.StatusForbidden,
		},
		{
			name:    "BankerMayDelete",
			account: empty,
			auth:    func(r *http.Request, m token.Maker) { authAs(t, r, m, "the_banker", util.BankerRole) },
			buildStubs: func(store *mockdb.MockStore, a db.Account) {
				store.EXPECT().GetAccount(gomock.Any(), a.ID).Return(a, nil)
				store.EXPECT().DeleteAccount(gomock.Any(), a.ID).Return(nil)
			},
			wantCode: http.StatusOK,
		},
		{
			name:    "NonZeroBalance",
			account: funded,
			auth:    asOwner,
			buildStubs: func(store *mockdb.MockStore, a db.Account) {
				store.EXPECT().GetAccount(gomock.Any(), a.ID).Return(a, nil)
				store.EXPECT().DeleteAccount(gomock.Any(), gomock.Any()).Times(0)
			},
			wantCode: http.StatusConflict,
		},
		{
			name:    "HasHistory",
			account: empty,
			auth:    asOwner,
			buildStubs: func(store *mockdb.MockStore, a db.Account) {
				store.EXPECT().GetAccount(gomock.Any(), a.ID).Return(a, nil)
				store.EXPECT().DeleteAccount(gomock.Any(), a.ID).
					Return(&pgconn.PgError{Code: db.ForeignKeyViolation})
			},
			wantCode: http.StatusConflict,
		},
		{
			name:    "NotFound",
			account: empty,
			auth:    asOwner,
			buildStubs: func(store *mockdb.MockStore, a db.Account) {
				store.EXPECT().GetAccount(gomock.Any(), a.ID).Return(db.Account{}, db.ErrRecordNotFound)
				store.EXPECT().DeleteAccount(gomock.Any(), gomock.Any()).Times(0)
			},
			wantCode: http.StatusNotFound,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			store := mockdb.NewMockStore(gomock.NewController(t))
			tc.buildStubs(store, tc.account)
			rec := serve(t, store, http.MethodDelete, fmt.Sprintf("/accounts/%d", tc.account.ID), nil, tc.auth)
			require.Equal(t, tc.wantCode, rec.Code)
		})
	}
}

func TestCreateTransferAPI(t *testing.T) {
	user1, _ := randomUser(t)
	user2, _ := randomUser(t)
	from := randomAccount(user1.Username)
	to := randomAccount(user2.Username)
	from.Currency, to.Currency = util.USD, util.USD
	asUser1 := func(r *http.Request, m token.Maker) { authAs(t, r, m, user1.Username, util.DepositorRole) }

	body := func(fromID, toID int64) jsonBody {
		return jsonBody{"from_account_id": fromID, "to_account_id": toID, "amount": 10, "currency": util.USD}
	}

	t.Run("OK", func(t *testing.T) {
		store := mockdb.NewMockStore(gomock.NewController(t))
		store.EXPECT().GetAccount(gomock.Any(), from.ID).Return(from, nil)
		store.EXPECT().GetAccount(gomock.Any(), to.ID).Return(to, nil)
		store.EXPECT().TransferTx(gomock.Any(), db.TransferTxParams{FromAccountID: from.ID, ToAccountID: to.ID, Amount: 10}).
			Return(db.TransferTxResult{}, nil)
		rec := serve(t, store, http.MethodPost, "/transfers", body(from.ID, to.ID), asUser1)
		require.Equal(t, http.StatusOK, rec.Code)
	})

	t.Run("InsufficientFunds", func(t *testing.T) {
		store := mockdb.NewMockStore(gomock.NewController(t))
		store.EXPECT().GetAccount(gomock.Any(), from.ID).Return(from, nil)
		store.EXPECT().GetAccount(gomock.Any(), to.ID).Return(to, nil)
		store.EXPECT().TransferTx(gomock.Any(), gomock.Any()).Return(db.TransferTxResult{}, db.ErrInsufficientFunds)
		rec := serve(t, store, http.MethodPost, "/transfers", body(from.ID, to.ID), asUser1)
		require.Equal(t, http.StatusUnprocessableEntity, rec.Code)
	})

	t.Run("SameAccount", func(t *testing.T) {
		store := mockdb.NewMockStore(gomock.NewController(t))
		store.EXPECT().TransferTx(gomock.Any(), gomock.Any()).Times(0)
		store.EXPECT().GetAccount(gomock.Any(), gomock.Any()).Times(0)
		rec := serve(t, store, http.MethodPost, "/transfers", body(from.ID, from.ID), asUser1)
		require.Equal(t, http.StatusBadRequest, rec.Code)
	})

	t.Run("NotOwnerOfFromAccount", func(t *testing.T) {
		store := mockdb.NewMockStore(gomock.NewController(t))
		store.EXPECT().GetAccount(gomock.Any(), to.ID).Return(to, nil)
		store.EXPECT().TransferTx(gomock.Any(), gomock.Any()).Times(0)
		// user1 tries to send money out of user2's account
		rec := serve(t, store, http.MethodPost, "/transfers", body(to.ID, from.ID), asUser1)
		require.Equal(t, http.StatusForbidden, rec.Code)
	})
}

func TestRenewAccessTokenAPI(t *testing.T) {
	user, _ := randomUser(t)

	t.Run("MismatchedRefreshToken", func(t *testing.T) {
		store := mockdb.NewMockStore(gomock.NewController(t))
		server := newTestServer(t, store)
		refreshToken, payload, err := server.tokenMaker.CreateToken(user.Username, util.DepositorRole, time.Hour)
		require.NoError(t, err)

		store.EXPECT().GetSession(gomock.Any(), payload.ID).Return(db.Session{
			ID:           payload.ID,
			Username:     user.Username,
			RefreshToken: "a-different-token",
			ExpiresAt:    payload.ExpiredAt,
		}, nil)

		data, _ := json.Marshal(jsonBody{"refresh_token": refreshToken})
		request, _ := http.NewRequest(http.MethodPost, "/tokens/renew_access", bytes.NewReader(data))
		rec := httptest.NewRecorder()
		server.router.ServeHTTP(rec, request)
		require.Equal(t, http.StatusUnauthorized, rec.Code)
	})

	t.Run("InvalidToken", func(t *testing.T) {
		store := mockdb.NewMockStore(gomock.NewController(t))
		store.EXPECT().GetSession(gomock.Any(), gomock.Any()).Times(0)
		rec := serve(t, store, http.MethodPost, "/tokens/renew_access", jsonBody{"refresh_token": "garbage"}, nil)
		require.Equal(t, http.StatusUnauthorized, rec.Code)
	})

	t.Run("MissingToken", func(t *testing.T) {
		store := mockdb.NewMockStore(gomock.NewController(t))
		rec := serve(t, store, http.MethodPost, "/tokens/renew_access", jsonBody{}, nil)
		require.Equal(t, http.StatusBadRequest, rec.Code)
	})
}

type jsonBody map[string]any
