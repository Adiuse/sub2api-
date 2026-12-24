package dotconnector

import (
	"errors"
	"testing"
)

func testPage(b Binding, after string, more bool, items ...FeedItem) FeedPage {
	next := after
	if len(items) > 0 {
		next = items[len(items)-1].ID
	}
	return FeedPage{Scope: b.Scope, Generation: b.Generation, After: after, Next: next, More: more, Items: items}
}
func TestFeedPartsAndCounterexamples(t *testing.T) {
	b := fixtureBinding()
	p1 := testPage(b, "", true, FeedItem{ID: "m", Role: Owner}, FeedItem{ID: "r1", Role: Dot, ReplyTo: "m", Text: "part one"})
	p2 := testPage(b, "r1", false, FeedItem{ID: "other", Role: Owner}, FeedItem{ID: "r2", Role: Dot, ReplyTo: "m", Text: "part two", Attachments: []string{"f"}}, FeedItem{ID: "r3", Role: Dot, ReplyTo: "other"})
	got, err := ReplyParts(b, "m", p1, p2)
	if err != nil || len(got) != 2 || got[1].ID != "r2" {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err = ReplyParts(b, "m", p1); !errors.Is(err, ErrGap) {
		t.Fatal(err)
	}
	bad := p2
	bad.Scope.RoomID = "other"
	if _, err = ReplyParts(b, "m", p1, bad); !errors.Is(err, ErrEvidence) {
		t.Fatal(err)
	}
	bad = p2
	bad.Gap = true
	if _, err = ReplyParts(b, "m", p1, bad); !errors.Is(err, ErrGap) {
		t.Fatal(err)
	}
	bad = p2
	bad.Next = "bad"
	if err = ValidatePage(b, "r1", bad); !errors.Is(err, ErrGap) {
		t.Fatal(err)
	}
	bad = testPage(b, "r1", false, FeedItem{ID: "m", Role: Owner})
	if _, err = ReplyParts(b, "m", p1, bad); !errors.Is(err, ErrGap) {
		t.Fatal(err)
	}
	bad = testPage(b, "r1", false, FeedItem{ID: "r2", Role: "unknown"})
	if err = ValidatePage(b, "r1", bad); !errors.Is(err, ErrEvidence) {
		t.Fatal(err)
	}
}
