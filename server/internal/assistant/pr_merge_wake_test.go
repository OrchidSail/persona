package assistant

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/repository"
	"github.com/nwverse/persona/server/internal/prompts"
)

func pendingPRMerged(s *Service, id, url string) (superviseSignal, bool) {
	b := &s.supervise
	b.mu.Lock()
	defer b.mu.Unlock()
	g, ok := b.pending[(superviseSignal{Todo: id, Kind: sigPRMerged, PRURL: url}).id()]
	return g, ok
}

func TestGoldenPRMergedWakeLanguages(t *testing.T) {
	const pr1 = "https://github.com/example/app/pull/42"
	const pr2 = "https://github.com/example/app/pull/41"
	for _, locale := range []string{"zh-Hans", "en", "ja"} {
		single := prompts.RenderPRMergedWake(prompts.PRMergedWake{
			Language: answerLanguage(locale),
			PRURL:    pr1,
		})
		if !strings.Contains(single, pr1) || !strings.Contains(single, "done_when") || !strings.Contains(single, "task_review(accepted)") {
			t.Fatalf("%s single PR wake lost key guidance: %s", locale, single)
		}
		golden(t, "pr_merged_wake.single."+locale, single)

		multi := prompts.RenderPRMergedWake(prompts.PRMergedWake{
			Language: answerLanguage(locale),
			PRURL:    pr1,
			OtherPRs: []string{pr2},
		})
		if !strings.Contains(multi, pr1) || !strings.Contains(multi, pr2) {
			t.Fatalf("%s multi PR wake lost PR URLs: %s", locale, multi)
		}
		golden(t, "pr_merged_wake.multi."+locale, multi)

		concernSingle := prompts.RenderPRMergedWake(prompts.PRMergedWake{
			Language: answerLanguage(locale),
			PRURL:    pr1,
			Concern:  true,
		})
		if !strings.Contains(concernSingle, pr1) || !strings.Contains(concernSingle, "concern_report") {
			t.Fatalf("%s concern single PR wake lost key guidance: %s", locale, concernSingle)
		}
		for _, forbidden := range []string{"task_review", "todo_complete", "done_when"} {
			if strings.Contains(concernSingle, forbidden) {
				t.Fatalf("%s concern PR wake must not mention %q: %s", locale, forbidden, concernSingle)
			}
		}
		golden(t, "pr_merged_wake.concern."+locale, concernSingle)

		concernMulti := prompts.RenderPRMergedWake(prompts.PRMergedWake{
			Language: answerLanguage(locale),
			PRURL:    pr1,
			OtherPRs: []string{pr2},
			Concern:  true,
		})
		if !strings.Contains(concernMulti, pr1) || !strings.Contains(concernMulti, pr2) || !strings.Contains(concernMulti, "concern_report") {
			t.Fatalf("%s concern multi PR wake lost PR URLs or concern_report: %s", locale, concernMulti)
		}
		golden(t, "pr_merged_wake.concern_multi."+locale, concernMulti)
	}
}

