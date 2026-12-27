package util

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func validConfig() Config {
	return Config{
		Env:                  "dev",
		DBSource:             "postgresql://root:secret@localhost:5432/simple_bank?sslmode=disable",
		MigrationURL:         "file://db/migration",
		HTTPServerAddress:    "0.0.0.0:8080",
		GRPCServerAddress:    "0.0.0.0:9090",
		RedisAddress:         "localhost:6379",
		TokenSymmetricKey:    RandomString(32),
		AccessTokenDuration:  15 * time.Minute,
		RefreshTokenDuration: 24 * time.Hour,
		VerifyEmailBaseURL:   "http://localhost:8080/verify_email?email_id=%d&secret_code=%s",
	}
}

func TestConfigValidate(t *testing.T) {
	testCases := []struct {
		name    string
		modify  func(c *Config)
		wantErr string
	}{
		{"OK", func(c *Config) {}, ""},
		{"MissingDBSource", func(c *Config) { c.DBSource = "" }, "DB_SOURCE is required"},
		{"MissingRedis", func(c *Config) { c.RedisAddress = " " }, "REDIS_ADDRESS is required"},
		{"ShortTokenKey", func(c *Config) { c.TokenSymmetricKey = "short" }, "TOKEN_SYMMETRIC_KEY"},
		{"ZeroAccessDuration", func(c *Config) { c.AccessTokenDuration = 0 }, "ACCESS_TOKEN_DURATION"},
		{"RefreshShorterThanAccess", func(c *Config) { c.RefreshTokenDuration = time.Minute }, "must not be shorter"},
		{"BadVerifyURL", func(c *Config) { c.VerifyEmailBaseURL = "http://x/verify?id=%d" }, "VERIFY_EMAIL_BASE_URL"},
		{"PasswordWithoutAddress", func(c *Config) { c.EmailSenderPassword = "x" }, "EMAIL_SENDER_ADDRESS is required"},
		{"SSLDisabledInProduction", func(c *Config) { c.Env = "production" }, "sslmode=disable"},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			config := validConfig()
			tc.modify(&config)
			err := config.Validate()
			if tc.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tc.wantErr)
		})
	}
}

func TestValidateReportsAllProblems(t *testing.T) {
	err := Config{}.Validate()
	require.ErrorContains(t, err, "DB_SOURCE is required")
	require.ErrorContains(t, err, "TOKEN_SYMMETRIC_KEY")
	require.ErrorContains(t, err, "ACCESS_TOKEN_DURATION")
}

func setAllEnv(t *testing.T, c Config) {
	t.Setenv("ENVIRONMENT", c.Env)
	t.Setenv("DB_SOURCE", c.DBSource)
	t.Setenv("MIGRATION_URL", c.MigrationURL)
	t.Setenv("HTTP_SERVER_ADDRESS", c.HTTPServerAddress)
	t.Setenv("GRPC_SERVER_ADDRESS", c.GRPCServerAddress)
	t.Setenv("REDIS_ADDRESS", c.RedisAddress)
	t.Setenv("TOKEN_SYMMETRIC_KEY", c.TokenSymmetricKey)
	t.Setenv("ACCESS_TOKEN_DURATION", c.AccessTokenDuration.String())
	t.Setenv("REFRESH_TOKEN_DURATION", c.RefreshTokenDuration.String())
	t.Setenv("VERIFY_EMAIL_BASE_URL", c.VerifyEmailBaseURL)
}

func TestLoadConfigFromEnvOnly(t *testing.T) {
	want := validConfig()
	setAllEnv(t, want)
	t.Setenv("ALLOWED_ORIGINS", "http://localhost:3000")

	config, err := LoadConfig(t.TempDir()) // empty dir: no app.env
	require.NoError(t, err)
	require.Equal(t, want.DBSource, config.DBSource)
	require.Equal(t, want.AccessTokenDuration, config.AccessTokenDuration)
	require.Equal(t, "http://localhost:3000", config.AllowedOrigins)
}

func TestLoadConfigEnvOverridesFile(t *testing.T) {
	dir := t.TempDir()
	c := validConfig()
	file := "DB_SOURCE=" + c.DBSource + "\n" +
		"MIGRATION_URL=" + c.MigrationURL + "\n" +
		"HTTP_SERVER_ADDRESS=" + c.HTTPServerAddress + "\n" +
		"GRPC_SERVER_ADDRESS=" + c.GRPCServerAddress + "\n" +
		"REDIS_ADDRESS=from-file:6379\n" +
		"TOKEN_SYMMETRIC_KEY=" + c.TokenSymmetricKey + "\n" +
		"ACCESS_TOKEN_DURATION=15m\n" +
		"REFRESH_TOKEN_DURATION=24h\n" +
		"ENVIRONMENT=dev\n" +
		"VERIFY_EMAIL_BASE_URL=" + c.VerifyEmailBaseURL + "\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "app.env"), []byte(file), 0o600))

	t.Setenv("REDIS_ADDRESS", "from-env:6379")
	t.Setenv("ALLOWED_ORIGINS", "http://only-in-env.com") // key not in the file at all

	config, err := LoadConfig(dir)
	require.NoError(t, err)
	require.Equal(t, "from-env:6379", config.RedisAddress)
	require.Equal(t, "http://only-in-env.com", config.AllowedOrigins)
	require.Equal(t, 15*time.Minute, config.AccessTokenDuration)
}

func TestLoadConfigInvalid(t *testing.T) {
	_, err := LoadConfig(t.TempDir())
	require.ErrorContains(t, err, "invalid config")
}
