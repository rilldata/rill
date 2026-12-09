package river

import (
	"context"
	"errors"
	"time"

	"github.com/rilldata/rill/admin/jobs"
	"github.com/rilldata/rill/admin/slackbot"
	"github.com/riverqueue/river"
)

// slackQueue is the queue of the jobs that answer Slack messages.
// It is separate from the default queue, since answers can take minutes and must not hold up other jobs.
const slackQueue = "slack"

// slackThreadBusyRetry is how long to wait before retrying a message in a thread where an earlier message is still being answered.
const slackThreadBusyRetry = 3 * time.Second

type SlackMessageArgs struct {
	Message jobs.SlackMessage `json:"message"`
}

func (SlackMessageArgs) Kind() string { return "slack_message" }

type SlackMessageWorker struct {
	river.WorkerDefaults[SlackMessageArgs]
	bot *slackbot.Bot
}

func (w *SlackMessageWorker) Work(ctx context.Context, job *river.Job[SlackMessageArgs]) error {
	err := w.bot.HandleMessage(ctx, &job.Args.Message)
	if errors.Is(err, slackbot.ErrThreadBusy) {
		return river.JobSnooze(slackThreadBusyRetry)
	}
	return err
}

func (w *SlackMessageWorker) Timeout(job *river.Job[SlackMessageArgs]) time.Duration {
	return slackbot.TurnTimeout
}