func TestPRMergedWakeUnparkedOpenTaskTransition(t *testing.T) {
	st := &memStore{}
	s, f, task := newPRConflictTask(t, st)
	ctx := context.Background()
	now := time.Now()

	// Observe open first, then transition to merged.
	forge := &statusForge{status: TodoPRStatus{State: "open", HeadOID: "head-a", Checks: "success"}}
	s.deploy.forge = forge
	s.sweepPRStatuses(ctx, now)
	if _, ok := pendingPRMerged(s, task.ID, task.PRURL); ok {
		t.Fatal("open PR prematurely queued pr_merged wake")
	}

	beforeState := todoNow(s, task.ID).Supervision.State
	forge.status.State = "merged"
	s.sweepPRStatuses(ctx, now.Add(deployRecheck))

	got := todoNow(s, task.ID)
	if got.DoneAt != nil {
		t.Fatal("merged PR blindly auto-closed the open task")
	}
	if got.Supervision.State != beforeState || got.Supervision.State == reviewPending {
		t.Fatalf("pr_merged mutated unparked supervision state %q -> %q", beforeState, got.Supervision.State)
	}
	if pendingReviewSignal(s, task.ID) {
		t.Fatal("unparked PR merge emitted sigReview instead of sigPRMerged")
	}
	g, ok := pendingPRMerged(s, task.ID, task.PRURL)
	if !ok {
		t.Fatal("unparked PR transition to merged did not queue sigPRMerged")
	}
	if !g.urgent() || !supervisionBatchImmediate(g) {
		t.Fatalf("sigPRMerged should be urgent and batch-immediate: %+v", g)
	}

	sendPendingPRConflicts(s)
	notices := f.notices()
	if len(notices) != 1 {
		t.Fatalf("got %d notices, want 1: %q", len(notices), notices)
	}
	for _, want := range []string{"signal=" + sigPRMerged, task.PRURL, "done_when", "task_review(accepted)"} {
		if !strings.Contains(notices[0], want) {
			t.Errorf("delivered pr_merged notice missing %q:\n%s", want, notices[0])
		}
	}

	// Durable marker persisted per (todo_id, pr_url, merged).
	var markers map[string]prMergeWakeMarker
	if found, err := st.Setting(ctx, prMergeWakesKey, &markers); err != nil || !found {
		t.Fatalf("expected persisted pr_merge_wakes marker: found=%v err=%v", found, err)
	}
	if _, ok := markers[prMergeWakeMarkerKey(task.ID, task.PRURL)]; !ok {
		t.Fatalf("missing canonical (todo_id, pr_url, merged) marker in %+v", markers)
	}
}

func TestPRMergedWakeUnparkedStageMergeAndNeedsUser(t *testing.T) {
	for _, mode := range []string{"stage_merge", "needs_user"} {
		t.Run(mode, func(t *testing.T) {
			st := &memStore{}
			s, f, task := newPRConflictTask(t, st)
			ctx := context.Background()
			switch mode {
			case "stage_merge":
				s.setTaskStage(ctx, task.ID, "merge", task.PRURL)
			case "needs_user":
				if _, _, err := s.updateSupervision(ctx, task.ID, func(v *Supervision) bool {
					v.State = reviewNeedsUser
					return true
				}); err != nil {
					t.Fatal(err)
				}
			}
			beforeState := todoNow(s, task.ID).Supervision.State
			s.deploy.forge = &statusForge{status: TodoPRStatus{State: "merged", HeadOID: "head-a"}}
			s.sweepPRStatuses(ctx, time.Now())

			got := todoNow(s, task.ID)
			if got.DoneAt != nil {
				t.Fatalf("%s: merged PR blindly closed the task", mode)
			}
			if got.Supervision.State != beforeState {
				t.Fatalf("%s: supervision state changed %q -> %q", mode, beforeState, got.Supervision.State)
			}
			if _, ok := pendingPRMerged(s, task.ID, task.PRURL); !ok {
				t.Fatalf("%s: did not queue sigPRMerged", mode)
			}
			sendPendingPRConflicts(s)
			if notices := f.notices(); len(notices) != 1 || !strings.Contains(notices[0], "signal="+sigPRMerged) {
				t.Fatalf("%s: expected 1 sigPRMerged notice, got %q", mode, notices)
			}
		})
	}
}

