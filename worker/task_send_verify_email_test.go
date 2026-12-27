package worker

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/golang/mock/gomock"
	"github.com/hibiken/asynq"
	mockdb "github.com/satvikmpatil/simplebank/db/mock"
	db "github.com/satvikmpatil/simplebank/db/sqlc"
	"github.com/satvikmpatil/simplebank/util"
	"github.com/stretchr/testify/require"
)

const testVerifyURL = "https://bank.example.com/verify_email?email_id=%d&secret_code=%s"

// fakeMailer records what would have been sent.
type fakeMailer struct {
	sent    int
	subject string
	content string
	to      []string
	err     error
}

func (m *fakeMailer) SendEmail(subject, content string, to, cc, bcc, attachFiles []string) error {
	m.sent++
	m.subject, m.content, m.to = subject, content, to
	return m.err
}

func newTestProcessor(store db.Store, mailer *fakeMailer) *RedisTaskProcessor {
	p := &RedisTaskProcessor{store: store, verifyEmailURL: testVerifyURL}
	if mailer != nil {
		p.mailer = mailer
	}
	return p
}

func verifyTask(t *testing.T, username string) *asynq.Task {
	payload, err := json.Marshal(PayloadSendVerifyEmail{Username: username, Email: "ignored@example.com"})
	require.NoError(t, err)
	return asynq.NewTask(TaskSendVerifyEmail, payload)
}

func randomUser() db.User {
	return db.User{
		Username: util.RandomOwner(),
		FullName: `Eve <b>"Evil"</b>`,
		Email:    util.RandomEmail(),
	}
}

func TestProcessTaskSendVerifyEmail(t *testing.T) {
	user := randomUser()

	t.Run("SendsLinkToCurrentEmail", func(t *testing.T) {
		store := mockdb.NewMockStore(gomock.NewController(t))
		mailer := &fakeMailer{}

		store.EXPECT().GetUser(gomock.Any(), user.Username).Return(user, nil)
		var created db.CreateVerifyEmailParams
		store.EXPECT().CreateVerifyEmail(gomock.Any(), gomock.Any()).
			DoAndReturn(func(_ context.Context, arg db.CreateVerifyEmailParams) (db.VerifyEmail, error) {
				created = arg
				return db.VerifyEmail{ID: 42, Username: arg.Username, Email: arg.Email, SecretCode: arg.SecretCode}, nil
			})

		err := newTestProcessor(store, mailer).ProcessTaskSendVerifyEmail(context.Background(), verifyTask(t, user.Username))
		require.NoError(t, err)

		// the record and the email use the address stored on the user, not the task payload
		require.Equal(t, user.Email, created.Email)
		require.Equal(t, []string{user.Email}, mailer.to)
		require.Len(t, created.SecretCode, 32)

		require.Equal(t, 1, mailer.sent)
		require.Contains(t, mailer.content, "email_id=42&amp;secret_code="+created.SecretCode)
		// the user's name is escaped, so it can't inject HTML into the email
		require.NotContains(t, mailer.content, "<b>")
		require.Contains(t, mailer.content, "&lt;b&gt;")
	})

	t.Run("SecretCodesAreUnique", func(t *testing.T) {
		store := mockdb.NewMockStore(gomock.NewController(t))
		store.EXPECT().GetUser(gomock.Any(), gomock.Any()).Return(user, nil).Times(2)
		codes := map[string]bool{}
		store.EXPECT().CreateVerifyEmail(gomock.Any(), gomock.Any()).Times(2).
			DoAndReturn(func(_ context.Context, arg db.CreateVerifyEmailParams) (db.VerifyEmail, error) {
				codes[arg.SecretCode] = true
				return db.VerifyEmail{ID: 1, SecretCode: arg.SecretCode}, nil
			})
		processor := newTestProcessor(store, &fakeMailer{})
		for i := 0; i < 2; i++ {
			require.NoError(t, processor.ProcessTaskSendVerifyEmail(context.Background(), verifyTask(t, user.Username)))
		}
		require.Len(t, codes, 2)
	})

	t.Run("NoMailerOnlyLogs", func(t *testing.T) {
		store := mockdb.NewMockStore(gomock.NewController(t))
		store.EXPECT().GetUser(gomock.Any(), user.Username).Return(user, nil)
		store.EXPECT().CreateVerifyEmail(gomock.Any(), gomock.Any()).Return(db.VerifyEmail{ID: 1}, nil)

		err := newTestProcessor(store, nil).ProcessTaskSendVerifyEmail(context.Background(), verifyTask(t, user.Username))
		require.NoError(t, err)
	})

	t.Run("BadPayloadIsNotRetried", func(t *testing.T) {
		store := mockdb.NewMockStore(gomock.NewController(t))
		store.EXPECT().GetUser(gomock.Any(), gomock.Any()).Times(0)

		task := asynq.NewTask(TaskSendVerifyEmail, []byte("{not json"))
		err := newTestProcessor(store, &fakeMailer{}).ProcessTaskSendVerifyEmail(context.Background(), task)
		require.ErrorIs(t, err, asynq.SkipRetry)
	})

	t.Run("DeletedUserIsNotRetried", func(t *testing.T) {
		store := mockdb.NewMockStore(gomock.NewController(t))
		store.EXPECT().GetUser(gomock.Any(), user.Username).Return(db.User{}, db.ErrRecordNotFound)
		store.EXPECT().CreateVerifyEmail(gomock.Any(), gomock.Any()).Times(0)

		err := newTestProcessor(store, &fakeMailer{}).ProcessTaskSendVerifyEmail(context.Background(), verifyTask(t, user.Username))
		require.ErrorIs(t, err, asynq.SkipRetry)
	})

	t.Run("DatabaseErrorIsRetried", func(t *testing.T) {
		store := mockdb.NewMockStore(gomock.NewController(t))
		store.EXPECT().GetUser(gomock.Any(), user.Username).Return(db.User{}, errors.New("connection reset"))

		err := newTestProcessor(store, &fakeMailer{}).ProcessTaskSendVerifyEmail(context.Background(), verifyTask(t, user.Username))
		require.Error(t, err)
		require.NotErrorIs(t, err, asynq.SkipRetry)
	})

	t.Run("MailErrorIsRetried", func(t *testing.T) {
		store := mockdb.NewMockStore(gomock.NewController(t))
		store.EXPECT().GetUser(gomock.Any(), user.Username).Return(user, nil)
		store.EXPECT().CreateVerifyEmail(gomock.Any(), gomock.Any()).Return(db.VerifyEmail{ID: 1}, nil)
		mailer := &fakeMailer{err: errors.New("smtp timeout")}

		err := newTestProcessor(store, mailer).ProcessTaskSendVerifyEmail(context.Background(), verifyTask(t, user.Username))
		require.Error(t, err)
		require.NotErrorIs(t, err, asynq.SkipRetry)
	})
}
