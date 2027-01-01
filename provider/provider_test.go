package provider

import (
	"net/url"
	"strings"
	"testing"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	"google.golang.org/protobuf/proto"
)

func getAccount(t *testing.T, server *Server, authenticated *pluginv1.WatchSyncAuthenticatedContext) *pluginv1.WatchSyncGetAccountResponse {
	t.Helper()
	response, err := server.GetAccount(t.Context(), &pluginv1.WatchSyncGetAccountRequest{Context: authenticated})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(response.String(), testToken) {
		t.Fatalf("response reveals the token: %v", response)
	}
	return response
}

func TestGetAccountIdentifiesTheMember(t *testing.T) {
	fake := newFakeBetaSeries(t)
	account := getAccount(t, newTestServer(fake.URL), authContext()).GetAccount()
	if account.GetExternalSubject() != "4242" || account.GetUsername() != "Someone" {
		t.Fatalf("account = %v", account)
	}
	header := fake.received("GET /members/infos")[0].header
	if header.Get("Authorization") != "Bearer "+testToken || header.Get("X-BetaSeries-Key") != testClientID ||
		header.Get("X-BetaSeries-Version") != "3.0" || header.Get("User-Agent") != userAgent {
		t.Fatalf("headers = %v", header)
	}
}

func TestGetAccountFailures(t *testing.T) {
	for name, c := range map[string]struct {
		reply *answer
		want  pluginv1.WatchSyncFaultCode
	}{
		"token refused": {apiError("2001"), badToken},
		"key refused":   {apiError("1001"), badToken},
		"HTTP 401":      {&answer{401, ""}, badToken},
		"outage":        {&answer{503, "<html>"}, temporary},
		"not JSON":      {&answer{200, "<html>"}, temporary},
		"no member":     {&answer{200, "{}"}, temporary},
		"unknown error": {apiError("9999"), temporary},
		"slow down":     {&answer{429, ""}, rateLimited},
	} {
		t.Run(name, func(t *testing.T) {
			fake := newFakeBetaSeries(t)
			fake.intercept = func(string, url.Values, int) *answer { return c.reply }
			if got := getAccount(t, newTestServer(fake.URL), authContext()); got.GetFault().GetCode() != c.want || got.GetAccount() != nil {
				t.Fatalf("got %v, want %v", got, c.want)
			}
		})
	}
}

// Silo throws a new login away if this fails.
func TestGetAccountSurvivesABriefFailure(t *testing.T) {
	fake := newFakeBetaSeries(t)
	fake.intercept = func(_ string, _ url.Values, n int) *answer {
		if n == 1 {
			return &answer{502, ""}
		}
		return nil
	}
	if got := getAccount(t, newTestServer(fake.URL), authContext()); got.GetAccount().GetUsername() != "Someone" {
		t.Fatalf("got %v", got)
	}
}

// Connections made by 0.2.0 hold a webhook token and no app key.
func TestOldOrBrokenConnectionsMustReconnect(t *testing.T) {
	for name, change := range map[string]func(*pluginv1.WatchSyncCredentials){
		"made by 0.2.0":  func(c *pluginv1.WatchSyncCredentials) { delete(c.SecretAttributes, attributeClientID) },
		"no token":       func(c *pluginv1.WatchSyncCredentials) { c.AccessToken = "" },
		"no date":        func(c *pluginv1.WatchSyncCredentials) { delete(c.SecretAttributes, attributeConnectedAt) },
		"header in key":  func(c *pluginv1.WatchSyncCredentials) { c.SecretAttributes[attributeClientID] = "a\r\nb" },
		"no credentials": func(c *pluginv1.WatchSyncCredentials) { proto.Reset(c) },
	} {
		t.Run(name, func(t *testing.T) {
			authenticated := authContext()
			change(authenticated.Credentials)
			fake := newFakeBetaSeries(t)
			fault := getAccount(t, newTestServer(fake.URL), authenticated).GetFault()
			if fault.GetCode() != badToken || !strings.Contains(fault.GetSafeMessage(), "connect again") {
				t.Fatalf("fault = %v", fault)
			}
			if len(fake.received("")) != 0 {
				t.Error("BetaSeries was called")
			}
		})
	}
}

func TestRefreshKeepsTheCredentials(t *testing.T) {
	authenticated := authContext()
	response, err := newTestServer("http://unused.invalid").RefreshCredentials(t.Context(), &pluginv1.WatchSyncRefreshCredentialsRequest{Context: authenticated})
	if err != nil || response.GetFault() != nil || !proto.Equal(response.GetCredentials(), authenticated.Credentials) {
		t.Fatalf("got %v %v", response.GetFault(), err)
	}
}

func TestListRemoteStateReportsNothingYet(t *testing.T) {
	response, err := newTestServer("http://unused.invalid").ListRemoteState(t.Context(), &pluginv1.WatchSyncListRemoteStateRequest{Context: authContext(), Cursor: "c"})
	if err != nil || len(response.GetItems()) != 0 || response.GetNextCursor() != "c" {
		t.Fatalf("got %v %v", response, err)
	}
}
