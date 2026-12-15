package service

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/openai_compat"
	"github.com/stretchr/testify/require"
)

func TestLocalFileInputCapability(t *testing.T) {
	account := &Account{Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Extra: map[string]any{}}
	require.False(t, account.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityLocalFileInput))
	account.Extra[AccountExtraOpenAILocalFileInput] = true
	require.False(t, account.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityLocalFileInput))
	account.Extra[openai_compat.ExtraKeyResponsesSupported] = true
	require.True(t, account.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityLocalFileInput))
	account.Extra[openai_compat.ExtraKeyResponsesSupported] = false
	require.False(t, account.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityLocalFileInput))
	account.Extra[openai_compat.ExtraKeyResponsesSupported] = true
	account.Type = AccountTypeOAuth
	require.False(t, account.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityLocalFileInput))
	account.Type = AccountTypeAPIKey
	account.Platform = PlatformGrok
	require.False(t, account.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityLocalFileInput))
}
