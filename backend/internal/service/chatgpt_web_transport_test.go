//go:build unit

package service

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/chatgptweb"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type chatGPTWebRefreshTestUpstream struct {
	mu           sync.Mutex
	statuses     []int
	responseBody string
	calls        int
	auth         []string
}

func (u *chatGPTWebRefreshTestUpstream) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	index := u.calls
	u.calls++
	u.auth = append(u.auth, req.Header.Get("Authorization"))
	status := http.StatusOK
	if index < len(u.statuses) {
		status = u.statuses[index]
	}
	body := "data: {\"message\":{\"id\":\"msg-1\",\"author\":{\"role\":\"assistant\"},\"content\":{\"parts\":[\"ok\"]}}}\n\ndata: [DONE]\n\n"
	if u.responseBody != "" {
		body = u.responseBody
	}
	if status != http.StatusOK {
		body = "{\"error\":{\"message\":\"upstream rejected token\"}}"
	}
	return &http.Response{
		StatusCode: status,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader(body)),
	}, nil
}

func (u *chatGPTWebRefreshTestUpstream) DoWithTLS(req *http.Request, proxyURL string, accountID int64, accountConcurrency int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return u.Do(req, proxyURL, accountID, accountConcurrency)
}

func newChatGPTWebRefreshTestService(statuses ...int) (*OpenAIGatewayService, *chatGPTWebRefreshTestUpstream, *openaiOAuthClientRefreshSuccessStub, *OpenAIOAuthService, *Account) {
	repo := &openAIAccountRepoStub{}
	cache := newOpenAITokenCacheStub()
	account := &Account{
		ID:          401,
		Platform:    PlatformOpenAI,
		Type:        AccountTypeOAuth,
		Status:      StatusActive,
		Concurrency: 2,
		Credentials: map[string]any{
			"access_token":  "rejected-access-token",
			"refresh_token": "valid-refresh-token",
			"expires_at":    time.Now().Add(time.Hour).Format(time.RFC3339),
		},
	}
	repo.account = account
	provider, oauthClient, oauthService, accountRepo := newOpenAITokenProviderTestHarness(repo, cache, "rotated-access-token", "rotated-refresh-token")
	upstream := &chatGPTWebRefreshTestUpstream{statuses: statuses}
	svc := &OpenAIGatewayService{
		accountRepo:         accountRepo,
		httpUpstream:        upstream,
		openAITokenProvider: provider,
	}
	return svc, upstream, oauthClient, oauthService, account
}

func TestChatGPTWebStreamRefreshesOAuthOnceAfter401(t *testing.T) {
	svc, upstream, oauthClient, oauthService, account := newChatGPTWebRefreshTestService(http.StatusUnauthorized, http.StatusOK)
	defer oauthService.Stop()
	var output strings.Builder
	err := svc.streamChatGPTWebWithAuthRetry(
		context.Background(),
		account,
		"gpt-5.6",
		[]chatgptweb.Message{{Role: "user", Content: "hello"}},
		func(event chatgptweb.Event) error {
			_, _ = output.WriteString(event.Text)
			return nil
		},
	)
	require.NoError(t, err)
	require.Equal(t, "ok", output.String())
	require.Equal(t, 2, upstream.calls)
	require.Equal(t, []string{"Bearer rejected-access-token", "Bearer rotated-access-token"}, upstream.auth)
	require.Equal(t, int32(1), atomic.LoadInt32(&oauthClient.refreshCalls))
}

func TestChatGPTWebStreamDoesNotRefreshOn403(t *testing.T) {
	svc, upstream, oauthClient, oauthService, account := newChatGPTWebRefreshTestService(http.StatusForbidden)
	defer oauthService.Stop()
	err := svc.streamChatGPTWebWithAuthRetry(
		context.Background(),
		account,
		"gpt-5.6",
		[]chatgptweb.Message{{Role: "user", Content: "hello"}},
		func(chatgptweb.Event) error { return nil },
	)
	require.Error(t, err)
	require.Equal(t, 1, upstream.calls)
	require.Equal(t, int32(0), atomic.LoadInt32(&oauthClient.refreshCalls))
}

