package service

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	apperrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func unsupportedAdminCodexDeviceProfileExtra() map[string]any {
	return map[string]any{
		registeredDeviceKey: map[string]any{
			"mode":              "manual",
			"client":            "codex_cli_rs",
			"clientVersionMode": "latest",
			"os":                "Windows",
			"osVersion":         "11",
			"architecture":      "arm64",
			"terminal":          "WindowsTerminal",
		},
	}
}

func TestAdminCreateAccountRejectsUnsupportedCodexDeviceProfile(t *testing.T) {
	repo := &upstreamBillingProbeAccountRepo{}
	svc := &adminServiceImpl{accountRepo: repo}

	created, err := svc.CreateAccount(context.Background(), &CreateAccountInput{
		Name:                 "invalid-codex-profile",
		Platform:             PlatformOpenAI,
		Type:                 AccountTypeOAuth,
		Credentials:          map[string]any{"access_token": "test-token"},
		Extra:                unsupportedAdminCodexDeviceProfileExtra(),
		SkipDefaultGroupBind: true,
	})

	require.Nil(t, created)
	require.Error(t, err)
	require.Equal(t, http.StatusBadRequest, apperrors.Code(err))
	require.Empty(t, repo.accounts, "invalid profile must be rejected before persistence")
}

func TestAdminUpdateAccountRejectsUnsupportedCodexDeviceProfile(t *testing.T) {
	const accountID = int64(731)
	originalExtra := map[string]any{"unrelated": "must-remain"}
	repo := &upstreamBillingProbeAccountRepo{accounts: map[int64]*Account{
		accountID: {
			ID:          accountID,
			Name:        "existing",
			Platform:    PlatformOpenAI,
			Type:        AccountTypeOAuth,
			Status:      StatusActive,
			Credentials: map[string]any{"access_token": "test-token"},
			Extra:       mergeMap(nil, originalExtra),
		},
	}}
	svc := &adminServiceImpl{accountRepo: repo}

	updated, err := svc.UpdateAccount(context.Background(), accountID, &UpdateAccountInput{
		Extra: unsupportedAdminCodexDeviceProfileExtra(),
	})

	require.Nil(t, updated)
	require.Error(t, err)
	require.Equal(t, http.StatusBadRequest, apperrors.Code(err))
	stored, getErr := repo.GetByID(context.Background(), accountID)
	require.NoError(t, getErr)
	require.Equal(t, originalExtra, stored.Extra, "rejected profile must not alter persisted Extra")
}

func TestAdminUpdateAccountValidatesStoredProfileWhenTypeChanges(t *testing.T) {
	const accountID = int64(732)
	repo := &upstreamBillingProbeAccountRepo{accounts: map[int64]*Account{
		accountID: {
			ID:          accountID,
			Name:        "apikey-with-stale-profile",
			Platform:    PlatformOpenAI,
			Type:        AccountTypeAPIKey,
			Status:      StatusActive,
			Credentials: map[string]any{"api_key": "sk-test"},
			Extra:       unsupportedAdminCodexDeviceProfileExtra(),
		},
	}}
	svc := &adminServiceImpl{accountRepo: repo}

	updated, err := svc.UpdateAccount(context.Background(), accountID, &UpdateAccountInput{
		Type: AccountTypeOAuth,
	})

	require.Nil(t, updated)
	require.Error(t, err)
	require.Equal(t, http.StatusBadRequest, apperrors.Code(err))
	stored, getErr := repo.GetByID(context.Background(), accountID)
	require.NoError(t, getErr)
	require.Equal(t, AccountTypeAPIKey, stored.Type, "failed type change must not be persisted")
}

