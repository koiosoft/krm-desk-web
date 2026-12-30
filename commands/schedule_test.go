package commands_test

import (
	"context"
	"reflect"
	"testing"

	"go.laravel.com/schedule"

	"app/commands"
	"app/jobs"
)

func TestScheduleRegistersAutomationAndResilienceJobs(t *testing.T) {
	s := schedule.New(schedule.Config{
		Commands: []string{"inspire"},
	})

	commands.Schedule(context.Background(), s)

	if err := s.Check(); err != nil {
		t.Fatalf("schedule check failed: %v", err)
	}

	got := make(map[string]string)
	for _, task := range s.Tasks() {
		got[task.Name] = task.Expression
	}

	expected := map[string]string{
		"inspire":                              "0 * * * *",
		"jobs.CloseAbandonedConversationsJob":  "*/10 * * * *",
		"jobs.RecoverStuckOutboundMessagesJob": "* * * * *",
		"jobs.ReconcileMissedAITurnsJob":       "* * * * *",
	}

	for name, expr := range expected {
		if got[name] != expr {
			t.Errorf("task %q expression = %q, want %q", name, got[name], expr)
		}
	}
}

func TestJobsAllIncludesAutomationAndResilienceJobs(t *testing.T) {
	registered := make(map[reflect.Type]bool, len(jobs.All))
	for _, j := range jobs.All {
		registered[reflect.TypeOf(j)] = true
	}

	required := []any{
		jobs.CloseAbandonedConversationsJob{},
		jobs.RecoverStuckOutboundMessagesJob{},
		jobs.ReconcileMissedAITurnsJob{},
	}

	for _, j := range required {
		if !registered[reflect.TypeOf(j)] {
			t.Errorf("jobs.All missing %T", j)
		}
	}
}
