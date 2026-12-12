//go:build unit

package service

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/chatgptweb"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/stretchr/testify/require"
)

type chatGPTWebRefreshTestUpstream struct {
	mu       sync.Mutex
	statuses []int
	calls    int
	auth     []string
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
