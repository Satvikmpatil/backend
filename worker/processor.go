package worker

import (
	"context"
	"time"

	"github.com/hibiken/asynq"
	"github.com/rs/zerolog/log"
	db "github.com/satvikmpatil/simplebank/db/sqlc"
	"github.com/satvikmpatil/simplebank/mail"
)

type TaskProcessor interface {
	Start() error
	Shutdown()
	ProcessTaskSendVerifyEmail(ctx context.Context, task *asynq.Task) error
}

type RedisTaskProcessor struct {
	server         *asynq.Server
	store          db.Store
	mailer         mail.EmailSender // nil means: log only, do not send
	verifyEmailURL string
}

func NewRedisTaskProcessor(redisOpt asynq.RedisClientOpt, store db.Store, mailer mail.EmailSender, verifyEmailURL string) TaskProcessor {
	server := asynq.NewServer(redisOpt, asynq.Config{
		Queues: map[string]int{
			"critical": 10,
			"default":  5,
		},
		ErrorHandler: asynq.ErrorHandlerFunc(func(ctx context.Context, task *asynq.Task, err error) {
			// the payload holds personal data (email), so only the task id is logged
			taskID, _ := asynq.GetTaskID(ctx)
			log.Error().Err(err).Str("type", task.Type()).
				Str("task_id", taskID).Msg("process task failed")
		}),
		// Time given to running tasks to finish on shutdown (asynq default is 8s).
		ShutdownTimeout: 15 * time.Second,
		Logger:          NewLogger(),
	})
	return &RedisTaskProcessor{server: server, store: store, mailer: mailer, verifyEmailURL: verifyEmailURL}
}

func (processor *RedisTaskProcessor) Start() error {
	mux := asynq.NewServeMux()
	mux.HandleFunc(TaskSendVerifyEmail, processor.ProcessTaskSendVerifyEmail)
	return processor.server.Start(mux)
}

// Shutdown stops fetching new tasks and waits (up to asynq's ShutdownTimeout, 8s by
// default) for running ones to finish. Unfinished tasks go back to the queue.
func (processor *RedisTaskProcessor) Shutdown() {
	processor.server.Shutdown()
}
