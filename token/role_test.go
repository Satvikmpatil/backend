package token

import (
	"testing"
	"time"

	"github.com/satvikmpatil/simplebank/util"
	"github.com/stretchr/testify/require"
)

func TestTokenCarriesRole(t *testing.T) {
	maker, err := NewPasetoMaker(util.RandomString(32))
	require.NoError(t, err)

	for _, role := range []string{util.DepositorRole, util.BankerRole} {
		token, _, err := maker.CreateToken(util.RandomOwner(), role, time.Minute)
		require.NoError(t, err)

		payload, err := maker.VerifyToken(token)
		require.NoError(t, err)
		require.Equal(t, role, payload.Role)
	}
}
