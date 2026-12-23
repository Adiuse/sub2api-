package service

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/chatgptbrowseragent"
	"github.com/Wei-Shaw/sub2api/internal/pkg/chatgptweb"
	"github.com/Wei-Shaw/sub2api/internal/pkg/strictjson"
	"github.com/gorilla/websocket"
)

const (
	// browserAgentPairingTTL is declared beside the intent checks.
	browserAgentLeaseTTL                = 45 * time.Second
	browserAgentPingEvery               = 20 * time.Second
	browserAgentLeaseRefreshMinInterval = 10 * time.Second
	browserAgentCancelledRequestTTL     = 30 * time.Second
	browserAgentMaxCancelledRequests    = 64
	browserAgentMaxFrame                = 128 << 10
)

type BrowserAgentPairing struct {
	Code      string    `json:"code"`
	ProfileID string    `json:"profile_id"`
	ExpiresAt time.Time `json:"expires_at"`
}

type BrowserAgentStatus struct {
	LocalToolsEnabled   bool            `json:"local_tools_enabled"`
	DotUIProbeEnabled   bool            `json:"dot_ui_probe_enabled"`
	Settings            json.RawMessage `json:"settings,omitempty"`
	AgentID             string          `json:"agent_id"`
	AccountID           int64           `json:"account_id"`
	ProfileID           string          `json:"profile_id"`
	Status              string          `json:"status"`
	StateChangedAt      time.Time       `json:"state_changed_at"`
	BlockedReason       string          `json:"blocked_reason,omitempty"`
	IdentityFingerprint string          `json:"identity_fingerprint,omitempty"`
	Email               string          `json:"email,omitempty"`
	Name                string          `json:"name,omitempty"`
	LastSeenAt          *time.Time      `json:"last_seen_at,omitempty"`
	LeaseExpires        *time.Time      `json:"lease_expires_at,omitempty"`
	Online              bool            `json:"online"`
}

// BrowserAgentCredentialError marks terminal handshake failures that require
// a new Admin pairing or a replacement local device credential. Transient
// database and network failures remain retryable by the remote Agent.
type BrowserAgentCredentialError struct {
	message string
}

func (e *BrowserAgentCredentialError) Error() string {
	if e == nil {
		return "Browser Agent credential was rejected"
	}
	return e.message
}

func browserAgentCredentialError(message string) error {
	return chatgptbrowseragent.NewConnectionErrorWithReason(chatgptbrowseragent.CodeCredentialRejected, chatgptbrowseragent.ReasonDeviceCredentialRejected, &BrowserAgentCredentialError{message: message}, 0)
}

// IsBrowserAgentCredentialError reports whether a handshake failure requires
// the user to create a new pairing or replace a revoked local device credential.
func IsBrowserAgentCredentialError(err error) bool {
	var credentialErr *BrowserAgentCredentialError
	return errors.As(err, &credentialErr)
}

type browserAgentFrame struct {
	Settings       chatgptbrowseragent.LaunchSettings `json:"settings"`
	Protocol       int                                `json:"protocol,omitempty"`
	Type           string                             `json:"type"`
	PairingCode    string                             `json:"pairing_code,omitempty"`
	AgentID        string                             `json:"agent_id,omitempty"`
	AgentToken     string                             `json:"agent_token,omitempty"`
	ProfileID      string                             `json:"profile_id,omitempty"`
	DeviceID       string                             `json:"device_id,omitempty"`
	PublicKey      string                             `json:"public_key,omitempty"`
	Nonce          string                             `json:"nonce,omitempty"`
	Timestamp      int64                              `json:"timestamp,omitempty"`
	Signature      string                             `json:"signature,omitempty"`
	ExpiresAt      int64                              `json:"expires_at,omitempty"`
	AccountID      int64                              `json:"account_id,omitempty"`
	ExpectedUserID string                             `json:"expected_user_id,omitempty"`
	Identity       *browserAgentIdentity              `json:"identity,omitempty"`
	RequestID      string                             `json:"request_id,omitempty"`
	OperationID    string                             `json:"operation_id,omitempty"`
	BodyBase64     string                             `json:"body_base64,omitempty"`
	EventType      string                             `json:"event_type,omitempty"`
	Status         int                                `json:"status,omitempty"`
	Headers        map[string]string                  `json:"headers,omitempty"`
	Data           string                             `json:"data,omitempty"`
	Error          string                             `json:"error,omitempty"`
	ErrorCode      string                             `json:"error_code,omitempty"`
	RetryAfterMS   int64                              `json:"retry_after_ms,omitempty"`
}

type browserAgentIdentity struct {
	ID    string `json:"id"`
	Email string `json:"email,omitempty"`
	Name  string `json:"name,omitempty"`
}

type browserAgentSession struct {
	conn                *websocket.Conn
	connectionID        string // Gateway-generated generation; never a browser credential.
	accountID           int64
	agentID             string
	profileID           string
	adminID             int64
	publicKey           ed25519.PublicKey
	identityNonce       string
	identityNonceExpiry time.Time
	stateMu             sync.Mutex
	identityID          string
	bindNonce           string
	bindUntil           time.Time
	confirmation        string
	confirmUntil        time.Time
	writeMu             sync.Mutex
	pendingMu           sync.Mutex
	pending             map[string]chan browserAgentFrame
	deliveryStops       map[string]chan struct{}
	cancelled           map[string]time.Time
	closed              chan struct{}
	closeOnce           sync.Once
	ready               atomic.Bool
	revoked             atomic.Bool
	lastBeat            atomic.Int64
	lastLeaseRefresh    atomic.Int64
}

type browserAgentAccountRepository interface {
	GetByID(context.Context, int64) (*Account, error)
	SetTempUnschedulable(context.Context, int64, time.Time, string) error
	ClearTempUnschedulable(context.Context, int64) error
}

type browserAgentAvailabilityRepository interface {
	SetBrowserAgentUnavailable(context.Context, int64, time.Time, string) error
	ClearBrowserAgentUnavailable(context.Context, int64) error
}

const browserAgentUnavailableReasonPrefix = "browser_agent:"

// The timezone-safe indefinite hold is defined in browser_agent_hold.go.

type BrowserAgentService struct {
	cluster         *browserCluster
	ownerLost       atomic.Bool
	ownerMu         sync.Mutex
	ownerUsers      sync.WaitGroup
	ownerContext    context.Context
	ownerCancel     context.CancelFunc
	monitorCancel   context.CancelFunc
	monitorDone     chan struct{}
	db              *sql.DB
	accountRepo     browserAgentAccountRepository
	identityHashKey []byte
	keyVersion      string
	mu              sync.RWMutex
	sessions        map[int64]*browserAgentSession
}

func NewBrowserAgentService(db *sql.DB, accountRepo browserAgentAccountRepository, identityHashKey []byte) *BrowserAgentService {
	key := append([]byte(nil), identityHashKey...)
	service := &BrowserAgentService{
		db: db, accountRepo: accountRepo, identityHashKey: key, keyVersion: "1",
		sessions: make(map[int64]*browserAgentSession),
	}
	// No request, admin mutation, or WSS handshake is allowed until this
	// process has acquired and published the exclusive PostgreSQL registry lock.
	service.ownerLost.Store(true)
	return service
}

// ReconcileStartup marks persisted Browser Agent bindings unavailable before
// the Gateway begins serving traffic. WSS sessions are process-local and cannot
// survive a process restart, so an account is re-enabled only after its Agent
// reconnects, revalidates identity and reports ready.
func (s *BrowserAgentService) ReconcileStartup(ctx context.Context) error {
	if s == nil || s.db == nil || s.accountRepo == nil {
		return errors.New("browser agent startup reconciliation is not configured")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	collectIDs := func(query string) ([]int64, error) {
		rows, err := s.db.QueryContext(ctx, query)
		if err != nil {
			return nil, err
		}
		defer func() { _ = rows.Close() }()
		ids := make([]int64, 0)
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				return nil, err
			}
			ids = append(ids, id)
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
		return ids, nil
	}

	agentAccountIDs, err := collectIDs(`SELECT account_id FROM chatgpt_browser_agents`)
	if err != nil {
		return fmt.Errorf("load persisted Browser Agent bindings: %w", err)
	}
	for _, accountID := range agentAccountIDs {
		if err := s.markAccountUnavailable(ctx, accountID, "gateway_startup_waiting_for_agent"); err != nil {
			return fmt.Errorf("exclude Browser Agent account %d until reconnect: %w", accountID, err)
		}
	}

	type pendingPairing struct {
		accountID int64
		expiresAt time.Time
	}
	pairingRows, err := s.db.QueryContext(ctx, `
SELECT account_id, expires_at
FROM chatgpt_browser_agent_pairings
WHERE expires_at > NOW()
  AND account_id NOT IN (SELECT account_id FROM chatgpt_browser_agents)
`)
	if err != nil {
		return fmt.Errorf("load pending Browser Agent pairings: %w", err)
	}
	pendingPairings := make([]pendingPairing, 0)
	for pairingRows.Next() {
		var pairing pendingPairing
		if err := pairingRows.Scan(&pairing.accountID, &pairing.expiresAt); err != nil {
			_ = pairingRows.Close()
			return err
		}
		pendingPairings = append(pendingPairings, pairing)
	}
	if err := pairingRows.Err(); err != nil {
		_ = pairingRows.Close()
		return err
	}
	if err := pairingRows.Close(); err != nil {
		return err
	}
	for _, pairing := range pendingPairings {
		if a, err := s.accountRepo.GetByID(ctx, pairing.accountID); err != nil {
			return err
		} else if a.IsBrowserOnly() {
			pairing.expiresAt = browserAgentUnavailableUntil
		}
		if err := s.markAccountUnavailableUntil(ctx, pairing.accountID, "pairing_pending", pairing.expiresAt); err != nil {
			return fmt.Errorf("exclude account %d during Browser Agent pairing: %w", pairing.accountID, err)
		}
	}

	staleBlockIDs, err := collectIDs(`
SELECT a.id
FROM accounts a
WHERE a.deleted_at IS NULL
  AND a.type <> 'browser_agent'
  AND a.temp_unschedulable_reason LIKE 'browser_agent:%'
  AND NOT EXISTS (SELECT 1 FROM chatgpt_browser_agents ba WHERE ba.account_id=a.id)
  AND NOT EXISTS (
      SELECT 1 FROM chatgpt_browser_agent_pairings bp
      WHERE bp.account_id=a.id AND bp.expires_at>NOW()
  )
`)
	if err != nil {
		return fmt.Errorf("load stale Browser Agent scheduler blocks: %w", err)
	}
	for _, accountID := range staleBlockIDs {
		if err := s.clearAccountUnavailable(ctx, accountID); err != nil {
			return fmt.Errorf("restore account %d after stale Browser Agent binding: %w", accountID, err)
		}
	}
	return nil
}

// markAccountUnavailable keeps a paired account out of the normal Account Pool
// until its local browser session has passed identity verification and is ready.
// The repository implementation uses a reason-scoped update so it cannot
// overwrite another scheduler block (for example a rate-limit or quota block).
func (s *BrowserAgentService) markAccountUnavailable(ctx context.Context, accountID int64, reason string) error {
	until := browserAgentUnavailableUntil
	if reason == "pairing_pending" {
		until = time.Now().Add(browserAgentPairingTTL)
	}
	return s.markAccountUnavailableUntil(ctx, accountID, reason, until)
}

