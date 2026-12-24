package dotconnector

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"strings"
	"testing"
)

type attachmentReaderFunc func(context.Context, AttachmentDescriptor) (io.ReadCloser, error)

func (f attachmentReaderFunc) OpenAttachment(ctx context.Context, d AttachmentDescriptor) (io.ReadCloser, error) {
	return f(ctx, d)
}
func TestAttachmentScopeAndContentCounterexamples(t *testing.T) {
	b := fixtureBinding()
	data := []byte("synthetic text")
	d := AttachmentDescriptor{Scope: b.Scope, Generation: b.Generation, MessageID: "m", AttachmentID: "f", Name: "fixture.txt", MIME: "text/plain", Size: len(data), Digest: sha256.Sum256(data)}
	if err := ValidateAttachmentContent(t.Context(), b, d, data); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*AttachmentDescriptor){
		func(x *AttachmentDescriptor) { x.Scope.AccountID++ }, func(x *AttachmentDescriptor) { x.Scope.RoomID = "other" },
		func(x *AttachmentDescriptor) { x.Generation = "stale" }, func(x *AttachmentDescriptor) { x.Name = "../escape" },
		func(x *AttachmentDescriptor) { x.Name = "x\\y" }, func(x *AttachmentDescriptor) { x.Name = "x\n" }, func(x *AttachmentDescriptor) { x.MIME = "application/pdf" },
		func(x *AttachmentDescriptor) { x.Size = maxDotAttachmentBytes + 1 }, func(x *AttachmentDescriptor) { x.Digest[0] ^= 1 },
	} {
		bad := d
		change(&bad)
		if err := ValidateAttachmentContent(t.Context(), b, bad, data); err == nil {
			t.Fatalf("invalid descriptor admitted %+v", bad)
		}
	}
	r := &testResolver{binding: b}
	c, _ := NewCoordinator(r, &memoryLedger{r: map[string]Record{}}, &testTransport{})
	calls := 0
	reader := attachmentReaderFunc(func(context.Context, AttachmentDescriptor) (io.ReadCloser, error) {
		calls++
		return io.NopCloser(strings.NewReader(string(data))), nil
	})
	bad := d
	bad.Scope.RoomID = "other"
	if _, err := c.ReceiveAttachment(t.Context(), fixtureTarget(b), bad, reader); err == nil || calls != 0 {
		t.Fatal("cross-room I/O", err, calls)
	}
	got, err := c.ReceiveAttachment(t.Context(), fixtureTarget(b), d, reader)
	if err != nil || string(got) != string(data) {
		t.Fatal(got, err)
	}
	oversized := attachmentReaderFunc(func(context.Context, AttachmentDescriptor) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader(string(data) + "x")), nil
	})
	if got, err := c.ReceiveAttachment(t.Context(), fixtureTarget(b), d, oversized); err == nil || got != nil {
		t.Fatal("oversized bytes delivered", got, err)
	}
	revoked := attachmentReaderFunc(func(context.Context, AttachmentDescriptor) (io.ReadCloser, error) {
		r.deny = true
		return io.NopCloser(strings.NewReader(string(data))), nil
	})
	if got, err := c.ReceiveAttachment(t.Context(), fixtureTarget(b), d, revoked); !errors.Is(err, ErrScope) || got != nil {
		t.Fatal("revoked bytes delivered", got, err)
	}
}