func TestAdminCodexProfileExtraWritesValidateMergedIdentityBeforePersistence(t *testing.T) {
	const accountID = int64(733)
	legacyUA := "codex_cli_rs/0.144.0 (Linux 6.8; x86_64)"
	originalExtra := map[string]any{
		registeredDeviceKey: map[string]any{
			"mode": "manual", "clientVersionMode": "pinned", "client": "codex_cli_rs",
			"clientVersion": "0.144.0", "os": "Linux", "osVersion": "6.8",
			"architecture": "x86_64", "terminal": "",
		},
		manualOpenAIClientUAKey: legacyUA,
		"unrelated":             "must-remain",
	}
	repo := &upstreamBillingProbeAccountRepo{accounts: map[int64]*Account{
		accountID: {
			ID: accountID, Platform: PlatformOpenAI, Type: AccountTypeOAuth,
			Extra: mergeMap(nil, originalExtra),
		},
	}}
	svc := &adminServiceImpl{accountRepo: repo}
	ctx := context.Background()
	// A merge changing only the UA must still validate the persisted tuple.
	mismatch := map[string]any{manualOpenAIClientUAKey: "codex_cli_rs/0.144.0 (Windows 11; x86_64) WindowsTerminal"}
	for _, extra := range []map[string]any{unsupportedAdminCodexDeviceProfileExtra(), mismatch} {
		err := svc.UpdateAccountExtra(ctx, accountID, extra)
		require.Error(t, err)
		require.Equal(t, http.StatusBadRequest, apperrors.Code(err))
		_, err = svc.BulkUpdateAccounts(ctx, &BulkUpdateAccountsInput{AccountIDs: []int64{accountID}, Extra: extra})
		require.Error(t, err)
		require.Equal(t, http.StatusBadRequest, apperrors.Code(err))
	}
	require.Empty(t, repo.updates)
	require.Empty(t, repo.bulkUpdates)
	require.Equal(t, originalExtra, repo.accounts[accountID].Extra)

	// The same key-merge paths accept valid updates and preserve unrelated Extra.
	valid := storedCodexManualProfileTestAccount().Extra
	require.NoError(t, svc.UpdateAccountExtra(ctx, accountID, valid))
	require.Equal(t, "must-remain", repo.accounts[accountID].Extra["unrelated"])
	require.Equal(t, valid[registeredDeviceKey], repo.accounts[accountID].Extra[registeredDeviceKey])
	_, err := svc.BulkUpdateAccounts(ctx, &BulkUpdateAccountsInput{AccountIDs: []int64{accountID}, Extra: valid})
	require.NoError(t, err)
	require.Len(t, repo.bulkUpdates, 1)
	require.Equal(t, valid[registeredDeviceKey], repo.bulkUpdates[0].Extra[registeredDeviceKey])
}

func TestAdminCodexProfileCreateUpdateReloadAndResolve(t *testing.T) {
	setStoredCodexProfileTestVersion(t)
	ctx := context.Background()
	repo := &upstreamBillingProbeAccountRepo{}
	svc := &adminServiceImpl{accountRepo: repo}
	fixture := storedCodexManualProfileTestAccount()
	created, err := svc.CreateAccount(ctx, &CreateAccountInput{
		Name: "codex-profile", Platform: PlatformOpenAI, Type: AccountTypeOAuth,
		Credentials: fixture.Credentials, Extra: fixture.Extra, SkipDefaultGroupBind: true,
	})
	require.NoError(t, err)
	stored, err := repo.GetByID(ctx, created.ID)
	require.NoError(t, err)
	cfg := &config.Config{}
	cfg.Gateway.ForceCodexCLI = true
	gateway := &OpenAIGatewayService{cfg: cfg, accountRepo: repo}
	buildRequest := func(account *Account) http.Header {
		t.Helper()
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		body := []byte(`{"model":"gpt-5","input":"hello"}`)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(body))
		req, err := gateway.buildUpstreamRequest(ctx, c, account, body, "oauth-token", false, "", true)
		require.NoError(t, err)
		return req.Header
	}
	requireStoredCodexProfileOutboundIdentity(t, buildRequest(stored))

	windows := mergeMap(nil, stored.Extra)
	storedProfile, ok := windows[registeredDeviceKey].(map[string]any)
	require.True(t, ok)
	profile := mergeMap(nil, storedProfile)
	profile["os"] = "Windows"
	profile["osVersion"] = "11"
	profile["architecture"] = "x86_64"
	profile["terminal"] = "WindowsTerminal"
	windows[registeredDeviceKey] = profile
	_, err = svc.UpdateAccount(ctx, created.ID, &UpdateAccountInput{Extra: windows})
	require.NoError(t, err)
	stored, err = repo.GetByID(ctx, created.ID)
	require.NoError(t, err)
	headers := buildRequest(stored)
	require.Equal(t, "codex_cli_rs/0.200.1 (Windows 11; x86_64) WindowsTerminal", headers.Get("User-Agent"))
	require.Equal(t, "codex_cli_rs", headers.Get("Originator"))
	require.Equal(t, "0.200.1", headers.Get("Version"))
}