func TestPRMergedWakeMultiPRWaitsUntilAllDeliveryPRsTerminal(t *testing.T) {
	st := &todoReadyRepoStore{memStore: &memStore{}}
	s, f, task := newPRConflictTask(t, st)
	ctx := context.Background()
	now := time.Now()
	const pr1 = "https://github.com/example/app/pull/11"
	const pr2 = "https://github.com/example/app/pull/12"
	const refPR = "https://github.com/example/app/pull/99"

	s.setTaskStage(ctx, task.ID, "review", pr1)
	s.setTaskStage(ctx, task.ID, "review", pr2)
	st.setRepo(task.ID, repository.TaskSet{
		TodoID: task.ID,
		Repositories: []repository.TaskRepository{{
			Links: []repository.TaskLink{
				{Kind: "pull_request", CanonicalURL: pr1, Role: repository.LinkRoleDelivery},
				{Kind: "pull_request", CanonicalURL: pr2, Role: repository.LinkRoleDelivery},
				{Kind: "pull_request", CanonicalURL: refPR, Role: repository.LinkRoleReference},
			},
		}},
	})

	forge := &prsForge{byNumber: map[int]TodoPRStatus{
		11: {State: "open", HeadOID: "h11"},
		12: {State: "open", HeadOID: "h12"},
	}}
	s.deploy.forge = forge
	s.sweepPRStatuses(ctx, now)

	// PR 11 merges while delivery PR 12 is still open -> must NOT wake yet.
	forge.byNumber[11] = TodoPRStatus{State: "merged", HeadOID: "h11"}
	s.sweepPRStatuses(ctx, now.Add(deployRecheck))
	if _, ok := pendingPRMerged(s, task.ID, pr1); ok {
		t.Fatal("woke on PR 11 merge while delivery PR 12 was still open")
	}

	// PR 12 now merges (even though reference PR 99 is unobserved/open) -> wakes once naming both delivery PRs.
	forge.byNumber[12] = TodoPRStatus{State: "merged", HeadOID: "h12"}
	s.sweepPRStatuses(ctx, now.Add(2*deployRecheck))
	if _, ok := pendingPRMerged(s, task.ID, pr2); !ok {
		t.Fatal("did not queue sigPRMerged after last open delivery PR merged")
	}
	sendPendingPRConflicts(s)
	notices := f.notices()
	if len(notices) != 1 || !strings.Contains(notices[0], pr2) || !strings.Contains(notices[0], pr1) {
		t.Fatalf("multi-PR merge wake = %q; want 1 notice naming %s and %s", notices, pr2, pr1)
	}
}

func TestPRMergedWakeReferenceOnlyPRDoesNotWake(t *testing.T) {
	st := &todoReadyRepoStore{memStore: &memStore{}}
	s, _, task := newPRConflictTask(t, st)
	ctx := context.Background()
	now := time.Now()
	forge := &statusForge{status: TodoPRStatus{State: "open", HeadOID: "h1"}}
	s.deploy.forge = forge
	s.sweepPRStatuses(ctx, now)
	polled := forge.statusCalls
	if polled != 1 {
		t.Fatalf("delivery PR was polled %d times, want 1", polled)
	}
	st.setRepo(task.ID, repository.TaskSet{
		TodoID: task.ID,
		Repositories: []repository.TaskRepository{{
			Links: []repository.TaskLink{
				{Kind: "pull_request", CanonicalURL: task.PRURL, Role: repository.LinkRoleReference},
			},
		}},
	})
	forge.status.State = "merged"
	s.sweepPRStatuses(ctx, now.Add(deployRecheck))
	if forge.statusCalls != polled {
		t.Errorf("reference-role PR was still polled after its role changed")
	}
	// An already running poll can finish after the role edit.
	if err := s.applyPRStatus(ctx, task, TodoPRStatus{URL: task.PRURL, State: "merged", CheckedAt: now.Add(deployRecheck)}); err != nil {
		t.Fatal(err)
	}
	if cur := todoNow(s, task.ID); cur.Stage != "review" || cur.PRStatus == nil || cur.PRStatus.State != "open" {
		t.Errorf("reference-role PR observation changed delivery state: stage=%q, status=%+v", cur.Stage, cur.PRStatus)
	}
	if _, ok := pendingPRMerged(s, task.ID, task.PRURL); ok {
		t.Fatal("reference-role PR merge unexpectedly queued sigPRMerged")
	}
	if recorded, err := s.prMergeWakeRecorded(ctx, task.ID, task.PRURL); err != nil || recorded {
		t.Fatalf("reference-role PR merge left a durable wake marker: recorded=%v err=%v", recorded, err)
	}
}