func TestChatGPTWebRequirementsBrokerFailureDoesNotTriggerAccountFailover(t *testing.T) {
	brokerErr := &chatgptweb.RequirementsBrokerError{Err: errors.New("broker unavailable")}
	err := chatGPTWebFailoverError(context.Background(), brokerErr)
	var failoverErr *UpstreamFailoverError
	require.ErrorIs(t, err, brokerErr)
	require.False(t, errors.As(err, &failoverErr))
}

func TestChatGPTWebBrowserAgentFailureDoesNotTriggerAccountFailover(t *testing.T) {
	upstreamErr := &chatgptweb.UpstreamError{StatusCode: http.StatusForbidden}
	err := chatGPTWebFailoverError(context.Background(), preserveBrowserAgentExecutionError(upstreamErr))
	var failoverErr *UpstreamFailoverError
	require.ErrorIs(t, err, upstreamErr)
	require.False(t, errors.As(err, &failoverErr))
}

func TestChatGPTWebBindingSnapshotDoesNotTriggerAccountFailover(t *testing.T) {
	upstreamErr := &chatgptweb.UpstreamError{StatusCode: http.StatusBadGateway}
	ctx := withBrowserAgentBinding(context.Background(), 902)
	err := chatGPTWebFailoverError(ctx, upstreamErr)
	var failoverErr *UpstreamFailoverError
	require.ErrorIs(t, err, upstreamErr)
	require.False(t, errors.As(err, &failoverErr))
}

func TestChatGPTWebAuthRetryDoesNotReplayAttachmentTurns(t *testing.T) {
	unauthorized := &chatgptweb.UpstreamError{StatusCode: http.StatusUnauthorized}
	require.True(t, shouldRetryChatGPTWebUnauthorized(context.Background(), unauthorized, false))
	require.False(t, shouldRetryChatGPTWebUnauthorized(context.Background(), unauthorized, true))

	afterUpload := &chatgptweb.AttachmentTurnError{Err: unauthorized}
	require.False(t, shouldRetryChatGPTWebUnauthorized(context.Background(), afterUpload, false))

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	require.False(t, shouldRetryChatGPTWebUnauthorized(ctx, unauthorized, false))
}

func TestChatGPTWebRefreshUsesActualRejectedCachedToken(t *testing.T) {
	svc, upstream, oauthClient, oauthService, account := newChatGPTWebRefreshTestService(http.StatusUnauthorized, http.StatusOK)
	defer oauthService.Stop()
	stale := snapshotOAuthRefreshAccount(account)
	stale.Credentials["access_token"] = "older-scheduler-token"
	require.NoError(t, svc.openAITokenProvider.tokenCache.SetAccessToken(context.Background(), OpenAITokenCacheKey(account), "rejected-access-token", time.Hour))
	err := svc.streamChatGPTWebWithAuthRetry(context.Background(), stale, "gpt-5.6",
		[]chatgptweb.Message{{Role: "user", Content: "hello"}}, func(chatgptweb.Event) error { return nil })
	require.NoError(t, err)
	require.Equal(t, []string{"Bearer rejected-access-token", "Bearer rotated-access-token"}, upstream.auth)
	require.Equal(t, int32(1), atomic.LoadInt32(&oauthClient.refreshCalls))
}

