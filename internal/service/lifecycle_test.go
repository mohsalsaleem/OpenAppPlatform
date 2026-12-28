package service

import (
	oapv1 "github.com/mohsalsaleem/OpenAppPlatform/gen/oap/v1"
	"testing"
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
