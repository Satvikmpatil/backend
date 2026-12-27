package db

import (
	"context"
)

type VerifyEmailTxParams struct {
	EmailId    int64
	SecretCode string
}

type VerifyEmailTxResult struct {
	User        User
	VerifyEmail VerifyEmail
}

// VerifyEmailTx marks the verify-email record as used and the user as verified, atomically.
// It fails with ErrRecordNotFound if the id/code is wrong, already used, or expired.
func (store *SQLStore) VerifyEmailTx(ctx context.Context, arg VerifyEmailTxParams) (VerifyEmailTxResult, error) {
	var result VerifyEmailTxResult

	err := store.execTx(ctx, func(q *Queries) error {
		var err error

		result.VerifyEmail, err = q.UpdateVerifyEmail(ctx, UpdateVerifyEmailParams{
			ID:         arg.EmailId,
			SecretCode: arg.SecretCode,
		})
		if err != nil {
			return err
		}

		// Bound to the address the code was sent to: if the user has changed their
		// email since, no row matches and the whole transaction is rolled back.
		result.User, err = q.MarkEmailVerified(ctx, MarkEmailVerifiedParams{
			Username: result.VerifyEmail.Username,
			Email:    result.VerifyEmail.Email,
		})
		return err
	})
	return result, err
}
