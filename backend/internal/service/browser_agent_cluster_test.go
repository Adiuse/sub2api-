package service

import (
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

func TestBrowserAgentClusterLeaseRouting(t *testing.T) {
	const peers = `{"a":"https://a.internal","b":"https://b.internal:9443"}`
	cluster, err := parseBrowserCluster("a", peers)
	if err != nil {
		t.Fatal(err)
	}
	for _, cfg := range []string{`{}`, `{"a":"http://a","b":"https://b"}`, `{"a":"https://a/path","b":"https://b"}`, `{"a":"https://a","b":"https://a"}`} {
		if _, err := parseBrowserCluster("a", cfg); err == nil {
			t.Fatal("invalid cluster accepted")
		}
	}
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	s := &BrowserAgentService{cluster: cluster, db: db}
	for _, tc := range []struct {
		id, host string
		lost, ok bool
	}{
		{"b", "b.internal:9443", true, true},
		{"unknown", "", true, false},
		{"a", "", true, false},
		{"a", "", false, true},
		{"b", "b.internal:9443", false, true},
	} {
		s.ownerLost.Store(tc.lost)
		mock.ExpectQuery("SELECT a.application_name").WillReturnRows(sqlmock.NewRows([]string{"application_name"}).AddRow("sub2api-ba/" + tc.id))
		dest, err := s.BrowserOwner(t.Context())
		if (err == nil) != tc.ok || (dest == nil) != (tc.host == "") || (dest != nil && dest.Host != tc.host) {
			t.Fatalf("unexpected owner for %s: %v %v", tc.id, dest, err)
		}
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestBrowserAgentIndependentAccount(t *testing.T) {
	a := &Account{Platform: PlatformOpenAI, Type: AccountTypeBrowserAgent, Credentials: map[string]any{"browser_owner": "7"}}
	if !a.browserPairingAllowed(7) || a.browserPairingAllowed(8) || a.IsOpenAIOAuth() ||
		!a.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityChatGPTWeb) ||
		a.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityResponses) || a.SupportsOpenAIEndpointCapability("") {
		t.Fatal("browser-only admission crossed account, admin or transport scope")
	}
	service := &OpenAIGatewayService{}
	if _, _, err := service.newChatGPTWebClientForAccount(t.Context(), a); err == nil {
		t.Fatal("browser account entered OAuth")
	}
	parent := int64(1)
	a.ParentAccountID = &parent
	if a.browserPairingAllowed(7) {
		t.Fatal("shadow paired")
	}
}
