package gapi

import (
	"testing"
	"time"

	db "github.com/satvikmpatil/simplebank/db/sqlc"
	"github.com/satvikmpatil/simplebank/ratelimit"
	"github.com/satvikmpatil/simplebank/util"
	"github.com/satvikmpatil/simplebank/worker"
	"github.com/stretchr/testify/require"
)

func newTestServer(t *testing.T, store db.Store, taskDistributor worker.TaskDistributor) *Server {
	config := util.Config{
		TokenSymmetricKey:    util.RandomString(32),
		AccessTokenDuration:  time.Minute,
		RefreshTokenDuration: time.Hour,
	}

	server, err := NewServer(config, store, taskDistributor, ratelimit.NewMemoryLimiter())
	require.NoError(t, err)

	return server
}