func TestPRMergedWakePreservesParkedTasksAndUnrelatedParks(t *testing.T) {
	t.Run("merge park uses sigReview without duplicate sigPRMerged", func(t *testing.T) {
		s, _, task := newPRConflictTask(t, &memStore{})
		ctx := context.Background()
		if _, err := reviewErr(s, task.ID, mergePark(task.PRURL)); err != nil {
			t.Fatal(err)
		}
		now := time.Now()
		forge := &statusForge{status: TodoPRStatus{State: "open", HeadOID: "h1"}}
		s.deploy.forge = forge
		s.sweepPRStatuses(ctx, now)
		forge.status.State = "merged"
		s.sweepPRStatuses(ctx, now.Add(deployRecheck))
		got := todoNow(s, task.ID)
		if got.Supervision.State != reviewPending || !slices.Equal(pendingKinds(s, task.ID), []string{sigReview}) {
			t.Fatalf("merge-parked task state=%q signals=%v, want reviewPending + [review]", got.Supervision.State, pendingKinds(s, task.ID))
		}
	})

	t.Run("unrelated active park stays parked and still hears the merge (#14049)", func(t *testing.T) {
		s, _, task := newPRConflictTask(t, &memStore{})
		ctx, now := context.Background(), time.Now()
		if _, err := reviewErr(s, task.ID, waitingPark()); err != nil {
			t.Fatal(err)
		}
		forge := &statusForge{status: TodoPRStatus{State: "open", HeadOID: "h1"}}
		s.deploy.forge = forge
		s.sweepPRStatuses(ctx, now)
		forge.status.State = "merged"
		s.sweepPRStatuses(ctx, now.Add(deployRecheck))
		got := todoNow(s, task.ID)
		if got.Supervision.State != reviewParked {
			t.Fatalf("unrelated park was ended: state=%q", got.Supervision.State)
		}
		if _, ok := pendingPRMerged(s, task.ID, task.PRURL); !ok || pendingReviewSignal(s, task.ID) {
			t.Fatalf("signals = %v; want one pr_merged and no review", pendingKinds(s, task.ID))
		}
	})

	t.Run("user_check task is excluded", func(t *testing.T) {
		s, _, task := newPRConflictTask(t, &memStore{})
		ctx, now := context.Background(), time.Now()
		if _, _, err := s.updateSupervision(ctx, task.ID, func(v *Supervision) bool {
			v.State = reviewUserCheck
			return true
		}); err != nil {
			t.Fatal(err)
		}
		forge := &statusForge{status: TodoPRStatus{State: "open", HeadOID: "h1"}}
		s.deploy.forge = forge
		s.sweepPRStatuses(ctx, now)
		forge.status.State = "merged"
		s.sweepPRStatuses(ctx, now.Add(deployRecheck))
		if _, ok := pendingPRMerged(s, task.ID, task.PRURL); ok {
			t.Fatal("user_check task unexpectedly queued sigPRMerged")
		}
	})
}

