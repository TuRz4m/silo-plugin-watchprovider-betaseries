package provider

import (
	"context"
	"strings"
	"testing"
	"time"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
)

func exchangeRequest(key, username string) *pluginv1.WatchSyncExchangeAPIKeyRequest {
	return &pluginv1.WatchSyncExchangeAPIKeyRequest{
		CapabilityId:   capabilityID,
		ApiKey:         key,
		ProviderConfig: &pluginv1.WatchSyncProviderConfig{Values: map[string]string{configPlexUsername: username}},
	}
}

func TestExchangeAPIKeyStoresTokenUsernameAndConnectionTime(t *testing.T) {
	server := newTestServer("http://unused.invalid")
	response, err := server.ExchangeAPIKey(context.Background(),
		exchangeRequest("https://www.betaseries.com/plex/webhook?token="+testToken, " PlexUser "))
	if err != nil || response.GetFault() != nil {
		t.Fatalf("connect failed: %v %v", err, response.GetFault())
	}
	credentials := response.GetCredentials()
	if credentials.GetAccessToken() != testToken || credentials.GetExpiresAt() != nil {
		t.Fatalf("unexpected credentials")
	}
	attributes := credentials.GetSecretAttributes()
	if attributes[attributePlexUsername] != "PlexUser" || attributes[attributeConnectedAt] != "2027-01-01T12:00:00Z" {
		t.Fatalf("attributes = %v", attributes)
	}
	account := response.GetAccount()
	if account.GetUsername() != "PlexUser" || account.GetDisplayName() != "BetaSeries" {
		t.Fatalf("account = %v", account)
	}
	if subject := account.GetExternalSubject(); subject == "" || strings.Contains(subject, testToken) {
		t.Fatalf("external subject = %q, want a value that hides the token", subject)
	}
}

func TestConnectionWithoutUsernameWorks(t *testing.T) {
	for name, request := range map[string]*pluginv1.WatchSyncExchangeAPIKeyRequest{
		"empty field": exchangeRequest(testToken, " "),
		"no config":   {CapabilityId: capabilityID, ApiKey: testToken},
	} {
		t.Run(name, func(t *testing.T) {
			fake := newFakeBetaSeries(t)
			server := newTestServer(fake.URL)
			connected, err := server.ExchangeAPIKey(context.Background(), request)
			if err != nil || connected.GetFault() != nil {
				t.Fatalf("connect failed: %v %v", err, connected.GetFault())
			}
			if _, stored := connected.GetCredentials().GetSecretAttributes()[attributePlexUsername]; stored {
				t.Fatal("an empty username was stored")
			}
			response, err := server.ApplyEvents(context.Background(), &pluginv1.WatchSyncApplyEventsRequest{
				Context: &pluginv1.WatchSyncAuthenticatedContext{CapabilityId: capabilityID, Credentials: connected.GetCredentials()},
				Events:  []*pluginv1.WatchSyncEvent{watchedEvent("1")},
			})
			if err != nil || response.GetFault() != nil || len(fake.received()) != 1 {
				t.Fatalf("watch was not sent: %v %v", err, response.GetFault())
			}
		})
	}
}

func TestExchangeAPIKeyRefusesBadInput(t *testing.T) {
	cases := map[string]*pluginv1.WatchSyncExchangeAPIKeyRequest{
		"wrong URL":         exchangeRequest("https://example.com/?token="+testToken, "PlexUser"),
		"token as username": exchangeRequest(testToken, testToken),
		"token in username": exchangeRequest(testToken, "me "+testToken),
		"other capability":  {CapabilityId: "trakt", ApiKey: testToken},
	}
	for name, request := range cases {
		t.Run(name, func(t *testing.T) {
			response, err := newTestServer("http://unused.invalid").ExchangeAPIKey(context.Background(), request)
			if err != nil {
				t.Fatal(err)
			}
			if code := response.GetFault().GetCode(); code != pluginv1.WatchSyncFaultCode_WATCH_SYNC_FAULT_CODE_INVALID_REQUEST {
				t.Fatalf("fault code = %v, want INVALID_REQUEST", code)
			}
			if response.GetCredentials() != nil || strings.Contains(response.String(), testToken) {
				t.Fatal("a refused connection returned credentials or revealed the token")
			}
		})
	}
}

