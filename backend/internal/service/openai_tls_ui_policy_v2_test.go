//go:build unit

package service

import (
	"encoding/json"
	"github.com/Wei-Shaw/sub2api/internal/model"
	"github.com/stretchr/testify/require"
	"testing"
)

func TestOpenAITLSUIJSONProfilePolicyV2(t *testing.T) {
	svc := &TLSFingerprintProfileService{}
	svc.setLocalCache([]*model.TLSFingerprintProfile{{ID: 8, Name: "test-custom"}})
	for _, tc := range []struct{ name, raw, expected string }{
		{"unset", `{}`, ""},
		{"disabled", `{"enable_tls_fingerprint":false,"tls_fingerprint_profile_id":8}`, ""},
		{"invalid", `{"enable_tls_fingerprint":"true","tls_fingerprint_profile_id":8}`, ""},
		{"default", `{"enable_tls_fingerprint":true,"tls_fingerprint_profile_id":0}`, codexTLSProfile.Name},
		{"custom", `{"enable_tls_fingerprint":true,"tls_fingerprint_profile_id":8}`, "test-custom"},
		{"random-one", `{"enable_tls_fingerprint":true,"tls_fingerprint_profile_id":-1}`, "test-custom"},
		{"missing-profile", `{"enable_tls_fingerprint":true,"tls_fingerprint_profile_id":99}`, codexTLSProfile.Name},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := &Account{Platform: PlatformOpenAI, Type: AccountTypeOAuth}
			require.NoError(t, json.Unmarshal([]byte(tc.raw), &a.Extra))
			p := svc.ResolveTLSProfile(a)
			if tc.expected == "" {
				require.Nil(t, p)
				return
			}
			require.NotNil(t, p)
			require.Equal(t, tc.expected, p.Name)
		})
	}
	svc.setLocalCache(nil)
	a := &Account{Platform: PlatformOpenAI, Type: AccountTypeOAuth, Extra: map[string]any{"enable_tls_fingerprint": true, "tls_fingerprint_profile_id": -1}}
	require.Same(t, codexTLSProfile, svc.ResolveTLSProfile(a))
}
