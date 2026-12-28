package service

import (
	"testing"

	oapv1 "github.com/mohsalsaleem/OpenAppPlatform/gen/oap/v1"
)

func (r *rig) change(t *testing.T, in *oapv1.Intent) *oapv1.Outcome {
	t.Helper()
	p, err := r.svc.Propose(ctx, Owner, &oapv1.ProposeRequest{Intent: in})
	if err != nil {
		t.Fatal(err)
	}
	a, err := r.svc.Apply(ctx, Owner, &oapv1.ApplyRequest{ProposalId: p.Proposal.Id})
	if err != nil {
		t.Fatal(err)
	}
	events := r.await(t, a.OperationId)
	return events[len(events)-1].GetOutcome()
}

func TestStopAndResume(t *testing.T) {
	r := newRig(t)
	r.create(t)
	for _, n := range []int32{0, 1} {
		o := r.change(t, scale("site", n))
		if o.Status != oapv1.OutcomeStatus_OUTCOME_STATUS_ACHIEVED {
			t.Fatal(o)
		}
		cfg, _, err := r.edge.Config(ctx)
		if err != nil || len(cfg.Members) != int(n) || len(r.runtime.Running()) != int(n) {
			t.Fatal(cfg, err)
		}
		w, err := r.svc.world(ctx)
		if err != nil {
			t.Fatal(err)
		}
		c := w.Applications[0].Components[0]
		if !c.Converged || (n == 0) != (c.Health.Status == oapv1.HealthStatus_HEALTH_STATUS_STOPPED) {
			t.Fatal(c)
		}
		e, err := r.svc.Explain(ctx, Owner, &oapv1.ExplainRequest{Application: "site"})
		if err != nil || len(e.Gaps) > 0 {
			t.Fatal(e, err)
		}
	}
}

func removal(app string, volumes ...string) *oapv1.Intent {
	return &oapv1.Intent{Application: app, Change: &oapv1.Intent_Remove{Remove: &oapv1.Remove{DeleteVolumes: volumes}}}
}

func TestRemovalScopeAndRecreation(t *testing.T) {
	r := newRig(t)
	r.create(t)
	agent := Caller{Agent: "claude", Apps: []string{"site"}}
	propose := func(in *oapv1.Intent) *oapv1.Proposal {
		p, err := r.svc.Propose(ctx, agent, &oapv1.ProposeRequest{Intent: in})
		if err != nil {
			t.Fatal(err)
		}
		return p.Proposal
	}
	if _, err := r.svc.Propose(ctx, agent, &oapv1.ProposeRequest{Intent: removal("other")}); code(err) != PermissionDenied {
		t.Fatal(err)
	}
	if _, err := r.svc.Propose(ctx, agent, &oapv1.ProposeRequest{Intent: removal("site", "web/nonexistent")}); code(err) != InvalidArgument {
		t.Fatal(err)
	}
	stale := propose(removal("site"))
	if _, err := r.svc.Apply(ctx, agent, &oapv1.ApplyRequest{ProposalId: stale.Id}); code(err) != PermissionDenied {
		t.Fatal(err)
	}
	if out := r.change(t, removal("site")); out.Status != oapv1.OutcomeStatus_OUTCOME_STATUS_ACHIEVED {
		t.Fatal(out)
	}
	w, err := r.svc.world(ctx)
	if err != nil || len(w.Applications) != 0 {
		t.Fatal(w, err)
	}
	r.create(t)
	if _, err := r.svc.Apply(ctx, Owner, &oapv1.ApplyRequest{ProposalId: stale.Id}); code(err) != FailedPrecondition {
		t.Fatal(err)
	}
}

