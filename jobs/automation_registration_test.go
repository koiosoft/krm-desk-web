package jobs_test

import (
	"context"
	"reflect"
	"testing"

	"go.laravel.com/schedule"

	"app/commands"
	"app/jobs"
)

func TestAutomationJobsRegisteredInJobsAll(t *testing.T) {
	counts := make(map[reflect.Type]int, len(jobs.All))
	for _, j := range jobs.All {
		counts[reflect.TypeOf(j)]++
	}

	required := []any{
		jobs.CloseAbandonedConversationsJob{},
		jobs.RecoverStuckOutboundMessagesJob{},
		jobs.ReconcileMissedAITurnsJob{},
	}

	for _, j := range required {
		typ := reflect.TypeOf(j)
		if counts[typ] == 0 {
			t.Errorf("jobs.All missing %T", j)
		} else if counts[typ] > 1 {
			t.Errorf("jobs.All contains %d entries for %T, want 1", counts[typ], j)
		}
	}
}

func TestAutomationJobSchedules(t *testing.T) {
	commandNames := make([]string, 0, len(commands.All))
	for _, cmd := range commands.All {
		commandNames = append(commandNames, cmd.Name())
	}

	s := schedule.New(schedule.Config{
		Commands: commandNames,
	})

	commands.Schedule(context.Background(), s)

	if err := s.Check(); err != nil {
		t.Fatalf("schedule check failed: %v", err)
	}

	tasksByName := make(map[string]schedule.TaskInfo, len(s.Tasks()))
	taskCounts := make(map[string]int, len(s.Tasks()))
	for _, task := range s.Tasks() {
		tasksByName[task.Name] = task
		taskCounts[task.Name]++
	}

	expected := []struct {
		name       string
		expression string
	}{
		{
			name:       "jobs.CloseAbandonedConversationsJob",
			expression: "*/10 * * * *",
		},
		{
			name:       "jobs.RecoverStuckOutboundMessagesJob",
			expression: "* * * * *",
		},
		{
			name:       "jobs.ReconcileMissedAITurnsJob",
			expression: "* * * * *",
		},
	}

	for _, tc := range expected {
		if taskCounts[tc.name] != 1 {
			t.Fatalf("scheduled task %q count = %d, want 1", tc.name, taskCounts[tc.name])
		}

		task := tasksByName[tc.name]
		if task.Expression != tc.expression {
			t.Errorf("task %q expression = %q, want %q", tc.name, task.Expression, tc.expression)
		}
		if task.Command != "" {
			t.Errorf("task %q command = %q, want empty for queued job task", tc.name, task.Command)
		}
		if task.Repeat != 0 {
			t.Errorf("task %q repeat = %s, want 0", tc.name, task.Repeat)
		}
	}

	inactivityExpr := tasksByName["jobs.CloseAbandonedConversationsJob"].Expression
	recoveryExpr := tasksByName["jobs.RecoverStuckOutboundMessagesJob"].Expression
	reconcileExpr := tasksByName["jobs.ReconcileMissedAITurnsJob"].Expression
	if inactivityExpr == recoveryExpr || inactivityExpr == reconcileExpr {
		t.Errorf("inactivity schedule %q should differ from 1-minute recovery (%q) and reconciliation (%q) schedules",
			inactivityExpr, recoveryExpr, reconcileExpr)
	}
}
