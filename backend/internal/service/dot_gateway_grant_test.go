package service

import (
	"context"
	"testing"
	"time"
)

func TestDotGatewayGrant(t *testing.T) {
	groupID := int64(11)
	makeKey := func() *APIKey {
		return &APIKey{ID: 5, UserID: 7, Status: StatusAPIKeyActive, GroupID: &groupID,
			User:  &User{ID: 7, Role: RoleAdmin, Status: StatusActive},
			Group: &Group{ID: 11, Platform: PlatformOpenAI, Status: StatusActive}}
	}
	ctx := WithBrowserAgentPolicy(context.Background(), BrowserAgentPolicy{AccountID: 42})
	raw := "5:7:42:owner~first,5:7:42:owner~second,6:8:43:other~dot"
	grant, err := resolveDotGatewayGrant(raw, ctx, makeKey())
	if err != nil || grant.AccountID != 42 || grant.AdminID != 7 || len(grant.DotIDs) != 2 || !grant.Allows("owner~first") || grant.Allows("other~dot") {
		t.Fatalf("wrong grant: %+v %v", grant, err)
	}
	for _, entry := range []string{"", "5:7:43:owner~first", "5:8:42:owner~first", "6:7:42:owner~first",
		"5:7:42:owner~first,5:8:42:owner~second", "5:7:42:owner~first,5:7:42:owner~first",
		"5:7:42:owner~first,6:8:43:bad/dot", "05:7:42:owner~first", "5:7:42:bad"} {
		if _, err := resolveDotGatewayGrant(entry, ctx, makeKey()); err == nil {
			t.Errorf("accepted %q", entry)
		}
	}
	if _, err := resolveDotGatewayGrant(raw, context.Background(), makeKey()); err == nil {
		t.Fatal("missing pin accepted")
	}
	for name, modify := range map[string]func(*APIKey){
		"nonadmin":       func(k *APIKey) { k.User.Role = RoleUser },
		"wrong key":      func(k *APIKey) { k.ID = 6 },
		"wrong owner":    func(k *APIKey) { k.UserID = 8 },
		"inactive":       func(k *APIKey) { k.User.Status = "disabled" },
		"unassigned":     func(k *APIKey) { k.GroupID = nil },
		"wrong platform": func(k *APIKey) { k.Group.Platform = "anthropic" },
		"disabled":       func(k *APIKey) { k.Status = StatusAPIKeyDisabled },
		"expired":        func(k *APIKey) { past := time.Now().Add(-time.Hour); k.ExpiresAt = &past },
		"exhausted":      func(k *APIKey) { k.Quota = 1; k.QuotaUsed = 1 },
	} {
		t.Run(name, func(t *testing.T) {
			k := makeKey()
			modify(k)
			if _, err := resolveDotGatewayGrant(raw, ctx, k); err == nil {
				t.Fatal("accepted")
			}
		})
	}
}

func TestDotGatewayAccountEligibility(t *testing.T) {
	ctx := WithBrowserAgentPolicy(context.Background(), BrowserAgentPolicy{AccountID: 42})
	grant := DotGatewayGrant{AccountID: 42, AdminID: 7, GroupID: 11, DotIDs: []string{"owner~dot"}}
	newAccount := func() *Account {
		return &Account{ID: 42, Platform: PlatformOpenAI, Type: AccountTypeBrowserAgent, Credentials: map[string]any{"browser_owner": "7"}, Status: StatusActive, Schedulable: true, GroupIDs: []int64{11}}
	}
	repo := &browserAgentAvailabilityRepoStub{account: newAccount()}
	s := &BrowserAgentService{accountRepo: repo}
	if err := s.CheckDotGatewayAccount(ctx, grant); err != nil {
		t.Fatal(err)
	}
	if err := s.CheckDotAdminAccount(context.Background(), 42, 7); err != nil {
		t.Fatal(err)
	}
	for name, modify := range map[string]func(*Account){
		"wrong account":  func(a *Account) { a.ID = 43 },
		"wrong owner":    func(a *Account) { a.Credentials["browser_owner"] = "8" },
		"disabled":       func(a *Account) { a.Status = "disabled" },
		"pool disabled":  func(a *Account) { a.Schedulable = false },
		"wrong group":    func(a *Account) { a.GroupIDs = []int64{12} },
		"cooldown":       func(a *Account) { future := time.Now().Add(time.Hour); a.RateLimitResetAt = &future },
		"overload":       func(a *Account) { future := time.Now().Add(time.Hour); a.OverloadUntil = &future },
		"temporary hold": func(a *Account) { future := time.Now().Add(time.Hour); a.TempUnschedulableUntil = &future },
		"shadow":         func(a *Account) { parent := int64(100); a.ParentAccountID = &parent },
	} {
		t.Run(name, func(t *testing.T) {
			repo.account = newAccount()
			modify(repo.account)
			if err := s.CheckDotGatewayAccount(ctx, grant); err == nil {
				t.Fatal("unavailable account accepted")
			}
			if name != "wrong group" && s.CheckDotAdminAccount(context.Background(), 42, 7) == nil {
				t.Fatal("admin probe bypassed account hold/ownership")
			}
		})
	}
	repo.account = newAccount()
	if err := s.CheckDotGatewayAccount(context.Background(), grant); err == nil {
		t.Fatal("unpinned account accepted")
	}
}
