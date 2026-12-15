package chatgptbrowseragent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"image"
	"image/png"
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

func TestMediaContractDecodesImageBeforeEmission(t *testing.T) {
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	scope := MediaScope{42, "agent", "work", "request"}
	for _, data := range [][]byte{encoded.Bytes(), encoded.Bytes()[:33]} {
		manifest := MediaManifest{scope, ImageInputV2, "image/png", len(data), sha256.Sum256(data)}
		var got bytes.Buffer
		err := manifest.Stream(t.Context(), scope, data, func(_ int, part []byte) error {
			_, writeErr := got.Write(part)
			return writeErr
		})
		if len(data) == encoded.Len() {
			if err != nil || !bytes.Equal(got.Bytes(), data) {
				t.Fatal("valid image did not round trip")
			}
		} else if err == nil || got.Len() != 0 {
			t.Fatal("truncated image emitted before validation")
		}
	}
}
