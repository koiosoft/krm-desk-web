package commands

import (
	"context"

	"go.laravel.com/schedule"

	"app/jobs"
)

func Schedule(ctx context.Context, s *schedule.Schedule) {
	s.Command("inspire").Hourly()
	s.Job(jobs.CloseAbandonedConversationsJob{}).EveryTenMinutes()
	s.Job(jobs.RecoverStuckOutboundMessagesJob{}).EveryMinute()
	s.Job(jobs.ReconcileMissedAITurnsJob{}).EveryMinute()
}
