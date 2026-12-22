package chatgptbrowseragent

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/strictjson"
)

var (
	ErrResponseTooLarge    = errors.New("response_too_large")
	ErrUnsupportedUpstream = errors.New("unsupported_upstream_version")
)

func ResponseLimit(id OperationID) int {
	if id == OperationDotUIProbe {
		return dotUIResponseLimit
	}
	if id == MultimodalV2 && MediaEnabled() {
		id = OperationConversationCreate
	}
	return operationSpecs[id].maxResponseBytes
}

func ConsumeResponse(remaining *int, data string) error {
	if len(data) > *remaining {
		return ErrResponseTooLarge
	}
	*remaining -= len(data)
	return nil
}

func identityFailureCode(err error) string {
	switch {
	case errors.Is(err, ErrUpstreamInteractionRequired):
		return "interaction_required"
	case errors.Is(err, ErrReauthenticationRequired):
		return "reauth_required"
	case errors.Is(err, ErrIdentityMismatch):
		return "identity_mismatch"
	case errors.Is(err, ErrUnsupportedUpstream):
		return "unsupported_upstream_version"
	default:
		return "identity_pending"
	}
}

func validCatalog(body string) bool {
	var catalog struct {
		Models []struct {
			Slug string `json:"slug"`
		} `json:"models"`
	}
	if !strictjson.Object([]byte(body)) || json.Unmarshal([]byte(body), &catalog) != nil || len(catalog.Models) == 0 {
		return false
	}
	for _, model := range catalog.Models {
		if strings.TrimSpace(model.Slug) == "" {
			return false
		}
	}
	return true
}

func (a *Agent) checkCatalog(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	request, spec, err := buildOperationRequest(OperationModelsList, nil, a.deviceID)
	if err != nil {
		return err
	}
	var body strings.Builder
	var status int
	err = a.fetch(ctx, request, func(event ResponseEvent) error {
		if event.Type == "headers" {
			status = event.Status
		}
		if err := ConsumeResponse(&spec.maxResponseBytes, event.Data); err != nil {
			return err
		}
		_, err := body.WriteString(event.Data)
		return err
	})
	switch status {
	case http.StatusUnauthorized:
		return ErrReauthenticationRequired
	case http.StatusForbidden:
		return ErrUpstreamInteractionRequired
	}
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return &UpstreamHTTPError{StatusCode: status}
	}
	if !validCatalog(body.String()) {
		return ErrUnsupportedUpstream
	}
	return nil
}
