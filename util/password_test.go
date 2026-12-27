package util

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
)

func TestPassword(t *testing.T) {
	password := RandomString(6)
	hashedPassword, err := HashedPassword(password)
	require.NoError(t, err)
	require.NotEmpty(t, hashedPassword)
	err = CheckPassword(password, hashedPassword)
	require.NoError(t, err)
	wrongPassword := RandomString(7)
	err = CheckPassword(wrongPassword, hashedPassword)
	require.EqualError(t, err, bcrypt.ErrMismatchedHashAndPassword.Error())
	hashedPassword1, err := HashedPassword(password)
	require.NoError(t, err)
	require.NotEmpty(t, hashedPassword1)
	require.NotEqual(t, hashedPassword, hashedPassword1)
}

func TestNormalizeEmail(t *testing.T) {
	require.Equal(t, "alice@mail.com", NormalizeEmail("  Alice@Mail.COM "))
}

func TestCheckPasswordForMissingUserTakesBcryptTime(t *testing.T) {
	CheckPasswordForMissingUser("warm up") // first call builds the dummy hash
	start := time.Now()
	CheckPasswordForMissingUser("anything")
	// bcrypt at default cost takes tens of milliseconds; a plain return would be ~0
	require.Greater(t, time.Since(start), 5*time.Millisecond)
}