func (s *BrowserAgentService) markAccountUnavailableUntil(ctx context.Context, accountID int64, reason string, until time.Time) error {
	if s == nil || s.accountRepo == nil || accountID <= 0 {
		return errors.New("browser agent account availability repository is not configured")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		reason = "not_ready"
	}
	if len(reason) > 80 {
		reason = reason[:80]
	}
	scopedReason := browserAgentUnavailableReasonPrefix + reason
	if repo, ok := s.accountRepo.(browserAgentAvailabilityRepository); ok {
		return repo.SetBrowserAgentUnavailable(ctx, accountID, until, scopedReason)
	}

	account, err := s.accountRepo.GetByID(ctx, accountID)
	if err != nil {
		if errors.Is(err, ErrAccountNotFound) {
			return nil
		}
		return err
	}
	if account == nil || account.Status != StatusActive || !account.Schedulable {
		return nil
	}
	if account.TempUnschedulableUntil != nil &&
		account.TempUnschedulableUntil.After(time.Now()) &&
		!strings.HasPrefix(account.TempUnschedulableReason, browserAgentUnavailableReasonPrefix) {
		return nil
	}
	return s.accountRepo.SetTempUnschedulable(ctx, accountID, until, scopedReason)
}

// clearAccountUnavailable removes only the scheduler block owned by this
// Browser Agent integration. It never clears unrelated temporary blocks.
func (s *BrowserAgentService) clearAccountUnavailable(ctx context.Context, accountID int64) error {
	if s == nil || s.accountRepo == nil || accountID <= 0 {
		return errors.New("browser agent account availability repository is not configured")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if repo, ok := s.accountRepo.(browserAgentAvailabilityRepository); ok {
		return repo.ClearBrowserAgentUnavailable(ctx, accountID)
	}
	account, err := s.accountRepo.GetByID(ctx, accountID)
	if err != nil {
		if errors.Is(err, ErrAccountNotFound) {
			return nil
		}
		return err
	}
	if account == nil || !strings.HasPrefix(account.TempUnschedulableReason, browserAgentUnavailableReasonPrefix) {
		return nil
	}
	return s.accountRepo.ClearTempUnschedulable(ctx, accountID)
}

func (s *BrowserAgentService) hashIdentityID(userID string) []byte {
	if s == nil || len(s.identityHashKey) < 32 || strings.TrimSpace(userID) == "" {
		return nil
	}
	mac := hmac.New(sha256.New, s.identityHashKey)
	_, _ = mac.Write([]byte("sub2api/chatgpt-browser-agent/identity/v" + s.keyVersion + "\x00"))
	_, _ = mac.Write([]byte(userID))
	return mac.Sum(nil)
}

func browserAgentIdentityFingerprint(hash []byte) string {
	if len(hash) == 0 {
		return ""
	}
	return hex.EncodeToString(hash)
}

func (s *BrowserAgentService) CreatePairing(ctx context.Context, accountID int64, profileID string, adminID int64, settings chatgptbrowseragent.LaunchSettings) (*BrowserAgentPairing, error) {
	if !settings.Valid() {
		return nil, errors.New("invalid browser profile settings")
	}
	launch, err := json.Marshal(settings)
	if err != nil {
		return nil, err
	}
	if s == nil || s.ownerLost.Load() || s.db == nil || s.accountRepo == nil {
		return nil, errors.New("browser agent service is not configured")
	}
	ownedCtx, release, err := s.beginOwnershipUse(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	ctx = ownedCtx
	if len(s.identityHashKey) < 32 {
		return nil, errors.New("configure BROWSER_AGENT_IDENTITY_HASH_KEY before pairing")
	}
	if accountID <= 0 || adminID <= 0 || !validBrowserAgentProfile(profileID) {
		return nil, errors.New("a valid account ID and browser profile are required")
	}
	account, err := s.accountRepo.GetByID(ctx, accountID)
	if err != nil {
		return nil, err
	}
	if !account.browserPairingAllowed(adminID) {
		return nil, errors.New("select your browser-only account or a regular OpenAI OAuth account")
	}
	code, err := browserAgentRandomToken(32)
	if err != nil {
		return nil, err
	}
	expiresAt := time.Now().Add(browserAgentPairingTTL)
	hash := sha256.Sum256([]byte(code))

	// Serialize intent replacement, registration, revocation and scheduler mutations.
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, "SELECT id FROM accounts WHERE id=$1 FOR UPDATE", accountID); err != nil {
		return nil, err
	}
	var existingOwner int64
	ownerErr := tx.QueryRowContext(ctx, "SELECT created_by_admin_id FROM chatgpt_browser_agents WHERE account_id=$1", accountID).Scan(&existingOwner)
	if ownerErr != nil {
		if !errors.Is(ownerErr, sql.ErrNoRows) {
			return nil, ownerErr
		}
	}
	if ownerErr == nil && existingOwner != adminID {
		return nil, errors.New("this Browser Agent binding belongs to another administrator")
	}
	ownerErr = tx.QueryRowContext(ctx, "SELECT created_by_admin_id FROM chatgpt_browser_agent_pairings WHERE account_id=$1 FOR UPDATE", accountID).Scan(&existingOwner)
	if ownerErr != nil {
		if !errors.Is(ownerErr, sql.ErrNoRows) {
			return nil, ownerErr
		}
	}
	if ownerErr == nil && existingOwner != adminID {
		return nil, errors.New("this Browser Agent pairing belongs to another administrator")
	}
	var bound bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM chatgpt_browser_agents WHERE account_id=$1)", accountID).Scan(&bound); err != nil {
		return nil, err
	}
	if bound {
		return nil, errors.New("disconnect the existing browser profile before pairing")
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM chatgpt_browser_agent_pairings WHERE account_id = $1 AND created_by_admin_id=$2", accountID, adminID); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO chatgpt_browser_agent_pairings (account_id, profile_id, created_by_admin_id, pairing_code_hash, expires_at, launch_settings)
VALUES ($1, $2, $3, $4, $5, $6::jsonb)`, accountID, profileID, adminID, hash[:], expiresAt, string(launch)); err != nil {
		return nil, fmt.Errorf("persist Browser Agent pairing: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	old := s.sessions[accountID]
	delete(s.sessions, accountID)
	if old != nil {
		old.revoke()
	}
	holdUntil := expiresAt
	if account.IsBrowserOnly() {
		holdUntil = browserAgentUnavailableUntil
	}
	if err := s.markAccountUnavailableUntil(ctx, accountID, "pairing_pending", holdUntil); err != nil {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = s.db.ExecContext(cleanupCtx, `
DELETE FROM chatgpt_browser_agent_pairings
WHERE account_id=$1 AND created_by_admin_id=$2 AND pairing_code_hash=$3
`, accountID, adminID, hash[:])
		return nil, fmt.Errorf("exclude the unpaired account from scheduling: %w", err)
	}
	return &BrowserAgentPairing{Code: code, ProfileID: profileID, ExpiresAt: expiresAt}, nil
}

func validBrowserAgentProfile(value string) bool {
	if len(value) < 1 || len(value) > 32 {
		return false
	}
	if (value[0] < 'a' || value[0] > 'z') && (value[0] < '0' || value[0] > '9') {
		return false
	}
	for _, r := range value {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '_' && r != '-' {
			return false
		}
	}
	return true
}

func browserAgentRandomToken(bytesCount int) (string, error) {
	value := make([]byte, bytesCount)
	if _, err := rand.Read(value); err != nil {
		return "", fmt.Errorf("generate Browser Agent credential: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(value), nil
}

func (s *BrowserAgentService) Status(ctx context.Context, accountID int64, adminID int64) (*BrowserAgentStatus, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("browser agent service is not configured")
	}
	if accountID <= 0 || adminID <= 0 {
		return nil, errors.New("invalid account or administrator ID")
	}
	var status BrowserAgentStatus
	var settingsJSON string
	var identityHash []byte
	var lastSeen, lease sql.NullTime
	err := s.db.QueryRowContext(ctx, `
SELECT id::text, account_id, profile_id, status,
       COALESCE(chatgpt_user_id_hash, ''::bytea), COALESCE(chatgpt_email, ''), COALESCE(chatgpt_name, ''),
       last_seen_at, lease_expires_at, state_changed_at, COALESCE(blocked_reason, ''), COALESCE(launch_settings, 'null'::jsonb)::text
FROM chatgpt_browser_agents WHERE account_id = $1 AND created_by_admin_id=$2`, accountID, adminID).Scan(
		&status.AgentID, &status.AccountID, &status.ProfileID, &status.Status,
		&identityHash, &status.Email, &status.Name, &lastSeen, &lease, &status.StateChangedAt, &status.BlockedReason, &settingsJSON,
	)
	if errors.Is(err, sql.ErrNoRows) {
		var profileID string
		var expiresAt time.Time
		pairErr := s.db.QueryRowContext(ctx, `
SELECT profile_id, expires_at FROM chatgpt_browser_agent_pairings
WHERE account_id=$1 AND created_by_admin_id=$2 AND expires_at>NOW()`, accountID, adminID).Scan(&profileID, &expiresAt)
		if errors.Is(pairErr, sql.ErrNoRows) {
			return nil, nil
		}
		if pairErr != nil {
			return nil, pairErr
		}
		return &BrowserAgentStatus{
			AccountID: accountID, ProfileID: profileID, Status: "pairing_pending",
			LeaseExpires: &expiresAt, Online: false,
		}, nil
	}
	if err != nil {
		return nil, err
	}

	status.Settings = json.RawMessage(settingsJSON)
	if lastSeen.Valid {
		value := lastSeen.Time
		status.LastSeenAt = &value
	}
	if lease.Valid {
		value := lease.Time
		status.LeaseExpires = &value
		status.Online = time.Now().Before(value)
	}
	s.mu.RLock()
	session := s.sessions[accountID]
	s.mu.RUnlock()
	live := !s.ownerLost.Load() && status.Online && session != nil && session.adminID == adminID && session.agentID == status.AgentID && session.profileID == status.ProfileID
	if live {
		session.stateMu.Lock()
		if time.Now().Before(session.confirmUntil) && len(identityHash) == sha256.Size &&
			(status.Status == "pending_confirmation" || status.Status == chatgptbrowseragent.CodeInteractionRequired) {
			status.IdentityFingerprint = session.confirmation
		}
		session.stateMu.Unlock()
	}
	status.Online = live && session.ready.Load() && status.Status == "active"
	if status.Status == "pending_confirmation" && status.IdentityFingerprint == "" {
		status.Status = "identity_pending"
		if !live {
			status.Status = "agent_offline"
		}
	}
	if !status.Online && status.Status == "active" {
		status.Status = "agent_offline"
	}
	return &status, nil
}

func (s *BrowserAgentService) HasBinding(ctx context.Context, accountID int64) (bool, error) {
	if s == nil || s.db == nil || accountID <= 0 {
		return false, nil
	}
	ownedCtx, release, ownershipErr := s.beginOwnershipUse(ctx)
	if ownershipErr == nil {
		defer release()
		ctx = ownedCtx
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	var registered bool
	var pairingExpiry sql.NullTime
	err := s.db.QueryRowContext(ctx, `
SELECT EXISTS(SELECT 1 FROM chatgpt_browser_agents WHERE account_id=$1),
       (SELECT expires_at FROM chatgpt_browser_agent_pairings WHERE account_id=$1 AND expires_at>NOW())`, accountID).Scan(&registered, &pairingExpiry)
	if err != nil {
		return false, err
	}
	exists := registered || pairingExpiry.Valid
	if ownershipErr != nil || s.ownerLost.Load() {
		return exists, nil
	}
	if !registered {
		account, accountErr := s.accountRepo.GetByID(ctx, accountID)
		if accountErr != nil {
			return false, accountErr
		}
		if account.IsBrowserOnly() {
			return true, s.markAccountUnavailableUntil(ctx, accountID, "unpaired", browserAgentUnavailableUntil)
		}
	}
	if !exists {
		if err := s.clearAccountUnavailable(ctx, accountID); err != nil {
			return false, fmt.Errorf("restore account scheduling after an expired or revoked Browser Agent pairing: %w", err)
		}
		return false, nil
	}
	if !registered {
		if err := s.markAccountUnavailableUntil(ctx, accountID, "pairing_pending", pairingExpiry.Time); err != nil {
			return false, err
		}
		return true, nil
	}
	if !browserSessionAvailable(s.sessions[accountID]) {
		if err := s.markAccountUnavailable(ctx, accountID, "agent_offline_or_not_ready"); err != nil {
			return false, fmt.Errorf("exclude unavailable Browser Agent account from scheduling: %w", err)
		}
	}
	return true, nil
}

func (s *BrowserAgentService) IsAvailable(accountID int64) bool {
	if s == nil || s.ownerLost.Load() {
		return false
	}
	s.mu.RLock()
	session := s.sessions[accountID]
	s.mu.RUnlock()
	return browserSessionAvailable(session)
}

func browserSessionAvailable(session *browserAgentSession) bool {
	return session != nil && session.ready.Load() && time.Since(time.Unix(0, session.lastBeat.Load())) <= browserAgentLeaseTTL
}

func (s *BrowserAgentService) ConfirmIdentity(ctx context.Context, accountID int64, adminID int64, identityFingerprint string) error {
	if s == nil || s.db == nil {
		return errors.New("browser agent service is not configured")
	}
	ownedCtx, release, err := s.beginOwnershipUse(ctx)
	if err != nil {
		return err
	}
	defer release()
	ctx = ownedCtx
	identityFingerprint = strings.TrimSpace(identityFingerprint)
	providedHash, decodeErr := hex.DecodeString(identityFingerprint)
	if accountID <= 0 || adminID <= 0 || decodeErr != nil || len(providedHash) != sha256.Size {
		return errors.New("a valid detected ChatGPT identity fingerprint is required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	session := s.sessions[accountID]
	if session == nil || session.adminID != adminID {
		return errors.New("agent offline")
	}
	session.stateMu.Lock()
	defer session.stateMu.Unlock()
	if session.identityID == "" || time.Now().After(session.confirmUntil) ||
		!hmac.Equal([]byte(session.confirmation), []byte(identityFingerprint)) {
		return errors.New("stale or invalid identity confirmation")
	}
	result, err := s.db.ExecContext(ctx, `
UPDATE chatgpt_browser_agents SET status='identity_pending', identity_confirmed_at=NOW(),
    state_changed_at=NOW(), updated_at=NOW()
WHERE account_id=$1 AND created_by_admin_id=$2 AND id=$3::uuid AND profile_id=$4
  AND chatgpt_user_id_hash=$5 AND identity_key_version=$6 AND lease_expires_at>NOW()
  AND NOT EXISTS (SELECT 1 FROM chatgpt_browser_agents other JOIN accounts a ON a.id=other.account_id
      WHERE other.account_id<>$1 AND other.chatgpt_user_id_hash=$5 AND other.identity_confirmed_at IS NOT NULL
        AND a.deleted_at IS NULL)
  AND status IN ('pending_confirmation','interaction_required')`,
		accountID, adminID, session.agentID, session.profileID, s.hashIdentityID(session.identityID), s.keyVersion)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return errors.New("identity changed before confirmation")
	}
	session.confirmation = ""
	return session.issueBinding()
}

func (s *BrowserAgentService) Revoke(ctx context.Context, accountID int64, adminID int64) error {
	if s == nil || s.db == nil || accountID <= 0 || adminID <= 0 {
		return errors.New("invalid Browser Agent revoke request")
	}
	ownedCtx, release, err := s.beginOwnershipUse(ctx)
	if err != nil {
		return err
	}
	defer release()
	ctx = ownedCtx
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	pairingResult, err := tx.ExecContext(ctx, "DELETE FROM chatgpt_browser_agent_pairings WHERE account_id=$1 AND created_by_admin_id=$2", accountID, adminID)
	if err != nil {
		return err
	}
	agentResult, err := tx.ExecContext(ctx, "DELETE FROM chatgpt_browser_agents WHERE account_id=$1 AND created_by_admin_id=$2", accountID, adminID)
	if err != nil {
		return err
	}
	agentRows, err := agentResult.RowsAffected()
	if err != nil {
		return err
	}
	pairingRows, err := pairingResult.RowsAffected()
	if err != nil {
		return err
	}
	if agentRows+pairingRows == 0 {
		return errors.New("browser agent binding was not found for this administrator")
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	session := s.sessions[accountID]
	if session != nil && session.adminID == adminID {
		session.revoked.Store(true)
		session.ready.Store(false)
		delete(s.sessions, accountID)
	} else {
		session = nil
	}
	if session != nil {
		session.revoke()
	}
	account, err := s.accountRepo.GetByID(ctx, accountID)
	if err != nil {
		return err
	}
	if account.IsBrowserOnly() {
		return s.markAccountUnavailable(ctx, accountID, "unpaired")
	}
	return s.clearAccountUnavailable(ctx, accountID)
}

func validateBrowserAgentCredentialReceipt(frame browserAgentFrame, agentID string, accountID int64, profileID, nonce, token string, key ed25519.PublicKey, now time.Time) error {
	delta := now.Unix() - frame.Timestamp
	if frame.Type != "credential_saved" || frame.Protocol != chatgptbrowseragent.BindingProtocol ||
		frame.AgentID != agentID || frame.AccountID != accountID || frame.ProfileID != profileID ||
		frame.Nonce != nonce || delta < -60 || delta > 60 ||
		!verifyBrowserAgentProof(key, agentID, accountID, profileID, chatgptbrowseragent.CredentialReceiptNonce(nonce, token), frame.Timestamp, frame.Signature) {
		return chatgptbrowseragent.NewConnectionError(chatgptbrowseragent.CodeProtocolIncompatible, nil, 0)
	}
	return nil
}

func browserAgentConnectionErrorFrame(err error) browserAgentFrame {
	classified := chatgptbrowseragent.ClassifyConnectionError(err, chatgptbrowseragent.CodeRetryable)
	return browserAgentFrame{
		Type: "error", Protocol: chatgptbrowseragent.BindingProtocol,
		ErrorCode: string(classified.Code), Error: browserAgentSafeConnectionMessage(classified),
		RetryAfterMS: classified.RetryAfter.Milliseconds(),
	}
}

func browserAgentPairingError(reason string) error {
	return chatgptbrowseragent.NewConnectionErrorWithReason(chatgptbrowseragent.CodeCredentialRejected, reason, &BrowserAgentCredentialError{message: "Browser Agent pairing rejected"}, 0)
}

func browserAgentSafeConnectionMessage(err *chatgptbrowseragent.ConnectionError) string {
	if reason := chatgptbrowseragent.SafeConnectionReason(err.Reason); reason != "" {
		return reason
	}
	return "browser agent connection unavailable"
}

func (s *BrowserAgentService) ServeConnection(ctx context.Context, conn *websocket.Conn) (serveErr error) {
	if ctx == nil {
		ctx = context.Background()
	}
	var activeSession *browserAgentSession
	var release func()
	var stopClose func() bool
	defer func() {
		if serveErr != nil && activeSession == nil && conn != nil && ctx.Err() == nil {
			_ = writeBrowserAgentFrame(conn, browserAgentConnectionErrorFrame(serveErr))
		}
		if stopClose != nil {
			stopClose()
		}
		if release != nil {
			release()
		}
	}()
	if s == nil || s.db == nil || conn == nil || len(s.identityHashKey) < 32 {
		return chatgptbrowseragent.NewConnectionErrorWithReason(chatgptbrowseragent.CodeRetryable, chatgptbrowseragent.ReasonGatewayUnavailable, nil, 0)
	}
	ownedCtx, done, err := s.beginOwnershipUse(ctx)
	if err != nil {
		return err
	}
	ctx, release = ownedCtx, done
	stopClose = context.AfterFunc(ctx, func() { _ = conn.Close() })
	conn.SetReadLimit(browserAgentMaxFrame)
	_ = conn.SetReadDeadline(time.Now().Add(15 * time.Second))
	hello, err := readBrowserAgentFrame(conn)
	if err != nil {
		return fmt.Errorf("read Browser Agent handshake: %w", err)
	}
	if hello.Protocol != chatgptbrowseragent.BindingProtocol {
		return chatgptbrowseragent.NewConnectionError(chatgptbrowseragent.CodeProtocolIncompatible, nil, 0)
	}
	if hello.Type != "hello" || !validBrowserAgentProfile(hello.ProfileID) ||
		len(hello.DeviceID) == 0 || len(hello.DeviceID) > 128 ||
		strings.ContainsAny(hello.DeviceID, "\r\n\x00") {
		return chatgptbrowseragent.NewConnectionError(chatgptbrowseragent.CodeProtocolIncompatible, nil, 0)
	}
	publicKey, err := base64.RawURLEncoding.DecodeString(hello.PublicKey)
	if err != nil || len(publicKey) != ed25519.PublicKeySize {
		return chatgptbrowseragent.NewConnectionError(chatgptbrowseragent.CodeProtocolIncompatible, nil, 0)
	}

	var agentID string
	var accountID, adminID int64
	var profileID string
	var rawToken string
	var expectedIdentityHash []byte
	launch, err := json.Marshal(hello.Settings)
	if err != nil {
		return err
	}
	isPairing := strings.TrimSpace(hello.PairingCode) != ""
	if isPairing {
		pairingHash := sha256.Sum256([]byte(hello.PairingCode))
		var storedHash []byte
		var expiresAt time.Time
		var failedAttempts int
		var settingsMatch bool
		err = s.db.QueryRowContext(ctx, `
SELECT account_id, profile_id, created_by_admin_id, pairing_code_hash, failed_attempts, expires_at, COALESCE(launch_settings=$2::jsonb,false)
FROM chatgpt_browser_agent_pairings WHERE pairing_code_hash=$1`, pairingHash[:], string(launch)).Scan(
			&accountID, &profileID, &adminID, &storedHash, &failedAttempts, &expiresAt, &settingsMatch,
		)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return browserAgentPairingError(chatgptbrowseragent.ReasonPairingInvalid)
			}
			return chatgptbrowseragent.NewConnectionErrorWithReason(chatgptbrowseragent.CodeRetryable, chatgptbrowseragent.ReasonGatewayLookupFailed, err, 0)
		}
		if reason := browserAgentPairingRejection(time.Now(), expiresAt, failedAttempts, profileID, hello.ProfileID, storedHash, pairingHash[:], settingsMatch && hello.Settings.Valid()); reason != "" {
			return browserAgentPairingError(reason)
		}
		agentID, err = browserAgentRandomUUID()
		if err != nil {
			return err
		}
		nonce, nonceErr := browserAgentRandomToken(32)
		if nonceErr != nil {
			return nonceErr
		}
		challengeTimestamp := time.Now().Unix()
		if err := writeBrowserAgentFrame(conn, browserAgentFrame{
			Type: "pair_challenge", Protocol: chatgptbrowseragent.BindingProtocol, AgentID: agentID, AccountID: accountID,
			ProfileID: profileID, Nonce: nonce, Timestamp: challengeTimestamp,
			ExpiresAt: time.Now().Add(60 * time.Second).Unix(),
		}); err != nil {
			return err
		}
		_ = conn.SetReadDeadline(time.Now().Add(15 * time.Second))
		proof, proofErr := readBrowserAgentFrame(conn)
		if proofErr != nil {
			return fmt.Errorf("read Browser Agent pairing proof: %w", proofErr)
		}
		if proof.Type != "pair_proof" || proof.AgentID != agentID ||
			proof.Nonce != nonce || !verifyBrowserAgentProof(ed25519.PublicKey(publicKey), agentID, accountID, profileID, nonce, proof.Timestamp, proof.Signature) {
			_, _ = s.db.ExecContext(ctx, `
UPDATE chatgpt_browser_agent_pairings
SET failed_attempts=failed_attempts+1
WHERE pairing_code_hash=$1 AND failed_attempts<5`, pairingHash[:])
			_, _ = s.db.ExecContext(ctx, `
DELETE FROM chatgpt_browser_agent_pairings
WHERE pairing_code_hash=$1 AND failed_attempts>=5`, pairingHash[:])
			return browserAgentPairingError(chatgptbrowseragent.ReasonPairingProofInvalid)
		}
		if delta := time.Now().Unix() - proof.Timestamp; delta < -60 || delta > 60 {
			_, _ = s.db.ExecContext(ctx, "UPDATE chatgpt_browser_agent_pairings SET failed_attempts=failed_attempts+1 WHERE pairing_code_hash=$1 AND failed_attempts<5", pairingHash[:])
			_, _ = s.db.ExecContext(ctx, "DELETE FROM chatgpt_browser_agent_pairings WHERE pairing_code_hash=$1 AND failed_attempts>=5", pairingHash[:])
			return browserAgentPairingError(chatgptbrowseragent.ReasonPairingClockMismatch)
		}
		rawToken, err = browserAgentRandomToken(32)
		if err != nil {
			return err
		}
		tokenHash := sha256.Sum256([]byte(rawToken))
		if err := writeBrowserAgentFrame(conn, browserAgentFrame{
			Type: "credential_offer", Protocol: chatgptbrowseragent.BindingProtocol,
			AgentID: agentID, AccountID: accountID, ProfileID: profileID,
			Nonce: nonce, AgentToken: rawToken,
		}); err != nil {
			return err
		}
		_ = conn.SetReadDeadline(time.Now().Add(15 * time.Second))
		receipt, err := readBrowserAgentFrame(conn)
		if err != nil {
			return fmt.Errorf("read Browser Agent credential receipt: %w", err)
		}
		if err := validateBrowserAgentCredentialReceipt(receipt, agentID, accountID, profileID, nonce, rawToken, ed25519.PublicKey(publicKey), time.Now()); err != nil {
			return err
		}
		if err := func() error {
			s.mu.Lock()
			defer s.mu.Unlock()
			if s.ownerLost.Load() {
				return errors.New("browser agent gateway ownership lost")
			}
			tx, txErr := s.db.BeginTx(ctx, nil)
			if txErr != nil {
				return txErr
			}
			var lockedOwner int64
			var lockedProfile string
			var lockedHash []byte
			var lockedExpiry time.Time
			var lockedAttempts int
			txErr = tx.QueryRowContext(ctx, `
SELECT created_by_admin_id, profile_id, pairing_code_hash, expires_at, failed_attempts
FROM chatgpt_browser_agent_pairings
WHERE account_id=$1 AND launch_settings=$2::jsonb FOR UPDATE`, accountID, string(launch)).Scan(
				&lockedOwner, &lockedProfile, &lockedHash, &lockedExpiry, &lockedAttempts,
			)
			if txErr != nil {
				_ = tx.Rollback()
				if errors.Is(txErr, sql.ErrNoRows) {
					return browserAgentPairingError(chatgptbrowseragent.ReasonPairingSuperseded)
				}
				return fmt.Errorf("recheck Browser Agent pairing intent: %w", txErr)
			}
			if !hello.Settings.Valid() || lockedOwner != adminID || lockedProfile != profileID ||
				time.Now().After(lockedExpiry) || lockedAttempts >= 5 ||
				subtle.ConstantTimeCompare(lockedHash, pairingHash[:]) != 1 {
				_ = tx.Rollback()
				return browserAgentPairingError(chatgptbrowseragent.ReasonPairingSuperseded)
			}
			if _, txErr = tx.ExecContext(ctx, `
INSERT INTO chatgpt_browser_agents
(id, account_id, profile_id, device_id, device_public_key, device_token_hash, created_by_admin_id, status, created_at, updated_at, launch_settings)
VALUES ($1::uuid, $2, $3, $4, $5, $6, $7, 'paired', NOW(), NOW(), $8::jsonb)`,
				agentID, accountID, profileID, hello.DeviceID, publicKey, tokenHash[:], adminID, string(launch),
			); txErr != nil {
				_ = tx.Rollback()
				return fmt.Errorf("persist Browser Agent pairing: %w", txErr)
			}
			result, txErr := tx.ExecContext(ctx, "DELETE FROM chatgpt_browser_agent_pairings WHERE account_id=$1 AND pairing_code_hash=$2", accountID, pairingHash[:])
			if txErr != nil {
				_ = tx.Rollback()
				return txErr
			}
			affected, txErr := result.RowsAffected()
			if txErr != nil {
				_ = tx.Rollback()
				return txErr
			}
			if affected != 1 {
				_ = tx.Rollback()
				return browserAgentPairingError(chatgptbrowseragent.ReasonPairingSuperseded)
			}
			if txErr = tx.Commit(); txErr != nil {
				return txErr
			}
			return nil
		}(); err != nil {
			return err
		}
		// The local file was acknowledged before the code was consumed.
		// Losing the final acknowledgement is recoverable with the saved token.
	} else {
		agentID = strings.TrimSpace(hello.AgentID)
		rawToken := strings.TrimSpace(hello.AgentToken)
		if agentID == "" || rawToken == "" || len(rawToken) > 256 {
			return browserAgentCredentialError("Browser Agent reconnect requires its stored device credential")
		}
		var storedTokenHash, storedPublicKey []byte
		var registeredDeviceID string
		var matches bool
		err = s.db.QueryRowContext(ctx, `
SELECT account_id, profile_id, device_id, device_token_hash, device_public_key,
       created_by_admin_id, COALESCE(chatgpt_user_id_hash, ''::bytea), COALESCE(launch_settings=$2::jsonb, false)
FROM chatgpt_browser_agents WHERE id=$1::uuid`, agentID, string(launch)).Scan(
			&accountID, &profileID, &registeredDeviceID, &storedTokenHash, &storedPublicKey,
			&adminID, &expectedIdentityHash, &matches,
		)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return browserAgentCredentialError("Browser Agent device credential is not registered")
			}
			return fmt.Errorf("look up Browser Agent device credential: %w", err)
		}
		if !matches {
			return chatgptbrowseragent.NewConnectionError(chatgptbrowseragent.CodeProtocolIncompatible, nil, 0)
		}
		actualTokenHash := sha256.Sum256([]byte(rawToken))
		if profileID != hello.ProfileID || registeredDeviceID != hello.DeviceID ||
			subtle.ConstantTimeCompare(storedTokenHash, actualTokenHash[:]) != 1 ||
			subtle.ConstantTimeCompare(storedPublicKey, publicKey) != 1 {
			return browserAgentCredentialError("Browser Agent device credential or public key is invalid")
		}
		nonce, nonceErr := browserAgentRandomToken(32)
		if nonceErr != nil {
			return nonceErr
		}
		challengeTimestamp := time.Now().Unix()
		if err := writeBrowserAgentFrame(conn, browserAgentFrame{
			Type: "agent_challenge", Protocol: chatgptbrowseragent.BindingProtocol, AgentID: agentID, AccountID: accountID,
			ProfileID: profileID, Nonce: nonce, Timestamp: challengeTimestamp,
			ExpiresAt: time.Now().Add(60 * time.Second).Unix(),
		}); err != nil {
			return err
		}
		_ = conn.SetReadDeadline(time.Now().Add(15 * time.Second))
		proof, proofErr := readBrowserAgentFrame(conn)
		if proofErr != nil {
			return fmt.Errorf("read Browser Agent reconnect proof: %w", proofErr)
		}
		if proof.Type != "agent_proof" || proof.AgentID != agentID ||
			proof.Nonce != nonce || !verifyBrowserAgentProof(ed25519.PublicKey(storedPublicKey), agentID, accountID, profileID, nonce, proof.Timestamp, proof.Signature) {
			return browserAgentCredentialError("Browser Agent reconnect proof was invalid")
		}
		if delta := time.Now().Unix() - proof.Timestamp; delta < -60 || delta > 60 {
			return errors.New("browser agent reconnect proof timestamp is outside the allowed window")
		}
	}

	session := &browserAgentSession{
		connectionID: newChatGPTWebID(),
		conn:         conn, accountID: accountID, agentID: agentID, profileID: profileID,
		adminID: adminID, publicKey: append(ed25519.PublicKey(nil), publicKey...),
		pending: make(map[string]chan browserAgentFrame), cancelled: make(map[string]time.Time), closed: make(chan struct{}),
	}
	session.lastBeat.Store(time.Now().UnixNano())
	session.lastLeaseRefresh.Store(time.Now().UnixNano())
	s.mu.Lock()
	old := s.sessions[accountID]
	if s.ownerLost.Load() {
		s.mu.Unlock()
		return errors.New("browser agent gateway ownership lost")
	}
	// Recheck after the proof: revocation may have raced the handshake.
	var registered bool
	if err := s.db.QueryRowContext(ctx, `
SELECT EXISTS(SELECT 1 FROM chatgpt_browser_agents WHERE id=$1::uuid AND account_id=$2 AND profile_id=$3 AND created_by_admin_id=$4)
`, agentID, accountID, profileID, adminID).Scan(&registered); err != nil {
		s.mu.Unlock()
		return err
	}
	if !registered {
		s.mu.Unlock()
		return browserAgentCredentialError("Browser Agent registration no longer exists")
	}
	if err := s.markAccountUnavailable(ctx, accountID, "agent_not_ready"); err != nil {
		s.mu.Unlock()
		return err
	}
	if old != nil {
		old.close()
	}
	s.sessions[accountID] = session
	activeSession = session
	s.mu.Unlock()
	defer func() {
		session.ready.Store(false)
		if serveErr != nil && ctx.Err() == nil {
			frame := browserAgentConnectionErrorFrame(serveErr)
			frame.AgentID, frame.AccountID, frame.ProfileID = session.agentID, session.accountID, session.profileID
			_ = session.write(frame)
		}
		session.close()
		s.mu.Lock()
		wasCurrent := s.sessions[accountID] == session
		if wasCurrent {
			delete(s.sessions, accountID)
		}
		if wasCurrent {
			// Hold the registry lock across the bounded cleanup: a new session
			// must not be activated and then overwritten by an old disconnect.
			cleanupCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_, _ = s.db.ExecContext(cleanupCtx, `
UPDATE chatgpt_browser_agents
SET status=CASE WHEN status IN ('active','pending_confirmation','identity_pending','paired') THEN 'agent_offline' ELSE status END,
    blocked_reason=CASE WHEN status IN ('active','pending_confirmation','identity_pending','paired') THEN 'agent_offline' ELSE blocked_reason END,
    state_changed_at=CASE WHEN status IN ('active','pending_confirmation','identity_pending','paired') THEN NOW() ELSE state_changed_at END,
    lease_expires_at=NOW(), updated_at=NOW()
WHERE id=$1::uuid`, agentID)
			_ = s.markAccountUnavailable(cleanupCtx, accountID, "browser_agent_offline")
		}
		s.mu.Unlock()
	}()
	frameType := "welcome"
	if isPairing {
		frameType = "paired"
	}
	if err := session.write(browserAgentFrame{
		Type: frameType, Protocol: chatgptbrowseragent.BindingProtocol, AgentID: agentID, AccountID: accountID, ProfileID: profileID,
	}); err != nil {
		return err
	}
	if err := s.withCurrentBrowserSession(session, func() error {
		if isPairing {
			if _, err := s.db.ExecContext(ctx, "UPDATE chatgpt_browser_agents SET status='identity_pending', state_changed_at=NOW() WHERE id=$1::uuid AND status='paired'", agentID); err != nil {
				return err
			}
		}
		session.stateMu.Lock()
		defer session.stateMu.Unlock()
		return s.issueIdentityChallenge(session)
	}); err != nil {
		return err
	}
	_ = conn.SetReadDeadline(time.Now().Add(browserAgentLeaseTTL))
	// WebSocket control Pong is transport-level only. The scoped JSON
	// heartbeat is the lease authority and refreshes the database lease.
	pingDone := make(chan struct{})
	go session.pingLoop(pingDone)
	defer close(pingDone)

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-session.closed:
			return nil
		default:
		}
		_, payload, readErr := conn.ReadMessage()
		if readErr != nil {
			return readErr
		}
		s.mu.RLock()
		current := s.sessions[accountID] == session
		s.mu.RUnlock()
		if !current {
			return nil
		}
		var frame browserAgentFrame
		if err := chatgptbrowseragent.DecodeConnectionFrame(payload, &frame); err != nil {
			return session.protocolError()
		}
		if !validBrowserAgentInboundFrameBounds(frame) {
			return session.protocolError()
		}
		if frame.Type == "" {
			return chatgptbrowseragent.NewConnectionError(chatgptbrowseragent.CodeUnknown, nil, 0)
		}
		switch frame.Type {
		case "heartbeat":
			if !browserAgentFrameMatchesSession(frame, session) {
				return session.protocolError()
			}
			if err := s.refreshBrowserAgentLease(ctx, session); err != nil {
				return err
			}
		case "identity":
			if frame.Identity == nil || !validBrowserAgentIdentity(*frame.Identity) {
				return errors.New("browser agent sent an invalid identity projection")
			}
			if err := s.acceptIdentity(ctx, session, frame); err != nil {
				return err
			}
		case "profile_offline":
			if frame.AgentID != agentID || frame.AccountID != accountID || frame.ProfileID != profileID {
				return errors.New("profile notification scope mismatch")
			}
			frame.ErrorCode = "profile_offline"
			return s.suspendIdentity(ctx, session, frame)
		case "identity_required", "identity_unavailable":
			if !browserAgentFrameMatchesSession(frame, session) {
				return session.protocolError()
			}
			if err := s.suspendIdentity(ctx, session, frame); err != nil {
				return err
			}
		case "ready":
			if err := s.activateIdentity(ctx, session, frame); err != nil {
				return err
			}
		case "response", "result":
			if !browserAgentFrameMatchesSession(frame, session) || !validBrowserAgentRequestFrame(frame) {
				return session.protocolError()
			}
			if len(frame.Data) > 64<<10 || len(frame.Headers) > 8 || len(frame.Error) > 512 {
				return errors.New("oversized browser response frame")
			}
			if !session.deliver(frame) {
				if session.wasCancelledRequest(frame.RequestID) {
					continue
				}
				return session.protocolError()
			}
		case "pong":
			// Legacy JSON acknowledgements are treated as scoped heartbeats.
			if !browserAgentFrameMatchesSession(frame, session) {
				return session.protocolError()
			}
			if err := s.refreshBrowserAgentLease(ctx, session); err != nil {
				return err
			}
		default:
			return session.protocolError()
		}
		session.lastBeat.Store(time.Now().UnixNano())
		_ = conn.SetReadDeadline(time.Now().Add(browserAgentLeaseTTL))
	}
}

func browserAgentLeaseRefreshDue(last int64, now time.Time) bool {
	return last == 0 || now.Sub(time.Unix(0, last)) >= browserAgentLeaseRefreshMinInterval
}

func (s *BrowserAgentService) refreshBrowserAgentLease(ctx context.Context, session *browserAgentSession) error {
	if s == nil || session == nil {
		return errors.New("browser agent session is unavailable")
	}
	now := time.Now()
	for {
		last := session.lastLeaseRefresh.Load()
		if !browserAgentLeaseRefreshDue(last, now) {
			return nil
		}
		if session.lastLeaseRefresh.CompareAndSwap(last, now.UnixNano()) {
			if err := s.withCurrentBrowserSession(session, func() error {
				result, err := s.db.ExecContext(ctx, `
UPDATE chatgpt_browser_agents SET last_seen_at=NOW(), lease_expires_at=NOW()+($2 * INTERVAL '1 second'), updated_at=NOW()
WHERE id=$1::uuid`, session.agentID, int(browserAgentLeaseTTL.Seconds()))
				if err != nil {
					return fmt.Errorf("refresh Browser Agent lease: %w", err)
				}
				updated, err := result.RowsAffected()
				if err != nil || updated != 1 {
					return browserAgentCredentialError("Browser Agent registration is no longer active")
				}
				if !session.ready.Load() {
					if err := s.markAccountUnavailable(ctx, session.accountID, "agent_not_ready"); err != nil {
						return fmt.Errorf("keep unverified Browser Agent account out of scheduling: %w", err)
					}
				}
				return nil
			}); err != nil {
				session.lastLeaseRefresh.CompareAndSwap(now.UnixNano(), last)
				return err
			}
			return nil
		}
	}
}

func validBrowserAgentInboundFrameBounds(frame browserAgentFrame) bool {
	if len(frame.ErrorCode) > 64 || len(frame.Error) > 512 || len(frame.Nonce) > 64 ||
		len(frame.Signature) > 128 || len(frame.RequestID) > 36 ||
		len(frame.PairingCode) > 128 || len(frame.AgentToken) > 256 ||
		len(frame.DeviceID) > 128 || len(frame.PublicKey) > 128 ||
		len(frame.ExpectedUserID) > 128 || len(frame.OperationID) > 64 ||
		frame.BodyBase64 != "" || len(frame.Data) > 64<<10 || len(frame.Headers) > 8 {
		return false
	}
	if frame.Identity != nil && (len(frame.Identity.ID) > 128 || len(frame.Identity.Email) > 320 || len(frame.Identity.Name) > 256) {
		return false
	}
	return true
}

func browserAgentFrameMatchesSession(frame browserAgentFrame, session *browserAgentSession) bool {
	return session != nil && frame.AgentID == session.agentID &&
		frame.AccountID == session.accountID && frame.ProfileID == session.profileID
}

func validBrowserAgentResultErrorCode(code string) bool {
	switch code {
	case "", chatgptbrowseragent.CodeRateLimited, "response_too_large", "unsupported_upstream_version",
		"reauth_required", chatgptbrowseragent.CodeInteractionRequired, chatgptbrowseragent.CodeIdentityMismatch,
		"identity_not_bound":
		return true
	default:
		return false
	}
}

func validBrowserAgentRequestFrame(frame browserAgentFrame) bool {
	if len(frame.RequestID) != 36 {
		return false
	}
	for i, r := range frame.RequestID {
		switch i {
		case 8, 13, 18, 23:
			if r != '-' {
				return false
			}
		default:
			if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
				return false
			}
		}
	}
	if frame.Type == "result" {
		if frame.EventType != "" || len(frame.Data) != 0 || len(frame.Headers) != 0 ||
			len(frame.Error) > 512 || frame.Status < 0 || frame.Status > 599 ||
			(frame.Status > 0 && frame.Status < 400) ||
			(frame.Status >= 400 && frame.Error == "" && frame.ErrorCode == "") ||
			frame.RetryAfterMS != 0 || !validBrowserAgentResultErrorCode(frame.ErrorCode) {
			return false
		}
		return !strings.ContainsAny(frame.Error, "\r\n\x00") && len(frame.ErrorCode) <= 64 &&
			!strings.ContainsAny(frame.ErrorCode, "\r\n\x00")
	}
	if frame.Type != "response" || (frame.EventType != "headers" && frame.EventType != "chunk") ||
		frame.Error != "" || frame.ErrorCode != "" || frame.RetryAfterMS != 0 {
		return false
	}
	if frame.EventType == "headers" {
		if frame.Status < 200 || frame.Status > 599 || len(frame.Data) != 0 || len(frame.Headers) > 8 {
			return false
		}
		for name, value := range frame.Headers {
			switch name {
			case "content-type", "retry-after", "x-request-id", "openai-processing-ms", "openai-model":
			default:
				return false
			}
			if len(value) > 4096 || strings.ContainsAny(name+value, "\r\n\x00") {
				return false
			}
		}
		return true
	}
	return frame.Status == 0 && len(frame.Headers) == 0 && len(frame.Data) <= 64<<10
}

func writeBrowserAgentFrame(conn *websocket.Conn, frame browserAgentFrame) error {
	if conn == nil {
		return errors.New("browser agent connection is nil")
	}
	if err := conn.SetWriteDeadline(time.Now().Add(10 * time.Second)); err != nil {
		return err
	}
	return conn.WriteJSON(frame)
}

func readBrowserAgentFrame(conn *websocket.Conn) (browserAgentFrame, error) {
	var frame browserAgentFrame
	_, payload, err := conn.ReadMessage()
	if err != nil {
		return frame, err
	}
	if err := chatgptbrowseragent.DecodeConnectionFrame(payload, &frame); err != nil {
		return frame, err
	}
	if !validBrowserAgentInboundFrameBounds(frame) {
		return frame, chatgptbrowseragent.NewConnectionError(chatgptbrowseragent.CodeProtocolIncompatible, nil, 0)
	}
	if frame.Type == "" {
		return frame, chatgptbrowseragent.NewConnectionError(chatgptbrowseragent.CodeProtocolIncompatible, nil, 0)
	}
	return frame, nil
}

func browserAgentProofMessage(agentID string, accountID int64, profileID, nonce string, timestamp int64) []byte {
	return []byte(strings.Join([]string{
		"sub2api-browser-agent-proof-v1", agentID, strconv.FormatInt(accountID, 10),
		profileID, nonce, strconv.FormatInt(timestamp, 10),
	}, "\n"))
}

func browserAgentIdentityMessage(agentID string, accountID int64, profileID, nonce string, timestamp int64, identity browserAgentIdentity) []byte {
	encode := func(value string) string { return base64.RawURLEncoding.EncodeToString([]byte(value)) }
	return []byte(strings.Join([]string{
		"sub2api-browser-agent-identity-v1", agentID, strconv.FormatInt(accountID, 10),
		profileID, nonce, strconv.FormatInt(timestamp, 10),
		encode(identity.ID), encode(identity.Email), encode(identity.Name),
	}, "\n"))
}

func verifyBrowserAgentProof(publicKey ed25519.PublicKey, agentID string, accountID int64, profileID, nonce string, timestamp int64, encodedSignature string) bool {
	signature, err := base64.RawURLEncoding.DecodeString(encodedSignature)
	if err != nil || len(signature) != ed25519.SignatureSize || len(publicKey) != ed25519.PublicKeySize {
		return false
	}
	return ed25519.Verify(publicKey, browserAgentProofMessage(agentID, accountID, profileID, nonce, timestamp), signature)
}

func (s *BrowserAgentService) issueIdentityChallenge(session *browserAgentSession) error {
	nonce, err := browserAgentRandomToken(32)
	if err != nil {
		return err
	}
	session.identityNonce = nonce
	session.identityNonceExpiry = time.Now().Add(2 * time.Minute)
	return session.write(browserAgentFrame{
		Type: "identity_challenge", AgentID: session.agentID, AccountID: session.accountID,
		ProfileID: session.profileID, Nonce: nonce, Timestamp: time.Now().Unix(),
		ExpiresAt: session.identityNonceExpiry.Unix(),
	})
}

func validBrowserAgentIdentity(identity browserAgentIdentity) bool {
	return strings.TrimSpace(identity.ID) != "" && len(identity.ID) <= 256 &&
		len(identity.Email) <= 320 && len(identity.Name) <= 128 &&
		!strings.ContainsAny(identity.ID+identity.Email+identity.Name, "\r\n\x00")
}

// Hold the registry read lock through the mutation, not just its initial check.
// Registration, replacement and revocation take the write lock.
func (s *BrowserAgentService) withCurrentBrowserSession(session *browserAgentSession, mutate func() error) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.ownerLost.Load() || s.sessions[session.accountID] != session {
		return errors.New("stale browser agent session")
	}
	return mutate()
}

func (s *BrowserAgentService) acceptIdentity(ctx context.Context, session *browserAgentSession, frame browserAgentFrame) error {
	return s.withCurrentBrowserSession(session, func() error {
		session.stateMu.Lock()
		defer session.stateMu.Unlock()
		return s.acceptIdentityLocked(ctx, session, frame)
	})
}

func (s *BrowserAgentService) acceptIdentityLocked(ctx context.Context, session *browserAgentSession, frame browserAgentFrame) error {
	if frame.AgentID != session.agentID || frame.AccountID != session.accountID || frame.ProfileID != session.profileID ||
		frame.Identity == nil || !validBrowserAgentIdentity(*frame.Identity) {
		return errors.New("browser agent identity projection is invalid")
	}
	if frame.Nonce == "" || frame.Nonce != session.identityNonce || time.Now().After(session.identityNonceExpiry) {
		return errors.New("browser agent identity assertion nonce is invalid or expired")
	}
	delta := time.Now().Unix() - frame.Timestamp
	if delta < -60 || delta > 60 {
		return errors.New("browser agent identity assertion timestamp is outside the allowed window")
	}
	signature, err := base64.RawURLEncoding.DecodeString(frame.Signature)
	if err != nil || len(signature) != ed25519.SignatureSize ||
		!ed25519.Verify(session.publicKey, browserAgentIdentityMessage(
			session.agentID, session.accountID, session.profileID, frame.Nonce, frame.Timestamp, *frame.Identity,
		), signature) {
		return errors.New("browser agent identity assertion signature is invalid")
	}
	session.identityNonce = "" // A challenge is accepted at most once.
	identity := *frame.Identity
	identityHash := s.hashIdentityID(identity.ID)
	if len(identityHash) != sha256.Size {
		return errors.New("browser agent identity hashing is not configured")
	}

	var storedHash []byte
	var status string
	var identityConfirmedAt sql.NullTime
	var version string
	if err := s.db.QueryRowContext(ctx, `
SELECT COALESCE(chatgpt_user_id_hash, ''::bytea), status, identity_confirmed_at, COALESCE(identity_key_version, '')
FROM chatgpt_browser_agents WHERE id=$1::uuid`, session.agentID).Scan(&storedHash, &status, &identityConfirmedAt, &version); err != nil {
		return err
	}
	if len(storedHash) == 0 {
		result, err := s.db.ExecContext(ctx, `
UPDATE chatgpt_browser_agents
SET identity_key_version=$6, state_changed_at=NOW(), chatgpt_user_id_hash=$2, chatgpt_email=$3, chatgpt_name=$4, status=CASE WHEN status='interaction_required' THEN status ELSE 'pending_confirmation' END,
    last_seen_at=NOW(), lease_expires_at=NOW()+($5 * INTERVAL '1 second'), updated_at=NOW()
WHERE id=$1::uuid AND chatgpt_user_id_hash IS NULL`,
			session.agentID, identityHash, identity.Email, identity.Name, int(browserAgentLeaseTTL.Seconds()), s.keyVersion)
		if err != nil {
			return err
		}
		if n, err := result.RowsAffected(); err != nil || n != 1 {
			return errors.New("browser identity binding changed")
		}
		session.observe(identity.ID, identityHash, frame.Nonce)
		if err := s.markAccountUnavailable(ctx, session.accountID, "pending_user_confirmation"); err != nil {
			return fmt.Errorf("exclude Browser Agent account pending user confirmation: %w", err)
		}
		return session.write(browserAgentFrame{Type: "identity_received", AgentID: session.agentID, AccountID: session.accountID, ProfileID: session.profileID})
	}
	if version != s.keyVersion || len(storedHash) != sha256.Size || subtle.ConstantTimeCompare(storedHash, identityHash) != 1 {
		if _, err := s.db.ExecContext(ctx, "UPDATE chatgpt_browser_agents SET status='identity_mismatch', identity_confirmed_at=NULL, blocked_reason='identity_mismatch', state_changed_at=NOW(), updated_at=NOW() WHERE id=$1::uuid", session.agentID); err != nil {
			return fmt.Errorf("persist Browser Agent identity mismatch: %w", err)
		}
		session.ready.Store(false)
		if err := s.markAccountUnavailable(ctx, session.accountID, chatgptbrowseragent.CodeIdentityMismatch); err != nil {
			return fmt.Errorf("exclude Browser Agent account after identity mismatch: %w", err)
		}
		return chatgptbrowseragent.ErrIdentityMismatch
	}
	session.observe(identity.ID, identityHash, frame.Nonce)
	if !identityConfirmedAt.Valid || status == chatgptbrowseragent.CodeInteractionRequired {
		_, err := s.db.ExecContext(ctx, `
UPDATE chatgpt_browser_agents
SET chatgpt_email=$2, chatgpt_name=$3, state_changed_at=NOW(), status=CASE WHEN status='interaction_required' THEN status ELSE 'pending_confirmation' END, last_seen_at=NOW(),
    lease_expires_at=NOW()+($4 * INTERVAL '1 second'), updated_at=NOW()
WHERE id=$1::uuid AND (identity_confirmed_at IS NULL OR status='interaction_required')`,
			session.agentID, identity.Email, identity.Name, int(browserAgentLeaseTTL.Seconds()))
		if err != nil {
			return err
		}
		if err := s.markAccountUnavailable(ctx, session.accountID, "pending_user_confirmation"); err != nil {
			return fmt.Errorf("exclude Browser Agent account pending user confirmation: %w", err)
		}
		return session.write(browserAgentFrame{Type: "identity_received", AgentID: session.agentID, AccountID: session.accountID, ProfileID: session.profileID})
	}
	_, err = s.db.ExecContext(ctx, `
UPDATE chatgpt_browser_agents
SET chatgpt_email=$2, chatgpt_name=$3, status='identity_pending', state_changed_at=NOW(), last_seen_at=NOW(),
    lease_expires_at=NOW()+($4 * INTERVAL '1 second'), updated_at=NOW()
WHERE id=$1::uuid AND status <> 'interaction_required'`,
		session.agentID, identity.Email, identity.Name, int(browserAgentLeaseTTL.Seconds()))
	if err != nil {
		return err
	}
	return session.issueBinding()
}

// The caller holds stateMu. A new bind invalidates every earlier acknowledgement.
func (session *browserAgentSession) issueBinding() error {
	nonce, err := browserAgentRandomToken(32)
	if err != nil {
		return err
	}
	session.bindNonce = nonce
	session.bindUntil = time.Now().Add(2 * time.Minute)
	return session.write(browserAgentFrame{
		Type: "bind", AgentID: session.agentID, AccountID: session.accountID, ProfileID: session.profileID,
		Nonce: nonce, ExpiresAt: session.bindUntil.Unix(), ExpectedUserID: session.identityID,
	})
}

func (session *browserAgentSession) consumeReady(frame browserAgentFrame) bool {
	if frame.Type != "ready" || frame.Nonce == "" || frame.Nonce != session.bindNonce ||
		!time.Now().Before(session.bindUntil) || frame.AgentID != session.agentID ||
		frame.AccountID != session.accountID || frame.ProfileID != session.profileID ||
		frame.ExpectedUserID == "" || frame.ExpectedUserID != session.identityID {
		return false
	}
	session.bindNonce = ""
	return true
}

func browserAgentRandomUUID() (string, error) {
	token, err := browserAgentRandomToken(16)
	if err != nil {
		return "", err
	}
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) != 16 {
		return "", errors.New("could not generate Browser Agent identifier")
	}
	raw[6] = (raw[6] & 0x0f) | 0x40
	raw[8] = (raw[8] & 0x3f) | 0x80
	encoded := fmt.Sprintf("%x-%x-%x-%x-%x", raw[0:4], raw[4:6], raw[6:8], raw[8:10], raw[10:16])
	return encoded, nil
}

func (s *BrowserAgentService) Execute(ctx context.Context, accountID int64, operation chatgptbrowseragent.OperationID, body []byte, emit func(chatgptbrowseragent.ResponseEvent) error) error {
	if operation == chatgptbrowseragent.OperationDotUIProbe {
		return errors.New("dot UI probe requires the explicit owner operation")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if s == nil || s.ownerLost.Load() || accountID <= 0 || emit == nil {
		return errors.New("invalid Browser Agent execution request")
	}
	if policy, pinned := browserAgentPolicy(ctx); pinned && policy.AccountID != accountID {
		return errors.New("requested operation does not belong to the pinned browser account")
	}
	s.mu.RLock()
	session := s.sessions[accountID]
	if captured, ok := ctx.Value(browserAgentSessionKey{}).(*browserAgentSession); ok && captured != session {
		s.mu.RUnlock()
		return errors.New("pinned browser session changed before dispatch")
	}
	if s.ownerLost.Load() {
		s.mu.RUnlock()
		return errors.New("browser agent gateway ownership lost")
	}
	if !browserSessionAvailable(session) || session.accountID != accountID || session.revoked.Load() {
		// HasBinding and the session lifecycle own scheduler mutations.
		// A stale dispatch after Revoke must not recreate a removed block.
		s.mu.RUnlock()
		return errBrowserAgentOffline
	}
	s.mu.RUnlock()
	if operation == chatgptbrowseragent.OperationConversationCreate || operation == chatgptbrowseragent.MultimodalV2 {
		// Pin discovery and generation to the same authenticated session. Never
		// reuse another account's catalog or dispatch after a reconnect.
		var request struct {
			Model string `json:"model"`
		}
		if !strictjson.Object(body) || json.Unmarshal(body, &request) != nil ||
			request.Model == "" || strings.TrimSpace(request.Model) != request.Model {
			return &chatgptweb.UpstreamError{StatusCode: http.StatusBadRequest}
		}
		models, err := readBrowserCatalog(ctx, session.execute)
		if err != nil {
			return err
		}
		s.mu.RLock()
		current := s.sessions[accountID] == session && !s.ownerLost.Load() && browserSessionAvailable(session) && !session.revoked.Load()
		s.mu.RUnlock()
		if !current {
			return errors.New("browser session changed during model admission")
		}
		allowed := false
		for _, model := range models {
			if model.ID == request.Model {
				allowed = true
				break
			}
		}
		if !allowed {
			return &chatgptweb.UpstreamError{StatusCode: http.StatusBadRequest}
		}
	}
	return session.execute(ctx, operation, body, emit)
}

func (s *BrowserAgentService) Models(ctx context.Context, accountID int64) ([]chatgptweb.Model, error) {
	return readBrowserCatalog(ctx, func(ctx context.Context, op chatgptbrowseragent.OperationID, body []byte, emit func(chatgptbrowseragent.ResponseEvent) error) error {
		return s.Execute(ctx, accountID, op, body, emit)
	})
}

func readBrowserCatalog(ctx context.Context, dispatch func(context.Context, chatgptbrowseragent.OperationID, []byte, func(chatgptbrowseragent.ResponseEvent) error) error) ([]chatgptweb.Model, error) {
	var body bytes.Buffer
	status := 0
	err := dispatch(ctx, chatgptbrowseragent.OperationModelsList, nil, func(event chatgptbrowseragent.ResponseEvent) error {
		if event.Type == "headers" {
			status = event.Status
		}
		if event.Type == "chunk" {
			if body.Len()+len(event.Data) > 4<<20 {
				return chatgptbrowseragent.ErrResponseTooLarge
			}
			_, _ = body.WriteString(event.Data)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, &chatgptweb.UpstreamError{StatusCode: status}
	}
	models, err := chatgptweb.ParseModels(body.Bytes())
	if err != nil || len(models) == 0 {
		return nil, chatgptbrowseragent.ErrUnsupportedUpstream
	}
	return models, nil
}

func (s *BrowserAgentService) Stream(ctx context.Context, accountID int64, model string, messages []chatgptweb.Message, emit func(chatgptweb.Event) error) (result error) {
	op, body, err := browserTurn(ctx, model, messages)
	if err != nil {
		return &chatgptweb.UpstreamError{StatusCode: http.StatusBadRequest}
	}
	defer clear(body)
	if op == chatgptbrowseragent.MultimodalV2 {
		// Once the Agent can start uploading, never replay on another account.
		defer func() {
			if result != nil {
				result = &chatgptweb.AttachmentTurnError{Err: result}
			}
		}()
	}
	reader, writer := io.Pipe()
	parseDone := make(chan error, 1)
	go func() {
		parseErr := parseBrowserConversation(reader, emit)
		parseDone <- parseErr
		_ = reader.CloseWithError(parseErr)
	}()
	status := 0
	var errorBytes int
	err = s.Execute(ctx, accountID, op, body, func(event chatgptbrowseragent.ResponseEvent) error {
		switch event.Type {
		case "headers":
			status = event.Status
		case "chunk":
			if status >= 400 {
				errorBytes += len(event.Data)
				if errorBytes > 64<<10 {
					return errors.New("ChatGPT Web error response exceeds the size limit")
				}
				return nil
			}
			_, writeErr := writer.Write([]byte(event.Data))
			return writeErr
		}
		return nil
	})
	_ = writer.Close()
	if err != nil {
		_ = reader.CloseWithError(err)
		<-parseDone
		return err
	}
	if status < 200 || status >= 300 {
		<-parseDone
		return &chatgptweb.UpstreamError{StatusCode: status, Message: "browser upstream request failed"}
	}
	return <-parseDone
}

func browserAgentResultError(response browserAgentFrame) error {
	if response.Error == "" && response.ErrorCode == "" && response.Status < 400 {
		return nil
	}
	response.Error = "browser operation failed"
	if response.Status >= 400 {
		return &chatgptweb.UpstreamError{StatusCode: response.Status, Message: response.Error}
	}
	switch response.ErrorCode {
	case chatgptbrowseragent.CodeRateLimited:
		return &chatgptweb.UpstreamError{StatusCode: http.StatusTooManyRequests, Message: response.Error}
	case "response_too_large":
		return chatgptbrowseragent.ErrResponseTooLarge
	case "unsupported_upstream_version":
		return chatgptbrowseragent.ErrUnsupportedUpstream
	case "reauth_required":
		return &chatgptweb.UpstreamError{StatusCode: http.StatusUnauthorized, Message: response.Error}
	case chatgptbrowseragent.CodeInteractionRequired:
		return &chatgptweb.UpstreamError{StatusCode: http.StatusForbidden, Message: response.Error}
	case chatgptbrowseragent.CodeIdentityMismatch:
		return chatgptbrowseragent.ErrIdentityMismatch
	case "identity_not_bound":
		return chatgptbrowseragent.ErrIdentityNotBound
	default:
		return errors.New(response.Error)
	}
}

// Dot-local failures travel in the v5 bounded Error field, so older
// gateways preserve connectivity and report a generic error. Only interpret
// these values for a Dot operation; ordinary model errors stay unchanged.
func browserAgentOperationResultError(operation chatgptbrowseragent.OperationID, response browserAgentFrame) error {
	if operation == chatgptbrowseragent.OperationDotUIProbe && response.ErrorCode == "" && response.Status < 400 {
		switch response.Error {
		case chatgptbrowseragent.CodeDotUIUnavailable:
			return chatgptbrowseragent.ErrDotUIUnavailable
		case chatgptbrowseragent.CodeDotUIInteraction:
			return chatgptbrowseragent.ErrDotUIInteractionRequired
		case chatgptbrowseragent.CodeDotUIBusy:
			return chatgptbrowseragent.ErrDotUIBusy
		case chatgptbrowseragent.CodeDotUITimeout:
			return context.DeadlineExceeded
		}
	}
	return browserAgentResultError(response)
}

func (session *browserAgentSession) write(frame browserAgentFrame) error {
	session.writeMu.Lock()
	defer session.writeMu.Unlock()
	_ = session.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return session.conn.WriteJSON(frame)
}

// Check cancellation again under the writer lock so a Dot probe queued behind
// another WSS frame cannot navigate after the caller has canceled.
func (session *browserAgentSession) writeDotProbe(ctx context.Context, frame browserAgentFrame) error {
	session.writeMu.Lock()
	defer session.writeMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if session.revoked.Load() || !browserSessionAvailable(session) {
		return errBrowserAgentOffline
	}
	select {
	case <-session.closed:
		return errBrowserAgentOffline
	default:
	}
	deadline := time.Now().Add(10 * time.Second)
	if limit, ok := ctx.Deadline(); ok && limit.Before(deadline) {
		deadline = limit
	}
	if err := session.conn.SetWriteDeadline(deadline); err != nil {
		return err
	}
	return session.conn.WriteJSON(frame)
}

func (session *browserAgentSession) close() {
	session.closeOnce.Do(func() {
		session.ready.Store(false)
		close(session.closed)
		_ = session.conn.Close()
		session.pendingMu.Lock()
		for id := range session.pending {
			delete(session.pending, id)
		}
		session.pendingMu.Unlock()
	})
}

func (session *browserAgentSession) protocolError() error {
	err := chatgptbrowseragent.NewConnectionError(chatgptbrowseragent.CodeProtocolIncompatible, nil, 0)
	if session != nil {
		frame := browserAgentConnectionErrorFrame(err)
		frame.AgentID = session.agentID
		frame.AccountID = session.accountID
		frame.ProfileID = session.profileID
		_ = session.write(frame)
		session.close()
	}
	return err
}

func (session *browserAgentSession) markCancelledRequest(requestID string) {
	if session == nil || requestID == "" {
		return
	}
	now := time.Now()
	session.pendingMu.Lock()
	defer session.pendingMu.Unlock()
	if stop := session.deliveryStops[requestID]; stop != nil {
		close(stop)
		delete(session.deliveryStops, requestID)
	}
	if session.cancelled == nil {
		session.cancelled = make(map[string]time.Time)
	}
	for id, expiresAt := range session.cancelled {
		if !now.Before(expiresAt) {
			delete(session.cancelled, id)
		}
	}
	if len(session.cancelled) >= browserAgentMaxCancelledRequests {
		var oldestID string
		var oldestExpiry time.Time
		for id, expiresAt := range session.cancelled {
			if oldestID == "" || expiresAt.Before(oldestExpiry) {
				oldestID, oldestExpiry = id, expiresAt
			}
		}
		delete(session.cancelled, oldestID)
	}
	session.cancelled[requestID] = now.Add(browserAgentCancelledRequestTTL)
}

func (session *browserAgentSession) wasCancelledRequest(requestID string) bool {
	if session == nil || requestID == "" {
		return false
	}
	now := time.Now()
	session.pendingMu.Lock()
	defer session.pendingMu.Unlock()
	expiresAt, ok := session.cancelled[requestID]
	if !ok {
		return false
	}
	if !now.Before(expiresAt) {
		delete(session.cancelled, requestID)
		return false
	}
	return true
}

func (session *browserAgentSession) deliver(frame browserAgentFrame) bool {
	now := time.Now()
	session.pendingMu.Lock()
	if expiresAt, ok := session.cancelled[frame.RequestID]; ok {
		if now.Before(expiresAt) {
			session.pendingMu.Unlock()
			return false
		}
		delete(session.cancelled, frame.RequestID)
	}
	waiter := session.pending[frame.RequestID]
	stop := session.deliveryStops[frame.RequestID]
	session.pendingMu.Unlock()
	if waiter == nil {
		return false
	}
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	select {
	case waiter <- frame:
		return true
	case <-stop:
		return false
	case <-session.closed:
		return false
	case <-timer.C:
		if session.wasCancelledRequest(frame.RequestID) {
			return false
		}
		session.close()
		return false
	}
}

func (session *browserAgentSession) pingLoop(done <-chan struct{}) {
	ticker := time.NewTicker(browserAgentPingEvery)
	defer ticker.Stop()
	for {
		select {
		case <-done:
			return
		case <-session.closed:
			return
		case <-ticker.C:
			if time.Since(time.Unix(0, session.lastBeat.Load())) > browserAgentLeaseTTL {
				session.close()
				return
			}
			session.writeMu.Lock()
			_ = session.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
			err := session.conn.WriteMessage(websocket.PingMessage, nil)
			session.writeMu.Unlock()
			if err != nil {
				session.close()
				return
			}
		}
	}
}

func (session *browserAgentSession) execute(ctx context.Context, operation chatgptbrowseragent.OperationID, body []byte, emit func(chatgptbrowseragent.ResponseEvent) error) (resultErr error) {
	if ctx == nil {
		ctx = context.Background()
	}
	requestID, err := browserAgentRandomUUID()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	if _, pinned := browserAgentPolicy(ctx); pinned || operation == chatgptbrowseragent.OperationDotUIProbe {
		start := time.Now()
		defer func() {
			// No browser identity, payload, headers or raw error text.
			log := slog.DebugContext
			component := "browser_agent"
			dotCode := ""
			if operation == chatgptbrowseragent.OperationDotUIProbe {
				log = slog.InfoContext
				component = "audit.dot_connector"
				dotCode = chatgptbrowseragent.DotUIErrorCode(resultErr)
			}
			log(ctx, "pinned browser operation finished", "component", component,
				"request_id", requestID, "gateway_request_id", ctx.Value(browserGatewayRequestIDKey{}),
				"account_id", session.accountID, "connection_id", session.connectionID,
				"operation", operation, "duration_ms", time.Since(start).Milliseconds(),
				"canceled", errors.Is(ctx.Err(), context.Canceled),
				"timeout", errors.Is(ctx.Err(), context.DeadlineExceeded), "ok", resultErr == nil, "dot_error_code", dotCode)
		}()
	}
	if operation == chatgptbrowseragent.OperationDotUIProbe {
		if !chatgptbrowseragent.DotUIProbeEnabled() {
			return errors.New("dot UI probe disabled")
		}
		if _, err := chatgptbrowseragent.ValidateDotUIProbe(body); err != nil {
			return err
		}
	} else if operation != chatgptbrowseragent.OperationModelsList && operation != chatgptbrowseragent.OperationConversationCreate &&
		(operation != chatgptbrowseragent.MultimodalV2 || !chatgptbrowseragent.MediaEnabled()) {
		return errors.New("invalid browser operation")
	}
	remaining := chatgptbrowseragent.ResponseLimit(operation)
	headersSeen := false
	waiter := make(chan browserAgentFrame, 8)
	session.pendingMu.Lock()
	select {
	case <-session.closed:
		session.pendingMu.Unlock()
		return errors.New("browser agent connection is closed")
	default:
	}
	if !session.ready.Load() {
		session.pendingMu.Unlock()
		return errBrowserAgentOffline
	}
	if len(session.pending) >= 4 {
		session.pendingMu.Unlock()
		if operation == chatgptbrowseragent.OperationDotUIProbe {
			return chatgptbrowseragent.ErrDotUIBusy
		}
		return errBrowserAgentBusy
	}
	// A full reply queue must not stall other requests after its caller cancels.
	if session.deliveryStops == nil {
		session.deliveryStops = make(map[string]chan struct{})
	}
	session.deliveryStops[requestID] = make(chan struct{})
	session.pending[requestID] = waiter
	session.pendingMu.Unlock()
	defer func() {
		session.pendingMu.Lock()
		delete(session.pending, requestID)
		if stop := session.deliveryStops[requestID]; stop != nil {
			close(stop)
			delete(session.deliveryStops, requestID)
		}
		session.pendingMu.Unlock()
	}()
	frame := browserAgentFrame{Type: "request", AgentID: session.agentID, AccountID: session.accountID, ProfileID: session.profileID, RequestID: requestID, OperationID: string(operation)}
	if operation == chatgptbrowseragent.MultimodalV2 {
		body, err = chatgptbrowseragent.BindMediaTurn(body, chatgptbrowseragent.MediaScope{
			Account: session.accountID, Agent: session.agentID, Profile: session.profileID, Request: requestID,
		})
		if err != nil {
			return err
		}
		defer clear(body)
	}
	if len(body) > 0 {
		frame.BodyBase64 = base64.StdEncoding.EncodeToString(body)
	}
	if operation == chatgptbrowseragent.OperationDotUIProbe {
		if err := session.writeDotProbe(ctx, frame); err != nil {
			return err
		}
	} else if err := session.write(frame); err != nil {
		return err
	}
	for {
		select {
		case response, ok := <-waiter:
			select {
			case <-session.closed:
				return errors.New("browser agent connection closed during request")
			default:
			}
			if !ok || session.revoked.Load() {
				return errors.New("browser agent connection closed during request")
			}
			switch response.Type {
			case "response":
				if response.EventType == "headers" {
					if headersSeen {
						return session.protocolError()
					}
					headersSeen = true
				} else if !headersSeen {
					return session.protocolError()
				}
				event := chatgptbrowseragent.ResponseEvent{Type: response.EventType, Status: response.Status, Headers: response.Headers, Data: response.Data}
				if err := chatgptbrowseragent.ConsumeResponse(&remaining, event.Data); err != nil {
					session.markCancelledRequest(requestID)
					_ = session.write(browserAgentFrame{Type: "cancel", AgentID: session.agentID, AccountID: session.accountID, ProfileID: session.profileID, RequestID: requestID})
					return err
				}
				if err := emit(event); err != nil {
					session.markCancelledRequest(requestID)
					_ = session.write(browserAgentFrame{Type: "cancel", AgentID: session.agentID, AccountID: session.accountID, ProfileID: session.profileID, RequestID: requestID})
					return err
				}
			case "result":
				if response.Error == "" && response.ErrorCode == "" && response.Status < 400 && !headersSeen {
					return session.protocolError()
				}
				if err := browserAgentOperationResultError(operation, response); err != nil {
					return err
				}
				return nil
			}
		case <-ctx.Done():
			session.markCancelledRequest(requestID)
			_ = session.write(browserAgentFrame{Type: "cancel", AgentID: session.agentID, AccountID: session.accountID, ProfileID: session.profileID, RequestID: requestID})
			return ctx.Err()
		case <-session.closed:
			return errors.New("browser agent connection closed during request")
		}
	}
}

func browserIdentityConfig() ([]byte, string, error) {
	raw := os.Getenv("BROWSER_AGENT_IDENTITY_HASH_KEY")
	version := os.Getenv("BROWSER_AGENT_IDENTITY_HASH_KEY_VERSION")
	if version == "" {
		version = "1"
	}
	if raw == "" {
		// An unconfigured deployment must still serve non-browser accounts.
		return nil, version, nil
	}
	key, err := base64.StdEncoding.DecodeString(raw)
	if err != nil || len(key) < 32 || !validBrowserAgentProfile(version) {
		return nil, "", errors.New("invalid browser identity key or version")
	}
	return key, version, nil
}

func (session *browserAgentSession) observe(id string, hash []byte, nonce string) {
	session.identityID = id
	mac := hmac.New(sha256.New, hash)
	_, _ = mac.Write(browserAgentProofMessage(session.agentID, session.accountID, session.profileID, nonce, 0))
	session.confirmation = browserAgentIdentityFingerprint(mac.Sum(nil))
	session.confirmUntil = time.Now().Add(2 * time.Minute)
}

func (session *browserAgentSession) revoke() {
	session.revoked.Store(true)
	session.ready.Store(false)
	_ = session.write(browserAgentFrame{Type: "revoke", AgentID: session.agentID, AccountID: session.accountID, ProfileID: session.profileID})
	session.close()
}

func (s *BrowserAgentService) suspendIdentity(ctx context.Context, session *browserAgentSession, frame browserAgentFrame) error {
	return s.withCurrentBrowserSession(session, func() error {
		return s.suspendIdentityLocked(ctx, session, frame)
	})
}

func (s *BrowserAgentService) suspendIdentityLocked(ctx context.Context, session *browserAgentSession, frame browserAgentFrame) error {
	session.stateMu.Lock()
	defer session.stateMu.Unlock()
	if frame.Type == "identity_unavailable" && (frame.Nonce == "" || frame.Nonce != session.identityNonce || time.Now().After(session.identityNonceExpiry)) {
		return errors.New("invalid identity challenge")
	}
	session.ready.Store(false)
	session.identityID, session.confirmation, session.bindNonce = "", "", ""
	state := frame.ErrorCode
	switch state {
	case chatgptbrowseragent.CodeInteractionRequired, "reauth_required", chatgptbrowseragent.CodeIdentityMismatch, "profile_offline", chatgptbrowseragent.CodeProtocolIncompatible, "unsupported_upstream_version":
	default:
		state = "identity_pending"
	}
	if _, err := s.db.ExecContext(ctx, `
UPDATE chatgpt_browser_agents SET
 identity_confirmed_at=CASE WHEN $2 IN ('interaction_required','identity_mismatch','unsupported_upstream_version') THEN NULL ELSE identity_confirmed_at END,
 status=CASE WHEN status='interaction_required' THEN status ELSE $2 END,
 blocked_reason=CASE WHEN status='interaction_required' THEN status ELSE $2 END,
 state_changed_at=NOW(), updated_at=NOW()
WHERE id=$1::uuid`, session.agentID, state); err != nil {
		return err
	}
	if err := s.markAccountUnavailable(ctx, session.accountID, state); err != nil {
		return err
	}
	if frame.Type == "identity_required" {
		return s.issueIdentityChallenge(session)
	}
	return nil
}

func (s *BrowserAgentService) activateIdentity(ctx context.Context, session *browserAgentSession, frame browserAgentFrame) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	session.stateMu.Lock()
	defer session.stateMu.Unlock()
	if s.ownerLost.Load() || s.sessions[session.accountID] != session || !session.consumeReady(frame) {
		return errors.New("stale browser agent binding")
	}
	result, err := s.db.ExecContext(ctx, `
UPDATE chatgpt_browser_agents SET status='active', blocked_reason=NULL, state_changed_at=NOW(),
 last_seen_at=NOW(), lease_expires_at=NOW()+($2 * INTERVAL '1 second'), updated_at=NOW()
WHERE id=$1::uuid AND status='identity_pending' AND identity_confirmed_at IS NOT NULL
 AND chatgpt_user_id_hash=$3 AND identity_key_version=$4 AND lease_expires_at>NOW()`,
		session.agentID, int(browserAgentLeaseTTL.Seconds()), s.hashIdentityID(session.identityID), s.keyVersion)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return errors.New("browser agent binding expired or changed")
	}
	if err := s.clearAccountUnavailable(ctx, session.accountID); err != nil {
		return err
	}
	if err := session.write(browserAgentFrame{
		Type: "ready_ack", AgentID: session.agentID, AccountID: session.accountID,
		ProfileID: session.profileID, Nonce: frame.Nonce,
	}); err != nil {
		return err
	}
	session.ready.Store(true)
	return nil
}

func parseBrowserConversation(reader io.Reader, emit func(chatgptweb.Event) error) error {
	if emit == nil {
		return errors.New("missing conversation callback")
	}
	hasText := false
	var callbackErr error
	err := chatgptweb.ParseStream(reader, func(event chatgptweb.Event) error {
		if event.Text != "" {
			hasText = true
		}
		if event.Done && !hasText {
			return chatgptbrowseragent.ErrUnsupportedUpstream
		}
		callbackErr = emit(event)
		return callbackErr
	})
	if callbackErr != nil {
		return callbackErr
	}
	if errors.Is(err, chatgptweb.ErrInvalidStreamEvent) {
		return chatgptbrowseragent.ErrUnsupportedUpstream
	}
	var syntax *json.SyntaxError
	var shape *json.UnmarshalTypeError
	if errors.As(err, &syntax) || errors.As(err, &shape) {
		return chatgptbrowseragent.ErrUnsupportedUpstream
	}
	return err
}