func TestPRMergedWakeIdempotentAcrossSweepsAndRestart(t *testing.T) {
	st := &memStore{}
	s1, f1, task := newPRConflictTask(t, st)
	ctx := context.Background()
	now := time.Now()
	const prURL = "https://github.com/example/app/pull/55"
	s1.setTaskStage(ctx, task.ID, "review", prURL)

	forge := &statusForge{status: TodoPRStatus{State: "open", HeadOID: "h55"}}
	s1.deploy.forge = forge
	s1.sweepPRStatuses(ctx, now)
	forge.status.State = "merged"
	s1.sweepPRStatuses(ctx, now.Add(deployRecheck))
	sendPendingPRConflicts(s1)
	if len(f1.notices()) != 1 || !strings.Contains(f1.notices()[0], "signal="+sigPRMerged) {
		t.Fatalf("initial merge wake failed: %q", f1.notices())
	}

	// Repeated sweep on the same service must not re-emit.
	s1.sweepPRStatuses(ctx, now.Add(2*deployRecheck))
	sendPendingPRConflicts(s1)
	if len(f1.notices()) != 1 {
		t.Fatalf("repeated sweep emitted duplicate wake: %q", f1.notices())
	}

	// Restart service sharing the same persisted store and reloaded open task -> still 0 new wakes.
	s2, f2 := newTodoReadyService(t, st)
	s2.superviseTimes = superviseTimings{gather: time.Hour, every: time.Hour, urgent: time.Hour}
	reloaded := todoNow(s1, task.ID)
	s2.todos.mu.Lock()
	s2.todos.loaded = true
	s2.todos.todos = map[string]*Todo{task.ID: &reloaded}
	s2.todos.mu.Unlock()
	s2.deploy.forge = &statusForge{status: TodoPRStatus{State: "merged", HeadOID: "h55"}}
	s2.sweepPRStatuses(ctx, now.Add(3*deployRecheck))
	sendPendingPRConflicts(s2)
	if len(f2.notices()) != 0 {
		t.Fatalf("restarted service re-emitted duplicate pr_merged wake: %q", f2.notices())
	}

	// Closing the task allows prunePRMergeWakes to clean up the stored marker.
	if _, err := s2.editTodo(ctx, task.ID, dbTodoDoneEdit(true)); err != nil {
		t.Fatal(err)
	}
	s2.prunePRMergeWakes(ctx)
	var markers map[string]prMergeWakeMarker
	if _, err := st.Setting(ctx, prMergeWakesKey, &markers); err != nil {
		t.Fatal(err)
	}
	if _, ok := markers[prMergeWakeMarkerKey(task.ID, prURL)]; ok {
		t.Fatalf("closed task marker was not pruned: %+v", markers)
	}
}

