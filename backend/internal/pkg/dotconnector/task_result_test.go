package dotconnector

import (
	"context"
	"errors"
	"testing"
)

type taskResultFunc func(context.Context, Scope, string, string, string, string) (TaskResultEvidence, error)

func (f taskResultFunc) ReadTaskResult(ctx context.Context, s Scope, g, r, t, e string) (TaskResultEvidence, error) {
	return f(ctx, s, g, r, t, e)
}
func TestTaskResultRequiresTerminalCorrelatedEvidence(t *testing.T) {
	b := fixtureBinding()
	l := &memoryLedger{r: map[string]Record{}}
	tr := &testTransport{send: func(b Binding, id string) (SendReceipt, error) {
		return SendReceipt{Scope: b.Scope, Generation: b.Generation, RequestID: id, MessageID: "owner-message", TaskID: "task"}, nil
	},
		read: func(b Binding, r Record) (Snapshot, error) {
			return Snapshot{Scope: b.Scope, Generation: b.Generation, RequestID: r.RequestID, MessageID: r.MessageID, TaskID: r.TaskID, EvidenceRef: "result", State: Completed}, nil
		}}
	c, _ := NewCoordinator(&testResolver{binding: b}, l, tr)
	target := fixtureTarget(b)
	if _, err := c.Submit(t.Context(), target, "request", "synthetic"); err != nil {
		t.Fatal(err)
	}
	calls := 0
	result := TaskResultEvidence{Scope: b.Scope, Generation: b.Generation, RequestID: "request", MessageID: "owner-message", TaskID: "task", EvidenceRef: "result", Pages: []FeedPage{testPage(b, "", false, FeedItem{ID: "part", Role: Dot, ReplyTo: "owner-message", Text: "synthetic result"})}}
	reader := taskResultFunc(func(context.Context, Scope, string, string, string, string) (TaskResultEvidence, error) {
		calls++
		return result, nil
	})
	if _, err := c.ReadTaskResult(t.Context(), target, "request", reader); !errors.Is(err, ErrEvidence) || calls != 0 {
		t.Fatal("nonterminal result accessed", err)
	}
	if _, err := c.Refresh(t.Context(), target, "request"); err != nil {
		t.Fatal(err)
	}
	parts, err := c.ReadTaskResult(t.Context(), target, "request", reader)
	if err != nil || len(parts) != 1 || parts[0].ID != "part" {
		t.Fatal(parts, err)
	}
	result.TaskID = "other"
	if got, err := c.ReadTaskResult(t.Context(), target, "request", reader); !errors.Is(err, ErrEvidence) || got != nil {
		t.Fatal("forged task result", got, err)
	}
	result.TaskID = "task"
	result.Pages[0].Items[0].ReplyTo = "other"
	if got, err := c.ReadTaskResult(t.Context(), target, "request", reader); !errors.Is(err, ErrEvidence) || got != nil {
		t.Fatal("unrelated task result", got, err)
	}
}
