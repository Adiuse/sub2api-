package service

import (
	"context"
	"net/http"
	"testing"

	apperrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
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
		Extra:                 unsupportedAdminCodexDeviceProfileExtra(),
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
