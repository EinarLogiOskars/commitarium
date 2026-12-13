package httpapi

import (
	"testing"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/execution"
	"github.com/EinarLogiOskars/commitarium/internal/feature"
	"github.com/EinarLogiOskars/commitarium/internal/project"
	"github.com/EinarLogiOskars/commitarium/internal/projectenvironment"
	"github.com/EinarLogiOskars/commitarium/internal/validation"
)

// The coordinator alone decides which attention items notify, so every
// client agrees (THIN_CLIENT_PLAN.md, T3 slice 3). Each kind carries its
// category with it; quiet kinds carry none.
func TestAttentionKindsCarryTheirNotification(t *testing.T) {
	now := time.Date(2026, time.December, 13, 12, 0, 0, 0, time.UTC)
	base := attentionItem{ProjectID: "prj_one", FeatureID: "fea_one", FeatureTitle: "Ship it", Actionable: true}
	run := func(wait execution.RunWaitKind, reason string) execution.Run {
		return execution.Run{ID: "run_one", WaitKind: wait, Reason: reason, UpdatedAt: now}
	}
	environment := func(status projectenvironment.Status) projectenvironment.Request {
		return projectenvironment.Request{ID: "env_one", Status: status, UpdatedAt: now}
	}
	validated := func(status validation.Status) attentionItem {
		item, ok := validationAttention(base, []validation.Job{{ID: "job_one", Status: status, UpdatedAt: now}})
		if !ok {
			t.Fatalf("no item for validation %s", status)
		}
		return item
	}
	cases := []struct {
		item   attentionItem
		kind   string
		notify string
	}{
		{runWaitAttention(base, run(execution.RunWaitKindClarification, "")), "clarification", "attention"},
		{runWaitAttention(base, run(execution.RunWaitKindPhaseCheckpoint, "")), "phase_checkpoint", "attention"},
		{runWaitAttention(base, run(execution.RunWaitKindPhaseCheckpoint, "Planned; implements once X has merged.")), "implementation_held", ""},
		{runWaitAttention(base, run(execution.RunWaitKindRoundCap, "")), "round_cap", "attention"},
		{runWaitAttention(base, run(execution.RunWaitKindBlocker, "")), "blocker", "attention"},
		{runWaitAttention(base, run(execution.RunWaitKindMergeGate, "")), "merge_approval", "attention"},
		{runWaitAttention(base, run(execution.RunWaitKindMergeGate, "Waiting to merge: 2nd in line")), "merge_queued", ""},
		{runWaitAttention(base, run(execution.RunWaitKindPaused, "")), "paused", ""},
		{environmentAttention(base, environment(projectenvironment.StatusRequested)), "environment_approval", "attention"},
		{environmentAttention(base, environment(projectenvironment.StatusApproved)), "environment_provisioning", ""},
		{environmentAttention(base, environment(projectenvironment.StatusProvisioning)), "environment_provisioning", ""},
		{environmentAttention(base, environment(projectenvironment.StatusFailed)), "environment_failed", "failure"},
		{validated(validation.StatusPending), "validation_pending", ""},
		{validated(validation.StatusRunning), "validation_running", ""},
		{validated(validation.StatusFailed), "validation_failed", "failure"},
	}
	for _, tc := range cases {
		if tc.item.Kind != tc.kind || tc.item.Notify != tc.notify {
			t.Errorf("%s: got kind %q notify %q, want notify %q", tc.kind, tc.item.Kind, tc.item.Notify, tc.notify)
		}
	}
}

// The kinds decided across the whole attention read carry their category
// too: a failed run, a merge done by itself, and recovery that ran out,
// which needs the user.
func TestAttentionNotifiesFailuresMergesAndExhaustedRecovery(t *testing.T) {
	now := time.Date(2026, time.December, 13, 12, 0, 0, 0, time.UTC)
	collect := func(t *testing.T, current feature.Feature, executions ExecutionService) attentionItem {
		t.Helper()
		api := &API{
			projects:  &recordingProjectService{listResult: []project.Project{{ID: "prj_one", Name: "One"}}},
			features:  &recordingFeatureService{listResult: []feature.Feature{current}},
			execution: executions,
			now:       func() time.Time { return now },
		}
		items, _, err := api.collectAttention(t.Context())
		if err != nil {
			t.Fatalf("collect attention: %v", err)
		}
		if len(items) != 1 {
			t.Fatalf("items = %+v", items)
		}
		return items[0]
	}
	implementing := feature.Feature{ID: "fea_one", ProjectID: "prj_one", Title: "Ship it", State: feature.StateImplementing}

	t.Run("run failed", func(t *testing.T) {
		item := collect(t, implementing, &recordingExecutionService{runs: []execution.Run{{
			ID: "run_one", FeatureID: "fea_one", Status: execution.RunStatusFailed, StartedAt: now, UpdatedAt: now,
		}}})
		if item.Kind != "run_failed" || item.Notify != "failure" {
			t.Fatalf("item = %+v", item)
		}
	})
	t.Run("merged by itself", func(t *testing.T) {
		merged := implementing
		merged.State = feature.StateCompleted
		merged.MergePolicy = project.MergePolicyAutoAfterGates
		item := collect(t, merged, &recordingExecutionService{})
		if item.Kind != "auto_merge_completed" || item.Notify != "auto_merge" {
			t.Fatalf("item = %+v", item)
		}
	})
	t.Run("recovery exhausted", func(t *testing.T) {
		item := collect(t, implementing, &blockedExecutions{
			recordingExecutionService: &recordingExecutionService{runs: []execution.Run{{
				ID: "run_one", FeatureID: "fea_one", Status: execution.RunStatusWaitingForUser,
				WaitKind: execution.RunWaitKindBlocker, StartedAt: now, UpdatedAt: now,
			}}},
			blocker:    execution.Blocker{RunID: "run_one", Kind: execution.BlockerCheck, Fingerprint: "fp1"},
			recoveries: []execution.Recovery{{How: execution.RecoveryFreshConversation, Fingerprint: "fp1"}},
		})
		if item.Kind != "recovery_exhausted" || item.Notify != "attention" || !item.Actionable {
			t.Fatalf("item = %+v", item)
		}
	})
}