func TestVolumeRemovalNeedsOwner(t *testing.T) {
	r := newRig(t)
	in := patch(t, "site", `{"components":{"web":{"kind":"worker","image":"example:1","volumes":{"data":"/data","other":"/other"}}}}`)
	if o := r.change(t, in); o.Status != oapv1.OutcomeStatus_OUTCOME_STATUS_ACHIEVED {
		t.Fatal(o)
	}
	r.change(t, scale("site", 0))
	agent := Caller{Agent: "claude", Apps: []string{"site"}}
	p, err := r.svc.Propose(ctx, agent, &oapv1.ProposeRequest{Intent: removal("site", "web/data")})
	if err != nil {
		t.Fatal(err)
	}
	if p.Proposal.Risk != oapv1.Risk_RISK_IRREVERSIBLE || p.Proposal.Verdict != oapv1.Verdict_VERDICT_NEEDS_APPROVAL {
		t.Fatal(p)
	}
	req := &oapv1.ApplyRequest{ProposalId: p.Proposal.Id}
	if _, err := r.svc.Apply(ctx, agent, req); code(err) != PermissionDenied {
		t.Fatal(err)
	}
	a, err := r.svc.Apply(ctx, Owner, req)
	if err != nil {
		t.Fatal(err)
	}
	events := r.await(t, a.OperationId)
	if o := events[len(events)-1].GetOutcome(); o.Status != oapv1.OutcomeStatus_OUTCOME_STATUS_ACHIEVED || r.runtime.Deletes != 1 {
		t.Fatal(o, r.runtime.Deletes)
	}
}

func TestFailedCreateRecovery(t *testing.T) {
	r := newRig(t)
	r.runtime.Unhealthy["web"] = true
	o := r.change(t, patch(t, "site", siteJSON))
	if o.Status != oapv1.OutcomeStatus_OUTCOME_STATUS_NOT_ACHIEVED || len(o.Next) != 1 || o.Next[0].GetRemove().GetExpectedSpecHash() == "" {
		t.Fatal(o)
	}
	if r.runtime.Deletes != 0 {
		t.Fatal("automatic deletion")
	}
	if _, _, err := r.desired.Get(ctx, "site"); err != nil {
		t.Fatal(err)
	}
	if out := r.change(t, o.Next[0]); out.Status != oapv1.OutcomeStatus_OUTCOME_STATUS_ACHIEVED {
		t.Fatal(out)
	}
	delete(r.runtime.Unhealthy, "web")
	r.create(t)
	if _, err := r.svc.Propose(ctx, Owner, &oapv1.ProposeRequest{Intent: o.Next[0]}); code(err) != InvalidArgument {
		t.Fatal("cleanup accepted against a recreated app", err)
	}
	r.change(t, scale("site", 2))
	if _, err := r.svc.Propose(ctx, Owner, &oapv1.ProposeRequest{Intent: o.Next[0]}); code(err) != InvalidArgument {
		t.Fatal("stale cleanup accepted", err)
	}
	r.runtime.Unhealthy["web"] = true
	failed := r.change(t, patch(t, "site", `{"components":{"web":{"image":"reg/site:bad"}}}`))
	if failed.Status != oapv1.OutcomeStatus_OUTCOME_STATUS_NOT_ACHIEVED || len(failed.Next) != 0 {
		t.Fatal(failed)
	}
}

func TestRestartAfterRemovalCommit(t *testing.T) {
	r := newRig(t)
	r.create(t)
	p, err := r.svc.Propose(ctx, Owner, &oapv1.ProposeRequest{Intent: removal("site")})
	if err != nil {
		t.Fatal(err)
	}
	id := opID(p.Proposal.Id)
	op, err := r.svc.operation(ctx, id, p.Proposal, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.svc.append(ctx, KindApply, id, &oapv1.JournalEntry{Id: "apply_remove", ParentId: p.Proposal.Id, Kind: oapv1.EntryKind_ENTRY_KIND_APPLY, Detail: &oapv1.JournalEntry_OperationId{OperationId: id}}); err != nil {
		t.Fatal(err)
	}
	if err := r.svc.Executor.Run(ctx, op); err != nil {
		t.Fatal(err)
	}
	// Simulate losing the process after committing the deletion but before
	// writing the operation outcome. Only Git history has the original spec.
	r.svc = r.service()
	if err := r.svc.Start(ctx); err != nil {
		t.Fatal(err)
	}
	events := r.await(t, id)
	if o := events[len(events)-1].GetOutcome(); o.Status != oapv1.OutcomeStatus_OUTCOME_STATUS_ACHIEVED {
		t.Fatal(o)
	}
	if r.desired.Commits != 2 {
		t.Fatal(r.desired.Commits)
	}
}
