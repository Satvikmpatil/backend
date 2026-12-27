package db

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/satvikmpatil/simplebank/util"
	"github.com/stretchr/testify/require"
)

func randomVerifyEmail(t *testing.T, user User) VerifyEmail {
	verifyEmail, err := testQueries.CreateVerifyEmail(context.Background(), CreateVerifyEmailParams{
		Username:   user.Username,
		Email:      user.Email,
		SecretCode: util.RandomString(32),
	})
	require.NoError(t, err)
	return verifyEmail
}

func TestVerifyEmailTx(t *testing.T) {
	user := createRandomUser(t)
	require.False(t, user.IsEmailVerified)
	verifyEmail := randomVerifyEmail(t, user)

	result, err := testStore.VerifyEmailTx(context.Background(), VerifyEmailTxParams{
		EmailId:    verifyEmail.ID,
		SecretCode: verifyEmail.SecretCode,
	})
	require.NoError(t, err)
	require.True(t, result.User.IsEmailVerified)
	require.True(t, result.VerifyEmail.IsUsed)

	// the code is single-use
	_, err = testStore.VerifyEmailTx(context.Background(), VerifyEmailTxParams{
		EmailId:    verifyEmail.ID,
		SecretCode: verifyEmail.SecretCode,
	})
	require.ErrorIs(t, err, ErrRecordNotFound)
}

func TestVerifyEmailTxWrongCode(t *testing.T) {
	user := createRandomUser(t)
	verifyEmail := randomVerifyEmail(t, user)

	_, err := testStore.VerifyEmailTx(context.Background(), VerifyEmailTxParams{
		EmailId:    verifyEmail.ID,
		SecretCode: util.RandomString(32),
	})
	require.ErrorIs(t, err, ErrRecordNotFound)
}

// A code sent to the old address must not verify a new address.
func TestVerifyEmailTxEmailChangedSinceCodeSent(t *testing.T) {
	user := createRandomUser(t)
	verifyEmail := randomVerifyEmail(t, user)

	_, err := testQueries.UpdateUser(context.Background(), UpdateUserParams{
		Username: user.Username,
		Email:    pgtype.Text{String: util.RandomEmail(), Valid: true},
	})
	require.NoError(t, err)

	_, err = testStore.VerifyEmailTx(context.Background(), VerifyEmailTxParams{
		EmailId:    verifyEmail.ID,
		SecretCode: verifyEmail.SecretCode,
	})
	require.ErrorIs(t, err, ErrRecordNotFound)

	current, err := testQueries.GetUser(context.Background(), user.Username)
	require.NoError(t, err)
	require.False(t, current.IsEmailVerified)

	// the failed attempt was rolled back, so the old code was not consumed
	// (it still cannot verify anything, because the address no longer matches)
}

func TestUpdateUserEmailResetsVerification(t *testing.T) {
	user := createRandomUser(t)
	verifyEmail := randomVerifyEmail(t, user)
	_, err := testStore.VerifyEmailTx(context.Background(), VerifyEmailTxParams{
		EmailId:    verifyEmail.ID,
		SecretCode: verifyEmail.SecretCode,
	})
	require.NoError(t, err)

	// same email again: stays verified
	same, err := testQueries.UpdateUser(context.Background(), UpdateUserParams{
		Username: user.Username,
		Email:    pgtype.Text{String: user.Email, Valid: true},
	})
	require.NoError(t, err)
	require.True(t, same.IsEmailVerified)

	// unrelated change: stays verified
	renamed, err := testQueries.UpdateUser(context.Background(), UpdateUserParams{
		Username: user.Username,
		FullName: pgtype.Text{String: util.RandomOwner(), Valid: true},
	})
	require.NoError(t, err)
	require.True(t, renamed.IsEmailVerified)

	// new email: no longer verified
	changed, err := testQueries.UpdateUser(context.Background(), UpdateUserParams{
		Username: user.Username,
		Email:    pgtype.Text{String: util.RandomEmail(), Valid: true},
	})
	require.NoError(t, err)
	require.False(t, changed.IsEmailVerified)
}