func TestRefreshAndAccountKeepTheSameIdentity(t *testing.T) {
	server := newTestServer("http://unused.invalid")
	connected, _ := server.ExchangeAPIKey(context.Background(), exchangeRequest(testToken, "PlexUser"))
	authenticated := &pluginv1.WatchSyncAuthenticatedContext{CapabilityId: capabilityID, Credentials: connected.GetCredentials()}

	refreshed, err := server.RefreshCredentials(context.Background(), &pluginv1.WatchSyncRefreshCredentialsRequest{Context: authenticated})
	if err != nil || refreshed.GetFault() != nil {
		t.Fatalf("refresh failed: %v %v", err, refreshed.GetFault())
	}
	if refreshed.GetCredentials().GetAccessToken() != testToken ||
		refreshed.GetCredentials().GetSecretAttributes()[attributePlexUsername] != "PlexUser" {
		t.Fatal("refresh lost part of the credentials")
	}
	account, err := server.GetAccount(context.Background(), &pluginv1.WatchSyncGetAccountRequest{Context: authenticated})
	if err != nil || account.GetFault() != nil {
		t.Fatalf("GetAccount failed: %v %v", err, account.GetFault())
	}
	want := connected.GetAccount().GetExternalSubject()
	if account.GetAccount().GetExternalSubject() != want || refreshed.GetAccount().GetExternalSubject() != want {
		t.Fatal("account identity changed")
	}
}

func TestIncompleteCredentialsAskToReconnect(t *testing.T) {
	for name, change := range map[string]func(*pluginv1.WatchSyncCredentials){
		"no token":           func(c *pluginv1.WatchSyncCredentials) { c.AccessToken = "" },
		"no connection time": func(c *pluginv1.WatchSyncCredentials) { c.SecretAttributes[attributeConnectedAt] = "x" },
	} {
		t.Run(name, func(t *testing.T) {
			server, authenticated := newTestServer("http://unused.invalid"), authContext()
			change(authenticated.Credentials)
			ctx := context.Background()
			refreshed, _ := server.RefreshCredentials(ctx, &pluginv1.WatchSyncRefreshCredentialsRequest{Context: authenticated})
			account, _ := server.GetAccount(ctx, &pluginv1.WatchSyncGetAccountRequest{Context: authenticated})
			applied, _ := server.ApplyEvents(ctx, &pluginv1.WatchSyncApplyEventsRequest{
				Context: authenticated, Events: []*pluginv1.WatchSyncEvent{watchedEvent("1")}})
			for call, fault := range map[string]*pluginv1.WatchSyncFault{
				"refresh": refreshed.GetFault(), "account": account.GetFault(), "apply": applied.GetFault(),
			} {
				if fault.GetCode() != pluginv1.WatchSyncFaultCode_WATCH_SYNC_FAULT_CODE_INVALID_CREDENTIAL {
					t.Errorf("%s: fault = %v, want INVALID_CREDENTIAL", call, fault)
				}
			}
		})
	}
}

func TestListRemoteStateReturnsNothing(t *testing.T) {
	response, err := newTestServer("http://unused.invalid").ListRemoteState(context.Background(),
		&pluginv1.WatchSyncListRemoteStateRequest{Context: authContext(), Cursor: "kept"})
	if err != nil || response.GetFault() != nil {
		t.Fatalf("ListRemoteState failed: %v %v", err, response.GetFault())
	}
	if len(response.GetItems()) != 0 || response.GetCompleteSnapshot() || response.GetNextCursor() != "kept" {
		t.Fatalf("unexpected state: %v", response)
	}
}

func TestNewServerTalksToBetaSeriesOverHTTPS(t *testing.T) {
	server := NewServer()
	if server.client.endpoint != "https://www.betaseries.com/plex/webhook" {
		t.Fatalf("endpoint = %q", server.client.endpoint)
	}
	if since := time.Since(server.now()); since < 0 || since > time.Minute {
		t.Fatalf("clock is off by %v", since)
	}
}
