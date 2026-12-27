package db

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
)

type txNameKey struct{}

// createFundedAccount returns an account with enough money for the transfer tests.
func createFundedAccount(t *testing.T, balance int64) Account {
	account := createRandomAccount(t)
	account, err := testQueries.UpdateAccount(context.Background(), UpdateAccountParams{
		ID:      account.ID,
		Balance: balance,
	})
	require.NoError(t, err)
	return account
}

func TestTransferTx(t *testing.T) {
	store := testStore
	existed := make(map[int]bool)

	account1 := createFundedAccount(t, 1000)
	account2 := createFundedAccount(t, 1000)
	fmt.Println(">>before: ", account1.Balance, account2.Balance)
	n := 5
	amount := int64(10)

	errs := make(chan error)
	results := make(chan TransferTxResult)

	for i := 0; i < n; i++ {
		txName := fmt.Sprintf("tx %d", i+1)
		go func() {
			ctx := context.WithValue(context.Background(), txNameKey{}, txName)
			result, err := store.TransferTx(ctx, TransferTxParams{
				FromAccountID: account1.ID,
				ToAccountID:   account2.ID,
				Amount:        amount,
			})

			errs <- err
			results <- result
		}()
	}

	for i := 0; i < n; i++ {
		err := <-errs
		require.NoError(t, err)

		result := <-results
		require.NotEmpty(t, result)

		transfer := result.Transfer
		require.NotEmpty(t, transfer)
		require.Equal(t, account1.ID, transfer.FromAccountID)
		require.Equal(t, account2.ID, transfer.ToAccountID)
		require.Equal(t, amount, transfer.Amount)
		require.NotZero(t, transfer.ID)
		require.NotZero(t, transfer.CreatedAt)

		_, err = store.GetTransfer(context.Background(), transfer.ID)
		require.NoError(t, err)

		fromEntry := result.FromEntry
		require.NotEmpty(t, fromEntry)
		require.Equal(t, account1.ID, fromEntry.AccountID)
		require.Equal(t, -amount, fromEntry.Amount)
		require.NotZero(t, fromEntry.ID)
		require.NotZero(t, fromEntry.CreatedAt)

		_, err = store.GetEntry(context.Background(), fromEntry.ID)
		require.NoError(t, err)

		toEntry := result.ToEntry
		require.NotEmpty(t, toEntry)
		require.Equal(t, account2.ID, toEntry.AccountID)
		require.Equal(t, amount, toEntry.Amount)
		require.NotZero(t, toEntry.ID)
		require.NotZero(t, toEntry.CreatedAt)

		_, err = store.GetEntry(context.Background(), toEntry.ID)
		require.NoError(t, err)

		//check accounts
		fromAccount := result.FromAccount
		require.NotEmpty(t, fromAccount)
		require.Equal(t, fromAccount.ID, account1.ID)

		toAccount := result.ToAccount
		require.NotEmpty(t, toAccount)
		require.Equal(t, toAccount.ID, account2.ID)

		//check accounts balance

		diff1 := account1.Balance - fromAccount.Balance
		diff2 := toAccount.Balance - account2.Balance
		require.Equal(t, diff1, diff2)
		require.True(t, diff1 > 0)
		require.True(t, diff1%amount == 0)
		k := int(diff1 / amount)
		require.True(t, k >= 1 && k <= n)
		require.NotContains(t, existed, k)
		existed[k] = true
	}
	// check the final updated balances
	updatedAccount1, err := testQueries.GetAccount(context.Background(), account1.ID)
	require.NoError(t, err)

	updatedAccount2, err := testQueries.GetAccount(context.Background(), account2.ID)
	require.NoError(t, err)

	fmt.Println(">>after: ", updatedAccount1.Balance, updatedAccount2.Balance)
	require.Equal(t, account1.Balance-int64(n)*amount, updatedAccount1.Balance)
	require.Equal(t, account2.Balance+int64(n)*amount, updatedAccount2.Balance)
}

