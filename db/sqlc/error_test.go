package db

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/satvikmpatil/simplebank/util"
	"github.com/stretchr/testify/require"
)

func TestErrorCodeUniqueViolationOnUsername(t *testing.T) {
	user := createRandomUser(t)

	_, err := testQueries.CreateUser(context.Background(), CreateUserParams{
		Username:       user.Username,
		HashedPassword: user.HashedPassword,
		FullName:       user.FullName,
		Email:          util.RandomEmail(),
	})
	require.Error(t, err)
	require.Equal(t, UniqueViolation, ErrorCode(err))
}

func TestErrorCodeUniqueViolationOnEmail(t *testing.T) {
	user := createRandomUser(t)

	_, err := testQueries.CreateUser(context.Background(), CreateUserParams{
		Username:       util.RandomOwner(),
		HashedPassword: user.HashedPassword,
		FullName:       user.FullName,
		Email:          user.Email,
	})
	require.Error(t, err)
	require.Equal(t, UniqueViolation, ErrorCode(err))
}

func TestErrorCodeForeignKeyViolation(t *testing.T) {
	_, err := testQueries.CreateAccount(context.Background(), CreateAccountParams{
		Owner:    util.RandomOwner(), // no such user
		Balance:  0,
		Currency: util.RandomCurrency(),
	})
	require.Error(t, err)
	require.Equal(t, ForeignKeyViolation, ErrorCode(err))
}

func TestErrRecordNotFound(t *testing.T) {
	_, err := testQueries.GetUser(context.Background(), util.RandomOwner())
	require.ErrorIs(t, err, ErrRecordNotFound)
	require.Empty(t, ErrorCode(err), "no rows is not a Postgres error")
}

func TestErrorCodeNonPostgresError(t *testing.T) {
	require.Empty(t, ErrorCode(nil))
	require.Empty(t, ErrorCode(errors.New("boom")))
}

// The Postgres code must survive the transaction wrapper, otherwise handlers
// cannot tell a duplicate user from a real failure.
func TestErrorCodeThroughTransaction(t *testing.T) {
	user := createRandomUser(t)

	_, err := testStore.CreateUserTx(context.Background(), CreateUserTxParams{
		CreateUserParams: CreateUserParams{
			Username:       user.Username,
			HashedPassword: user.HashedPassword,
			FullName:       user.FullName,
			Email:          util.RandomEmail(),
		},
		AfterCreate: func(User) error { return nil },
	})
	require.Error(t, err)
	require.Equal(t, UniqueViolation, ErrorCode(err))

	wrapped := fmt.Errorf("outer: %w", err)
	require.Equal(t, UniqueViolation, ErrorCode(wrapped))
}

// A failing AfterCreate (for example Redis is down) rolls the insert back and
// the caller still gets the original error.
func TestCreateUserTxRollbackKeepsOriginalError(t *testing.T) {
	errRedisDown := errors.New("redis down")
	username := util.RandomOwner()

	_, err := testStore.CreateUserTx(context.Background(), CreateUserTxParams{
		CreateUserParams: CreateUserParams{
			Username:       username,
			HashedPassword: "hashed",
			FullName:       util.RandomOwner(),
			Email:          util.RandomEmail(),
		},
		AfterCreate: func(User) error { return errRedisDown },
	})
	require.ErrorIs(t, err, errRedisDown)

	_, err = testQueries.GetUser(context.Background(), username)
	require.ErrorIs(t, err, ErrRecordNotFound, "the insert must have been rolled back")
}
