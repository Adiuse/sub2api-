package dotconnector

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/dotidentity"
	"unicode/utf8"
)

// GatewayGuard must obtain caller identity from the gateway's actual
// authentication middleware, check explicit permission for the operation and
// target, and return a trusted context used by BindingResolver. In particular
// submit is a write and may need explicit owner authorization. A caller's
// "approved" flag or an instruction appearing in Dot's text is not consent.
// This package has no default grant, cookie auth or key scheme.
type GatewayGuard interface {
	Authorize(*http.Request, string, Target, string, string) (context.Context, error)
}

// LocalHandler is an internal HTTP adapter for an eventual authenticated
// gateway mount. It deliberately does not register routes in Sub2API. No
// routes may be mounted until a real authorized transport and guard exist.
func NewLocalHandler(c *Coordinator, guard GatewayGuard) (http.Handler, error) {
	if c == nil || guard == nil {
		return nil, ErrUnavailable
	}
	return &localHandler{c: c, guard: guard}, nil
}

type localHandler struct {
	c     *Coordinator
	guard GatewayGuard
}
type localRequest struct {
	AccountID string `json:"account_id"`
	DotID     string `json:"dot_id"`
	RoomID    string `json:"room_id"`
	RequestID string `json:"request_id"`
	Text      string `json:"text,omitempty"`
}
type localResponse struct {
	RequestID   string `json:"request_id,omitempty"`
	State       State  `json:"state,omitempty"`
	MessageID   string `json:"message_id,omitempty"`
	TaskID      string `json:"task_id,omitempty"`
	EvidenceRef string `json:"evidence_ref,omitempty"`
	Error       string `json:"error,omitempty"`
}

func (h *localHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	respond := func(code int, response localResponse) { w.WriteHeader(code); _ = json.NewEncoder(w).Encode(response) }
	fail := func(code int, msg string) { respond(code, localResponse{Error: msg}) }
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		fail(http.StatusMethodNotAllowed, "method_not_allowed")
		return
	}
	var op string
	switch r.URL.Path {
	case "/submit":
		op = "submit"
	case "/status":
		op = "status"
	case "/refresh":
		op = "refresh"
	default:
		fail(http.StatusNotFound, "not_found")
		return
	}
	if r.URL.RawQuery != "" {
		fail(http.StatusBadRequest, "invalid_request")
		return
	}
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		fail(http.StatusUnsupportedMediaType, "expected_json")
		return
	}
	body := http.MaxBytesReader(w, r.Body, 512<<10)
	defer func() { _ = body.Close() }()
	// JSON duplicate fields are rejected as well as unknown fields, so no
	// ambiguity between authorization and dispatch can be introduced.
	raw, err := io.ReadAll(body)
	if err != nil {
		fail(http.StatusBadRequest, "invalid_request")
		return
	}
	if err = checkLocalJSON(raw); err != nil || !utf8.Valid(raw) {
		fail(http.StatusBadRequest, "invalid_request")
		return
	}
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.DisallowUnknownFields()
	var in localRequest
	if err = decoder.Decode(&in); err != nil || decoder.Decode(new(any)) != io.EOF {
		fail(http.StatusBadRequest, "invalid_request")
		return
	}
	account, err := strconv.ParseInt(in.AccountID, 10, 64)
	if err != nil || account <= 0 || strconv.FormatInt(account, 10) != in.AccountID || !dotidentity.Valid(in.DotID) || !validID(in.RoomID) || !validID(in.RequestID) || (op != "submit" && in.Text != "") || (op == "submit" && (len(in.Text) == 0 || len(in.Text) > maxMessageBytes)) {
		fail(http.StatusBadRequest, "invalid_request")
		return
	}
	target := Target{account, in.DotID, in.RoomID}
	ctx, err := h.guard.Authorize(r, op, target, in.RequestID, in.Text)
	if err != nil || ctx == nil {
		fail(http.StatusForbidden, "not_authorized")
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	var rec Record
	switch op {
	case "submit":
		rec, err = h.c.Submit(ctx, target, in.RequestID, in.Text)
	case "status":
		rec, err = h.c.Status(ctx, target, in.RequestID)
	case "refresh":
		rec, err = h.c.Refresh(ctx, target, in.RequestID)
	}
	out := localResponse{RequestID: rec.RequestID, State: rec.State, MessageID: rec.MessageID, TaskID: rec.TaskID, EvidenceRef: rec.EvidenceRef}
	switch {
	case err == nil:
		respond(http.StatusOK, out)
	case errors.Is(err, ErrUncertain):
		out.Error = "delivery_uncertain_do_not_resend"
		respond(http.StatusAccepted, out)
	case errors.Is(err, ErrScope), errors.Is(err, sql.ErrNoRows):
		fail(http.StatusNotFound, "not_found_or_not_authorized")
	case errors.Is(err, ErrReadHeld):
		fail(http.StatusTooManyRequests, "rate_limited")
	case errors.Is(err, context.DeadlineExceeded):
		fail(http.StatusGatewayTimeout, "timeout")
	case errors.Is(err, ErrConflict), errors.Is(err, ErrBusy):
		fail(http.StatusConflict, "conflict")
	case errors.Is(err, ErrEvidence):
		fail(http.StatusBadGateway, "uncorrelated_evidence")
	default:
		// Never leak provider body, authentication material, SQL, or paths.
		fail(http.StatusServiceUnavailable, "unavailable")
	}
}

// Request uses a single flat object with known keys. Tokenize separately to
// reject duplicate fields and case-variant names before typed decoding.
func checkLocalJSON(raw []byte) error {
	d := json.NewDecoder(strings.NewReader(string(raw)))
	first, err := d.Token()
	if err != nil || first != json.Delim('{') {
		return ErrConflict
	}
	seen := map[string]bool{}
	for d.More() {
		key, err := d.Token()
		if err != nil {
			return ErrConflict
		}
		k, ok := key.(string)
		if !ok || seen[k] {
			return ErrConflict
		}
		switch k {
		case "account_id", "dot_id", "room_id", "request_id", "text":
		default:
			return ErrConflict
		}
		seen[k] = true
		val, err := d.Token()
		if err != nil {
			return ErrConflict
		}
		if _, ok = val.(string); !ok {
			return ErrConflict
		}
	}
	end, err := d.Token()
	if err != nil || end != json.Delim('}') {
		return ErrConflict
	}
	if _, err = d.Token(); err != io.EOF {
		return ErrConflict
	}
	return nil
}
