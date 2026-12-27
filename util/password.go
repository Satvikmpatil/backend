package util

import (
	"fmt"
	"strings"
	"sync"

	"golang.org/x/crypto/bcrypt"
)

func HashedPassword(password string) (string, error) {
	hashedPassword, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return "", fmt.Errorf("failed to hash password: %w", err)
	}
	return string(hashedPassword), nil
}

func CheckPassword(password string, hashedPassword string) error {
	return bcrypt.CompareHashAndPassword([]byte(hashedPassword), []byte(password))
}

var dummyPasswordHash = sync.OnceValue(func() string {
	hash, _ := HashedPassword("dummy password used only for timing")
	return hash
})

// CheckPasswordForMissingUser does the same bcrypt work as CheckPassword and always
// fails. Login calls it when the username does not exist, so "unknown user" and
// "wrong password" take the same time and usernames cannot be probed by timing.
func CheckPasswordForMissingUser(password string) {
	_ = CheckPassword(password, dummyPasswordHash())
}

// NormalizeEmail makes emails case-insensitive: "Alice@Mail.com " and
// "alice@mail.com" are stored as the same address.
func NormalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}
