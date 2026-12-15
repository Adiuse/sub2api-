package chatgptbrowseragent

import (
	"crypto/sha256"
	"encoding/json"
	"testing"
)

func TestBoundMediaTurn(t *testing.T) {
	t.Setenv("BROWSER_AGENT_MEDIA_V2", "true")
	scope := MediaScope{42, "agent", "work", "123e4567-e89b-12d3-a456-426614174000"}
	data := []byte("hello")
	turn := MediaTurn{Model: "gpt-test", Payload: validContractV1Conversation(), Files: []MediaFile{{
		Name: "test.txt", Data: data,
		Manifest: MediaManifest{Operation: FileUploadV2, MIME: "text/plain", Size: len(data), Digest: sha256.Sum256(data)},
	}}}
	raw, err := json.Marshal(turn)
	if err != nil {
		t.Fatal(err)
	}
	bound, err := BindMediaTurn(raw, scope)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := BindMediaTurn(bound, scope); err == nil {
		t.Fatal("accepted pre-bound payload")
	}
	if _, err := validateMediaTurn(t.Context(), bound, scope); err != nil {
		t.Fatal(err)
	}
	wrong := scope
	wrong.Account++
	if _, err := validateMediaTurn(t.Context(), bound, wrong); err == nil {
		t.Fatal("wrong account accepted")
	}
	for _, mutate := range []func(*MediaTurn){
		func(x *MediaTurn) { x.Model = "other" },
		func(x *MediaTurn) { x.Files[0].Name = "../file" },
		func(x *MediaTurn) { x.Files[0].Manifest.Digest[0]++ },
		func(x *MediaTurn) { x.Files[0].Manifest.Operation = ImageOutputV2 },
		func(x *MediaTurn) { x.Parts = []MediaPart{{Index: 0}} },
	} {
		var bad MediaTurn
		if err := json.Unmarshal(bound, &bad); err != nil {
			t.Fatal(err)
		}
		mutate(&bad)
		body, err := json.Marshal(bad)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := validateMediaTurn(t.Context(), body, scope); err == nil {
			t.Fatal("malformed media admitted")
		}
	}
	t.Setenv("BROWSER_AGENT_MEDIA_V2", "false")
	if _, err := validateMediaTurn(t.Context(), bound, scope); err == nil {
		t.Fatal("media admitted by v1 peer")
	}
}
