package worker

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"

	"github.com/hibiken/asynq"
	"github.com/rs/zerolog/log"
	db "github.com/satvikmpatil/simplebank/db/sqlc"
)

const TaskSendVerifyEmail = "task:send_verify_email"

type PayloadSendVerifyEmail struct {
	Username string `json:"username"`
	Email    string `json:"email"`
}

func (distributor *RedisTaskDistributor) DistributeTaskSendVerifyEmail(
	ctx context.Context,
	payload *PayloadSendVerifyEmail,
	opts ...asynq.Option,
) error {
	jsonPayload, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("failed to marshal task payload: %w", err)
	}

	task := asynq.NewTask(TaskSendVerifyEmail, jsonPayload, opts...)
	info, err := distributor.client.EnqueueContext(ctx, task)
	if err != nil {
		return fmt.Errorf("failed to enqueue task: %w", err)
	}

	log.Info().Str("type", task.Type()).Str("task_id", info.ID).
		Str("queue", info.Queue).Int("max_retry", info.MaxRetry).Msg("enqueued task")
	return nil
}

// ProcessTaskSendVerifyEmail stores a verify-email record and emails the link.
// With no mailer configured it only logs (the record is still created).
func (processor *RedisTaskProcessor) ProcessTaskSendVerifyEmail(ctx context.Context, task *asynq.Task) error {
	var payload PayloadSendVerifyEmail
	if err := json.Unmarshal(task.Payload(), &payload); err != nil {
		return fmt.Errorf("failed to unmarshal payload: %w", asynq.SkipRetry)
	}

	user, err := processor.store.GetUser(ctx, payload.Username)
	if err != nil {
		if errors.Is(err, db.ErrRecordNotFound) {
			return fmt.Errorf("user doesn't exist: %w", asynq.SkipRetry)
		}
		return fmt.Errorf("failed to get user: %w", err)
	}

	secretCode, err := newSecretCode()
	if err != nil {
		return fmt.Errorf("failed to generate secret code: %w", err)
	}

	verifyEmail, err := processor.store.CreateVerifyEmail(ctx, db.CreateVerifyEmailParams{
		Username:   user.Username,
		Email:      user.Email,
		SecretCode: secretCode,
	})
	if err != nil {
		return fmt.Errorf("failed to create verify email: %w", err)
	}

	if processor.mailer == nil {
		log.Info().Str("type", task.Type()).Str("username", user.Username).
			Int64("verify_email_id", verifyEmail.ID).
			Msg("processed task: email sender not configured, logging only")
		return nil
	}

	subject := "Welcome to Simple Bank"
	// verifyEmailURL is a template such as ".../verify_email?email_id=%d&secret_code=%s"
	verifyUrl := fmt.Sprintf(processor.verifyEmailURL, verifyEmail.ID, verifyEmail.SecretCode)
	content := fmt.Sprintf(`Hello %s,<br/>
Thank you for registering with Simple Bank!<br/>
Please <a href="%s">click here</a> to verify your email address.<br/>`,
		html.EscapeString(user.FullName), html.EscapeString(verifyUrl))
	if err := processor.mailer.SendEmail(subject, content, []string{user.Email}, nil, nil, nil); err != nil {
		return fmt.Errorf("failed to send verify email: %w", err)
	}

	log.Info().Str("type", task.Type()).Str("username", user.Username).
		Int64("verify_email_id", verifyEmail.ID).Msg("processed task: email sent")
	return nil
}

func newSecretCode() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