func TestChatGPTWebRejectsNonRegularOAuthAtEveryAdmission(t *testing.T) {
	svc, upstream, _, oauthService, regular := newChatGPTWebRefreshTestService()
	defer oauthService.Stop()
	parentID := regular.ID
	for _, tc := range []struct {
		name    string
		account *Account
	}{
		{"nil", nil},
		{"api key", &Account{Platform: PlatformOpenAI, Type: AccountTypeAPIKey}},
		{"setup token", &Account{Platform: PlatformOpenAI, Type: AccountTypeSetupToken}},
		{"PAT", &Account{Platform: PlatformOpenAI, Type: AccountTypeOAuth, Credentials: map[string]any{openAIAuthModeCredentialKey: OpenAIAuthModePersonalAccessToken}}},
		{"agent identity", &Account{Platform: PlatformOpenAI, Type: AccountTypeOAuth, Credentials: map[string]any{openAIAuthModeCredentialKey: OpenAIAuthModeAgentIdentity, "refresh_token": "refresh"}}},
		{"shadow", &Account{Platform: PlatformOpenAI, Type: AccountTypeOAuth, ParentAccountID: &parentID}},
		{"other provider", &Account{Platform: PlatformGrok, Type: AccountTypeOAuth}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			require.False(t, tc.account.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityChatGPTWeb))
			_, err := svc.chatGPTWebCredentialAccount(ctx, tc.account)
			require.Error(t, err)
			_, _, err = svc.newChatGPTWebClientForAccount(ctx, tc.account)
			require.Error(t, err)
			_, err = svc.newChatGPTWebClientWithToken(ctx, tc.account, "token")
			require.Error(t, err)
			_, err = svc.refreshChatGPTWebAccessToken(ctx, tc.account, "rejected")
			require.Error(t, err)
			_, err = svc.openAITokenProvider.refreshAccessTokenAfterRejection(ctx, tc.account, "rejected")
			require.Error(t, err)
			_, err = svc.openAITokenProvider.refreshAPI.ForceRefresh(ctx, tc.account, svc.openAITokenProvider.executor, "rejected")
			require.Error(t, err)
		})
	}
	require.True(t, regular.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityChatGPTWeb))
	actual, err := svc.chatGPTWebCredentialAccount(context.Background(), regular)
	require.NoError(t, err)
	require.Same(t, regular, actual)
	require.Zero(t, upstream.calls)
}

func TestChatGPTWebPartialUnaryDoesNotSucceedOrFailOver(t *testing.T) {
	svc, upstream, _, oauthService, account := newChatGPTWebRefreshTestService()
	defer oauthService.Stop()
	upstream.responseBody = "data: {\"message\":{\"id\":\"msg-1\",\"author\":{\"role\":\"assistant\"},\"content\":{\"parts\":[\"partial\"]}}}\n\n"
	body := []byte(`{"model":"gpt-5.6","messages":[{"role":"user","content":"hello"}]}`)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(string(body)))
	result, err := svc.ForwardChatGPTWeb(c.Request.Context(), c, account, body, "")
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)
	require.NotNil(t, result)
	var failover *UpstreamFailoverError
	require.False(t, errors.As(err, &failover))
	require.False(t, c.Writer.Written())
	require.Equal(t, 1, upstream.calls)
}

func TestChatGPTWebStrictFieldsAndEstimatedUsage(t *testing.T) {
	svc, upstream, _, oauthService, account := newChatGPTWebRefreshTestService()
	defer oauthService.Stop()
	for _, tc := range []struct {
		body    string
		success bool
	}{
		{`{"model":"gpt-5.6","messages":[{"role":"user","content":"hello"}],"seed":42}`, false},
		{`{"model":"gpt-5.6","messages":[{"role":"user","content":"hello"}],"modalities":["audio"]}`, false},
		{`{"model":"gpt-5.6","messages":[{"role":"user","content":"hello"}]}`, true},
		{`{"model":"gpt-5.6","messages":[{"role":"user","content":"hello"}],"stream":true,"stream_options":{"include_usage":true}}`, true},
	} {
		before := upstream.calls
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(tc.body))
		_, err := svc.ForwardChatGPTWeb(c.Request.Context(), c, account, []byte(tc.body), "")
		if tc.success {
			require.NoError(t, err)
			require.Equal(t, "true", w.Header().Get("X-Sub2API-Usage-Estimated"))
			require.Contains(t, w.Body.String(), `"usage":null`)
			require.Contains(t, w.Body.String(), `"sub2api_usage_estimate"`)
			require.Equal(t, before+1, upstream.calls)
		} else {
			require.Error(t, err)
			require.Equal(t, http.StatusBadRequest, w.Code)
			require.Equal(t, before, upstream.calls)
		}
	}
}
