package util

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/spf13/viper"
)

// Config is read from app.env and/or environment variables.
// Environment variables always win over the file.
type Config struct {
	Env                  string        `mapstructure:"ENVIRONMENT"`
	DBSource             string        `mapstructure:"DB_SOURCE"`
	MigrationURL         string        `mapstructure:"MIGRATION_URL"`
	HTTPServerAddress    string        `mapstructure:"HTTP_SERVER_ADDRESS"`
	RedisAddress         string        `mapstructure:"REDIS_ADDRESS"`
	GRPCServerAddress    string        `mapstructure:"GRPC_SERVER_ADDRESS"`
	TokenSymmetricKey    string        `mapstructure:"TOKEN_SYMMETRIC_KEY"`
	AccessTokenDuration  time.Duration `mapstructure:"ACCESS_TOKEN_DURATION"`
	RefreshTokenDuration time.Duration `mapstructure:"REFRESH_TOKEN_DURATION"`
	EmailSenderName      string        `mapstructure:"EMAIL_SENDER_NAME"`
	EmailSenderAddress   string        `mapstructure:"EMAIL_SENDER_ADDRESS"`
	EmailSenderPassword  string        `mapstructure:"EMAIL_SENDER_PASSWORD"`
	VerifyEmailBaseURL   string        `mapstructure:"VERIFY_EMAIL_BASE_URL"`
	// comma-separated browser origins allowed to call the HTTP API; empty = same-origin only
	AllowedOrigins string `mapstructure:"ALLOWED_ORIGINS"`
}

// LoadConfig reads path/app.env if it exists, then applies environment variables,
// and checks that the result is usable. The file is optional, so a container can be
// configured with environment variables only (for example from a Kubernetes Secret).
func LoadConfig(path string) (config Config, err error) {
	v := viper.New()
	v.AddConfigPath(path)
	v.SetConfigName("app")
	v.SetConfigType("env")

	// AutomaticEnv alone only overrides keys that already exist in the file;
	// binding every key makes env-only settings work too.
	for _, key := range configKeys() {
		if err = v.BindEnv(key); err != nil {
			return
		}
	}

	if err = v.ReadInConfig(); err != nil {
		var notFound viper.ConfigFileNotFoundError
		if !errors.As(err, &notFound) {
			return config, fmt.Errorf("cannot read app.env: %w", err)
		}
		err = nil // no file: use environment variables only
	}

	if err = v.Unmarshal(&config); err != nil {
		return
	}
	err = config.Validate()
	return
}

func configKeys() []string {
	t := reflect.TypeOf(Config{})
	keys := make([]string, 0, t.NumField())
	for i := 0; i < t.NumField(); i++ {
		if key := t.Field(i).Tag.Get("mapstructure"); key != "" {
			keys = append(keys, key)
		}
	}
	return keys
}

// Validate reports every missing or invalid setting at once, so the server fails
// at startup instead of misbehaving later (for example tokens that expire instantly).
func (config Config) Validate() error {
	var problems []string
	required := map[string]string{
		"DB_SOURCE":           config.DBSource,
		"MIGRATION_URL":       config.MigrationURL,
		"HTTP_SERVER_ADDRESS": config.HTTPServerAddress,
		"GRPC_SERVER_ADDRESS": config.GRPCServerAddress,
		"REDIS_ADDRESS":       config.RedisAddress,
	}
	for _, key := range []string{"DB_SOURCE", "MIGRATION_URL", "HTTP_SERVER_ADDRESS", "GRPC_SERVER_ADDRESS", "REDIS_ADDRESS"} {
		if strings.TrimSpace(required[key]) == "" {
			problems = append(problems, key+" is required")
		}
	}
	if len(config.TokenSymmetricKey) != 32 {
		problems = append(problems, "TOKEN_SYMMETRIC_KEY must be exactly 32 characters (openssl rand -hex 16)")
	}
	if config.AccessTokenDuration <= 0 {
		problems = append(problems, "ACCESS_TOKEN_DURATION must be a positive duration such as 15m")
	}
	if config.RefreshTokenDuration <= 0 {
		problems = append(problems, "REFRESH_TOKEN_DURATION must be a positive duration such as 24h")
	}
	if config.AccessTokenDuration > 0 && config.RefreshTokenDuration > 0 &&
		config.RefreshTokenDuration < config.AccessTokenDuration {
		problems = append(problems, "REFRESH_TOKEN_DURATION must not be shorter than ACCESS_TOKEN_DURATION")
	}
	if strings.Count(config.VerifyEmailBaseURL, "%d") != 1 || strings.Count(config.VerifyEmailBaseURL, "%s") != 1 {
		problems = append(problems, "VERIFY_EMAIL_BASE_URL must contain exactly one %d (email id) and one %s (secret code)")
	}
	if config.EmailSenderPassword != "" && config.EmailSenderAddress == "" {
		problems = append(problems, "EMAIL_SENDER_ADDRESS is required when EMAIL_SENDER_PASSWORD is set")
	}
	if config.Env != "dev" && strings.Contains(config.DBSource, "sslmode=disable") {
		problems = append(problems, "DB_SOURCE must not use sslmode=disable outside ENVIRONMENT=dev")
	}

	if len(problems) > 0 {
		return fmt.Errorf("invalid config:\n  - %s", strings.Join(problems, "\n  - "))
	}
	return nil
}