func TestConcernDirectPRMergedWake(t *testing.T) {
	t.Run("follows linked delivery PRs, wakes main with concern_report, never auto-closes, idempotent across sweeps and restart", func(t *testing.T) {
		st := &todoReadyRepoStore{memStore: &memStore{}}
		s1, f1 := newTodoReadyService(t, st)
		s1.superviseTimes = superviseTimings{gather: time.Hour, every: time.Hour, urgent: time.Hour}
		ctx := context.Background()
		now := time.Now()

		// Configure background supervisor to ensure concern wakes never route there.
		cfg := s1.settings(ctx)
		cfg.BackgroundSupervisor = "bg1"
		cfg.BackgroundSupervisorMachineID = cfg.MachineID
		if err := st.PutSetting(ctx, settingsKey, cfg); err != nil {
			t.Fatal(err)
		}

		concern := createOpenConcern(t, s1, "conv1", "Fix login crash on Android", "Wait for delivery PRs to merge")
		const pr1 = "https://github.com/example/app/pull/401"
		const pr2 = "https://github.com/example/app/pull/402"
		const refPR = "https://github.com/example/app/pull/499"
		st.setRepo(concern.ID, repository.TaskSet{
			TodoID: concern.ID,
			Repositories: []repository.TaskRepository{{
				Links: []repository.TaskLink{
					{Kind: "pull_request", CanonicalURL: pr1, Role: repository.LinkRoleDelivery},
					{Kind: "pull_request", CanonicalURL: pr2, Role: repository.LinkRoleDelivery},
					{Kind: "pull_request", CanonicalURL: refPR, Role: repository.LinkRoleReference},
				},
			}},
		})

		forge := &prsForge{byNumber: map[int]TodoPRStatus{
			401: {State: "open", HeadOID: "h401"},
			402: {State: "open", HeadOID: "h402"},
		}}
		s1.deploy.forge = forge
		s1.sweepPRStatuses(ctx, now)
		if _, ok := pendingPRMerged(s1, concern.ID, pr1); ok {
			t.Fatal("open PR prematurely queued pr_merged wake for concern")
		}

		// Merging only pr1 while pr2 is still open must NOT wake.
		forge.byNumber[401] = TodoPRStatus{State: "merged", HeadOID: "h401"}
		s1.sweepPRStatuses(ctx, now.Add(deployRecheck))
		if _, ok := pendingPRMerged(s1, concern.ID, pr1); ok {
			t.Fatal("woke concern when second delivery PR was still open")
		}

		// Merging pr2 completes all bound delivery PRs -> wakes main once with both PRs and concern_report.
		forge.byNumber[402] = TodoPRStatus{State: "merged", HeadOID: "h402"}
		s1.sweepPRStatuses(ctx, now.Add(2*deployRecheck))
		g, ok := pendingPRMerged(s1, concern.ID, pr2)
		if !ok {
			t.Fatal("merging last delivery PR did not queue sigPRMerged for concern")
		}
		if g.To != "conv1" {
			t.Fatalf("concern pr_merged target = %q, want conv1", g.To)
		}
		if got := todoNow(s1, concern.ID); got.DoneAt != nil {
			t.Fatal("concern was unexpectedly auto-closed on PR merge")
		}

		sendPendingPRConflicts(s1)
		if bg := sendsToConversation(f1, "bg1"); len(bg) != 0 {
			t.Fatalf("background supervisor unexpectedly received concern pr_merged wake: %q", bg)
		}
		notices := sendsToConversation(f1, "conv1")
		if len(notices) != 1 {
			t.Fatalf("main received %d concern pr_merged wakes, want 1: %q", len(notices), notices)
		}
		for _, want := range []string{"signal=" + sigPRMerged, pr1, pr2, "concern_report"} {
			if !strings.Contains(notices[0], want) {
				t.Errorf("concern pr_merged wake missing %q:\n%s", want, notices[0])
			}
		}
		for _, forbidden := range []string{"task_review", "todo_complete"} {
			if strings.Contains(notices[0], forbidden) {
				t.Errorf("concern pr_merged wake must not contain %q:\n%s", forbidden, notices[0])
			}
		}
		if got := todoNow(s1, concern.ID); got.DoneAt != nil {
			t.Fatal("concern was auto-closed during pr_merged delivery")
		}

		// Repeated sweep on the same service must not duplicate.
		s1.sweepPRStatuses(ctx, now.Add(4*deployRecheck))
		sendPendingPRConflicts(s1)
		if got := sendsToConversation(f1, "conv1"); len(got) != 1 {
			t.Fatalf("repeated sweep duplicated concern pr_merged wake: %d", len(got))
		}

		// Restarted service sharing the same persisted store must not duplicate.
		s2, f2 := newTodoReadyService(t, st)
		s2.superviseTimes = superviseTimings{gather: time.Hour, every: time.Hour, urgent: time.Hour}
		reloaded := todoNow(s1, concern.ID)
		s2.todos.mu.Lock()
		s2.todos.loaded = true
		s2.todos.todos = map[string]*Todo{concern.ID: &reloaded}
		s2.todos.mu.Unlock()
		s2.deploy.forge = forge
		s2.sweepPRStatuses(ctx, now.Add(5*deployRecheck))
		sendPendingPRConflicts(s2)
		if got := sendsToConversation(f2, "conv1"); len(got) != 0 {
			t.Fatalf("restarted service duplicated concern pr_merged wake: %q", got)
		}
	})

	t.Run("closed-unmerged sibling delivery PR does not wake concern", func(t *testing.T) {
		st := &todoReadyRepoStore{memStore: &memStore{}}
		s, _ := newTodoReadyService(t, st)
		s.superviseTimes = superviseTimings{gather: time.Hour, every: time.Hour, urgent: time.Hour}
		ctx := context.Background()
		now := time.Now()

		concern := createOpenConcern(t, s, "conv1", "Both delivery PRs must merge", "")
		const pr1 = "https://github.com/example/app/pull/405"
		const pr2 = "https://github.com/example/app/pull/406"
		st.setRepo(concern.ID, repository.TaskSet{
			TodoID: concern.ID,
			Repositories: []repository.TaskRepository{{
				Links: []repository.TaskLink{
					{Kind: "pull_request", CanonicalURL: pr1, Role: repository.LinkRoleDelivery},
					{Kind: "pull_request", CanonicalURL: pr2, Role: repository.LinkRoleDelivery},
				},
			}},
		})
		forge := &prsForge{byNumber: map[int]TodoPRStatus{
			405: {State: "open", HeadOID: "h405"},
			406: {State: "open", HeadOID: "h406"},
		}}
		s.deploy.forge = forge
		s.sweepPRStatuses(ctx, now)

		forge.byNumber[405] = TodoPRStatus{State: "merged", HeadOID: "h405"}
		forge.byNumber[406] = TodoPRStatus{State: "closed", HeadOID: "h406"}
		s.sweepPRStatuses(ctx, now.Add(deployRecheck))
		if _, ok := pendingPRMerged(s, concern.ID, pr1); ok {
			t.Fatal("concern woke when sibling delivery PR closed unmerged")
		}
	})

	t.Run("closed then reopened and merged without intervening open poll wakes concern", func(t *testing.T) {
		st := &todoReadyRepoStore{memStore: &memStore{}}
		s, f := newTodoReadyService(t, st)
		s.superviseTimes = superviseTimings{gather: time.Hour, every: time.Hour, urgent: time.Hour}
		ctx := context.Background()
		now := time.Now()

		concern := createOpenConcern(t, s, "conv1", "Reopened PR should wake concern", "")
		const pr1 = "https://github.com/example/app/pull/407"
		st.setRepo(concern.ID, repository.TaskSet{
			TodoID: concern.ID,
			Repositories: []repository.TaskRepository{{
				Links: []repository.TaskLink{{Kind: "pull_request", CanonicalURL: pr1, Role: repository.LinkRoleDelivery}},
			}},
		})
		// First observe the PR closed unmerged (no wake).
		s.followLinkedDeliveryPRs(ctx, now)
		if err := s.applyPRStatus(ctx, todoNow(s, concern.ID), TodoPRStatus{URL: pr1, State: "closed", HeadOID: "h407", CheckedAt: now}); err != nil {
			t.Fatal(err)
		}
		if _, ok := pendingPRMerged(s, concern.ID, pr1); ok {
			t.Fatal("closed unmerged PR unexpectedly woke concern")
		}

		// PR is reopened and merged before any poll observes it open -> direct closed -> merged observation must wake main.
		if err := s.applyPRStatus(ctx, todoNow(s, concern.ID), TodoPRStatus{URL: pr1, State: "merged", HeadOID: "h407b", CheckedAt: now.Add(time.Minute)}); err != nil {
			t.Fatal(err)
		}
		g, ok := pendingPRMerged(s, concern.ID, pr1)
		if !ok {
			t.Fatal("closed -> merged transition without intervening open poll failed to queue sigPRMerged for concern")
		}
		if g.To != "conv1" {
			t.Fatalf("concern wake target = %q, want conv1", g.To)
		}
		sendPendingPRConflicts(s)
		notices := sendsToConversation(f, "conv1")
		if len(notices) != 1 || !strings.Contains(notices[0], "signal="+sigPRMerged) || !strings.Contains(notices[0], "concern_report") {
			t.Fatalf("expected 1 concern pr_merged wake, got %q", notices)
		}

		// A subsequent merged -> merged observation must not re-wake (even if the concern is closed, pruned, and reopened).
		if err := s.applyPRStatus(ctx, todoNow(s, concern.ID), TodoPRStatus{URL: pr1, State: "merged", HeadOID: "h407b", CheckedAt: now.Add(2 * time.Minute)}); err != nil {
			t.Fatal(err)
		}
		sendPendingPRConflicts(s)
		if got := sendsToConversation(f, "conv1"); len(got) != 1 {
			t.Fatalf("redundant merged -> merged observation duplicated concern wake: %d", len(got))
		}
	})

	t.Run("unfinished part_of child blocks PR wake and avoids duplicate wake when child later completes", func(t *testing.T) {
		st := &todoReadyRepoStore{memStore: &memStore{}}
		s, f := newTodoReadyService(t, st)
		s.superviseTimes = superviseTimings{gather: time.Hour, every: time.Hour, urgent: time.Hour}
		ctx := context.Background()
		now := time.Now()

		concern := createOpenConcern(t, s, "conv1", "Ship end-to-end fix", "")
		child := createRequestAndPiece(t, s, "conv1", "Follow-up deploy verification", "", concern.ID, nil)
		const pr1 = "https://github.com/example/app/pull/411"
		st.setRepo(concern.ID, repository.TaskSet{
			TodoID: concern.ID,
			Repositories: []repository.TaskRepository{{
				Links: []repository.TaskLink{{Kind: "pull_request", CanonicalURL: pr1, Role: repository.LinkRoleDelivery}},
			}},
		})
		forge := &prsForge{byNumber: map[int]TodoPRStatus{
			411: {State: "open", HeadOID: "h411"},
		}}
		s.deploy.forge = forge
		s.sweepPRStatuses(ctx, now)

		// Direct delivery PR merges while part_of child is still open -> must NOT wake via Path B.
		forge.byNumber[411] = TodoPRStatus{State: "merged", HeadOID: "h411"}
		s.sweepPRStatuses(ctx, now.Add(deployRecheck))
		if _, ok := pendingPRMerged(s, concern.ID, pr1); ok {
			t.Fatal("concern woke on PR merge while part_of child was still open")
		}

		// Child now completes -> Path A wakes main once and marks the already-merged PR as covered.
		if _, err := s.editTodo(ctx, child.ID, dbTodoDoneEdit(true)); err != nil {
			t.Fatal(err)
		}
		sendPendingPRConflicts(s)
		notices := sendsToConversation(f, "conv1")
		if len(notices) != 1 || !strings.Contains(notices[0], "signal="+sigParentCloseout) {
			t.Fatalf("expected 1 parent_closeout wake after child finished, got %q", notices)
		}

		// Subsequent PR sweep must NOT emit a duplicate pr_merged wake for the same already-merged PR.
		s.sweepPRStatuses(ctx, now.Add(2*deployRecheck))
		sendPendingPRConflicts(s)
		if got := sendsToConversation(f, "conv1"); len(got) != 1 {
			t.Fatalf("PR sweep emitted duplicate wake after parent_closeout already woke concern: %q", got)
		}
	})

	t.Run("child completes first while PR still open, then later PR merge wakes main", func(t *testing.T) {
		st := &todoReadyRepoStore{memStore: &memStore{}}
		s, f := newTodoReadyService(t, st)
		s.superviseTimes = superviseTimings{gather: time.Hour, every: time.Hour, urgent: time.Hour}
		ctx := context.Background()
		now := time.Now()

		concern := createOpenConcern(t, s, "conv1", "Track PR after child done", "")
		child := createRequestAndPiece(t, s, "conv1", "Prep work", "", concern.ID, nil)
		const pr1 = "https://github.com/example/app/pull/412"
		st.setRepo(concern.ID, repository.TaskSet{
			TodoID: concern.ID,
			Repositories: []repository.TaskRepository{{
				Links: []repository.TaskLink{{Kind: "pull_request", CanonicalURL: pr1, Role: repository.LinkRoleDelivery}},
			}},
		})
		forge := &prsForge{byNumber: map[int]TodoPRStatus{
			412: {State: "open", HeadOID: "h412"},
		}}
		s.deploy.forge = forge
		s.sweepPRStatuses(ctx, now)

		// Child completes first -> Path A wakes main while pr1 is still open.
		if _, err := s.editTodo(ctx, child.ID, dbTodoDoneEdit(true)); err != nil {
			t.Fatal(err)
		}
		sendPendingPRConflicts(s)
		if got := sendsToConversation(f, "conv1"); len(got) != 1 || !strings.Contains(got[0], "signal="+sigParentCloseout) {
			t.Fatalf("expected 1 parent_closeout wake, got %q", got)
		}

		// Later pr1 transitions open -> merged -> Path B wakes main for the newly merged PR.
		forge.byNumber[412] = TodoPRStatus{State: "merged", HeadOID: "h412"}
		s.sweepPRStatuses(ctx, now.Add(deployRecheck))
		sendPendingPRConflicts(s)
		notices := sendsToConversation(f, "conv1")
		if len(notices) != 2 || !strings.Contains(notices[1], "signal="+sigPRMerged) || !strings.Contains(notices[1], "concern_report") {
			t.Fatalf("expected second pr_merged wake after later PR merge, got %q", notices)
		}
	})
}
