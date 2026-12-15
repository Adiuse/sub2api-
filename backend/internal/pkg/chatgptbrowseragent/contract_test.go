package chatgptbrowseragent

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestCumulativeOperationLimits(t *testing.T) {
	for id, limit := range map[OperationID]int{
		OperationModelsList:          4 << 20,
		OperationConversationCreate:  32 << 20,
		OperationIdentityProfileRead: 64 << 10,
		OperationIdentitySessionRead: 64 << 10,
	} {
		left := ResponseLimit(id)
		if left != limit {
			t.Fatalf("unexpected limit for %s", id)
		}
		left -= limit - 3
		if ConsumeResponse(&left, "é") != nil || left != 1 || ConsumeResponse(&left, "a") != nil || left != 0 {
			t.Fatal("exact byte limit rejected")
		}
		if !errors.Is(ConsumeResponse(&left, "b"), ErrResponseTooLarge) {
			t.Fatal("cumulative overflow accepted")
		}
	}
}

func TestCatalogContract(t *testing.T) {
	if !validCatalog(`{"models":[{"slug":"fixture"}]}`) {
		t.Fatal("valid model fixture rejected")
	}
	for _, body := range []string{`{"models":[{"slug":"first","slug":"last"}]}`, `{"models":[]}`, `{"data":[]}`, `{"models":[{"id":"fixture"}]}`, "<html>"} {
		if validCatalog(body) {
			t.Fatal("incompatible catalog accepted")
		}
	}
}

func TestGatewayClassificationDoesNotExposeDetails(t *testing.T) {
	for _, code := range []string{"", "unknown", "retryable", "rate_limited", "protocol_incompatible", "identity_mismatch", "interaction_required"} {
		err := remoteHandshakeError(remoteFrame{Type: "error", Protocol: BindingProtocol, ErrorCode: code, Error: "private-token"})
		if err == nil || errors.Is(err, errRemoteCredentialRejected) || strings.Contains(err.Error(), "private-token") {
			t.Fatal("unsafe gateway classification", code)
		}
	}
}

func TestOperationCannotRedirectToAnotherPath(t *testing.T) {
	req, _, err := buildOperationRequest(OperationModelsList, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/backend-api/me", "//example.invalid", "/backend-api/models?other"} {
		req.Path = path
		if _, err := validateOperationRequest(req); err == nil {
			t.Fatal("unexpected operation path allowed")
		}
	}
}

func TestFailedReconfirmationDropsExistingBinding(t *testing.T) {
	a := &Agent{
		config: Config{Profile: "work"}, cdp: &cdpClient{}, hiddenSession: "hidden",
		boundIdentityID: "previous", bindingProfileID: "work", bindingAccountID: 1,
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := a.ConfirmIdentityBinding(ctx, 1, "work", "previous"); err == nil {
		t.Fatal("cancelled verification succeeded")
	}
	if a.boundIdentityID != "" || a.bindingProfileID != "" || a.bindingAccountID != 0 || !a.profileVerifiedAt.IsZero() {
		t.Fatal("stale routing grant survived re-confirmation")
	}
}
