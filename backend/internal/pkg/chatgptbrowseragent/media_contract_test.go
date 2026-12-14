package chatgptbrowseragent

import (
	"context"
	"crypto/sha256"
	"errors"
	"testing"
)

func TestMediaContract(t *testing.T) {
	data := make([]byte, maxMediaChunk+1)
	copy(data, "%PDF-1.7")
	scope := MediaScope{42, "agent", "work", "request"}
	m := MediaManifest{scope, FileUploadV2, "application/pdf", len(data), sha256.Sum256(data)}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	calls := 0
	err := m.Stream(ctx, scope, data, func(offset int, chunk []byte) error {
		calls++
		if offset != 0 || len(chunk) != maxMediaChunk {
			t.Fatal("bad chunk")
		}
		cancel()
		return nil
	})
	if !errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatal("cancellation lost")
	}
	for _, mutate := range []func(*MediaManifest){
		func(x *MediaManifest) { x.Scope.Account++ },
		func(x *MediaManifest) { x.Scope.Profile = "other" },
		func(x *MediaManifest) { x.Digest[0]++ },
		func(x *MediaManifest) { x.Size = maxMediaBytes + 1 },
		func(x *MediaManifest) { x.MIME = "image/png" },
		func(x *MediaManifest) { x.Operation = ToolV2 },
	} {
		bad := m
		mutate(&bad)
		if bad.Stream(t.Context(), scope, data, func(int, []byte) error { t.Fatal("bad media emitted"); return nil }) == nil {
			t.Fatal("invalid manifest accepted")
		}
	}
}
