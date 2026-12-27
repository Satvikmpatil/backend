package worker

import (
	"context"
	"fmt"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

// Logger adapts zerolog to asynq's Logger interface.
type Logger struct{}

func NewLogger() *Logger {
	return &Logger{}
}

func (logger *Logger) Printf(ctx context.Context, format string, v ...interface{}) {
	log.WithLevel(zerolog.DebugLevel).Msgf(format, v...)
}

func (logger *Logger) Debug(args ...interface{}) {
	log.Debug().Msg(fmt.Sprint(args...))
}

func (logger *Logger) Info(args ...interface{}) {
	log.Info().Msg(fmt.Sprint(args...))
}

func (logger *Logger) Warn(args ...interface{}) {
	log.Warn().Msg(fmt.Sprint(args...))
}

func (logger *Logger) Error(args ...interface{}) {
	log.Error().Msg(fmt.Sprint(args...))
}

func (logger *Logger) Fatal(args ...interface{}) {
	log.Fatal().Msg(fmt.Sprint(args...))
}