func TestTransferTxDeadLock(t *testing.T) {
	store := testStore

	account1 := createFundedAccount(t, 1000)
	account2 := createFundedAccount(t, 1000)
	fmt.Println(">>before: ", account1.Balance, account2.Balance)
	n := 10
	amount := int64(10)

	errs := make(chan error)

	for i := 0; i < n; i++ {
		fromAccountID := account1.ID
		toAccountID := account2.ID

		if i%2 == 1 {
			fromAccountID = account2.ID
			toAccountID = account1.ID
		}

		go func(from, to int64) {
			_, err := store.TransferTx(context.Background(), TransferTxParams{
				FromAccountID: from,
				ToAccountID:   to,
				Amount:        amount,
			})

			errs <- err
		}(fromAccountID, toAccountID)
	}

	for i := 0; i < n; i++ {
		err := <-errs
		require.NoError(t, err)

	}
	// check the final updated balances
	updatedAccount1, err := testQueries.GetAccount(context.Background(), account1.ID)
	require.NoError(t, err)

	updatedAccount2, err := testQueries.GetAccount(context.Background(), account2.ID)
	require.NoError(t, err)

	fmt.Println(">>after: ", updatedAccount1.Balance, updatedAccount2.Balance)
	require.Equal(t, account1.Balance, updatedAccount1.Balance)
	require.Equal(t, account2.Balance, updatedAccount2.Balance)
}

func TestTransferTxInsufficientFunds(t *testing.T) {
	account1 := createFundedAccount(t, 5)
	account2 := createFundedAccount(t, 0)

	result, err := testStore.TransferTx(context.Background(), TransferTxParams{
		FromAccountID: account1.ID,
		ToAccountID:   account2.ID,
		Amount:        10,
	})
	require.ErrorIs(t, err, ErrInsufficientFunds)
	require.Empty(t, result)

	// rolled back: balances unchanged and no transfer recorded
	after1, err := testQueries.GetAccount(context.Background(), account1.ID)
	require.NoError(t, err)
	require.Equal(t, int64(5), after1.Balance)
	after2, err := testQueries.GetAccount(context.Background(), account2.ID)
	require.NoError(t, err)
	require.Equal(t, int64(0), after2.Balance)

	transfers, err := testQueries.ListTransfer(context.Background(), ListTransferParams{
		FromAccountID: account1.ID,
		ToAccountID:   account1.ID,
		Limit:         10,
	})
	require.NoError(t, err)
	require.Empty(t, transfers)
}

func TestTransferTxConcurrentOverdraw(t *testing.T) {
	// 50 in the account, ten concurrent transfers of 10: exactly five may succeed.
	account1 := createFundedAccount(t, 50)
	account2 := createFundedAccount(t, 0)

	n := 10
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		go func() {
			_, err := testStore.TransferTx(context.Background(), TransferTxParams{
				FromAccountID: account1.ID,
				ToAccountID:   account2.ID,
				Amount:        10,
			})
			errs <- err
		}()
	}

	succeeded := 0
	for i := 0; i < n; i++ {
		err := <-errs
		if err == nil {
			succeeded++
			continue
		}
		require.ErrorIs(t, err, ErrInsufficientFunds)
	}
	require.Equal(t, 5, succeeded)

	after1, err := testQueries.GetAccount(context.Background(), account1.ID)
	require.NoError(t, err)
	require.Equal(t, int64(0), after1.Balance)
}

func TestTransferTxInvalid(t *testing.T) {
	account := createFundedAccount(t, 100)
	other := createFundedAccount(t, 100)

	_, err := testStore.TransferTx(context.Background(), TransferTxParams{
		FromAccountID: account.ID, ToAccountID: account.ID, Amount: 10,
	})
	require.ErrorIs(t, err, ErrInvalidTransfer)

	_, err = testStore.TransferTx(context.Background(), TransferTxParams{
		FromAccountID: account.ID, ToAccountID: other.ID, Amount: 0,
	})
	require.ErrorIs(t, err, ErrInvalidTransfer)
}
