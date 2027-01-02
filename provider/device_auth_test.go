package provider

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
)

const (
	loginAnswer = `{"device_code":"device-code","user_code":"955-247","verification_url":"https://www.betaseries.com/device","expires_in":1800,"interval":5}`

	pending    = pluginv1.WatchSyncDeviceAuthorizationStatus_WATCH_SYNC_DEVICE_AUTHORIZATION_STATUS_PENDING
	authorized = pluginv1.WatchSyncDeviceAuthorizationStatus_WATCH_SYNC_DEVICE_AUTHORIZATION_STATUS_AUTHORIZED
	denied     = pluginv1.WatchSyncDeviceAuthorizationStatus_WATCH_SYNC_DEVICE_AUTHORIZATION_STATUS_DENIED
	expired    = pluginv1.WatchSyncDeviceAuthorizationStatus_WATCH_SYNC_DEVICE_AUTHORIZATION_STATUS_EXPIRED
	noStatus   = pluginv1.WatchSyncDeviceAuthorizationStatus_WATCH_SYNC_DEVICE_AUTHORIZATION_STATUS_UNSPECIFIED

	forbidden = pluginv1.WatchSyncFaultCode_WATCH_SYNC_FAULT_CODE_PERMISSION_DENIED
)

// loginUnderTest is the login service with the extension's settings.
type loginUnderTest struct {
	*DeviceAuthorization
	config *pluginv1.WatchSyncProviderConfig
}

// newFakeSite answers every call the same way and records it.
func newFakeSite(t *testing.T, status int, body string, received *[]string) string {
	t.Helper()
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if received != nil {
			data, _ := io.ReadAll(r.Body)
			*received = append(*received, r.Method+" "+r.URL.Path+" "+string(data))
		}
		w.Header().Set("Retry-After", "30")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(site.Close)
	return site.URL
}

// newLogin connects the login service to a relay that always answers the same.
func newLogin(t *testing.T, status int, body string, received *[]string) loginUnderTest {
	t.Helper()
	login := NewDeviceAuthorization()
	login.apiURL = "http://127.0.0.1:1" // the relay way must not call BetaSeries
	login.now = func() time.Time { return connectedAt }
	return loginUnderTest{login, serviceConfig(newFakeSite(t, status, body, received))}
}

func serviceConfig(address string) *pluginv1.WatchSyncProviderConfig {
	return &pluginv1.WatchSyncProviderConfig{Values: map[string]string{settingServiceURL: address}}
}

func start(t *testing.T, login loginUnderTest) *pluginv1.WatchSyncDeviceAuthorizationServiceStartResponse {
	t.Helper()
	response, err := login.Start(t.Context(), &pluginv1.WatchSyncDeviceAuthorizationServiceStartRequest{
		CapabilityId: capabilityID, ProviderConfig: login.config,
	})
	if err != nil {
		t.Fatal(err)
	}
	return response
}

// state is what Silo keeps of a login started with these settings.
func (l loginUnderTest) state(deviceCode string) []byte {
	settings, err := readLoginSettings(configValues(l.config))
	if err != nil {
		panic(err)
	}
	return []byte(encode(startedLogin{With: settings.id(), DeviceCode: deviceCode}))
}

func pollState(t *testing.T, login loginUnderTest, state []byte) *pluginv1.WatchSyncDeviceAuthorizationServicePollResponse {
	t.Helper()
	response, err := login.Poll(t.Context(), &pluginv1.WatchSyncDeviceAuthorizationServicePollRequest{
		CapabilityId: capabilityID, ProviderConfig: login.config, ProviderState: state,
	})
	if err != nil {
		t.Fatal(err)
	}
	return response
}

func poll(t *testing.T, login loginUnderTest) *pluginv1.WatchSyncDeviceAuthorizationServicePollResponse {
	t.Helper()
	return pollState(t, login, login.state("device-code"))
}

func TestStartShowsTheCode(t *testing.T) {
	var received []string
	login := newLogin(t, 200, loginAnswer, &received)
	response := start(t, login)
	if response.GetFault() != nil || response.GetUserCode() != "955-247" ||
		response.GetVerificationUrl() != "https://www.betaseries.com/device" ||
		string(response.GetProviderState()) != string(login.state("device-code")) ||
		response.GetPollingInterval().AsDuration() != 5*time.Second ||
		!response.GetExpiresAt().AsTime().Equal(connectedAt.Add(30*time.Minute)) {
		t.Fatalf("got %v", response)
	}
	if len(received) != 1 || !strings.HasPrefix(received[0], "POST /v1/device") {
		t.Errorf("sent %v", received)
	}
}

func TestStartFillsInMissingTimes(t *testing.T) {
	response := start(t, newLogin(t, 200, `{"device_code":"d","user_code":"u","verification_url":"https://betaseries.com/device"}`, nil))
	if response.GetFault() != nil || response.GetPollingInterval().AsDuration() != 5*time.Second ||
		!response.GetExpiresAt().AsTime().After(connectedAt) {
		t.Fatalf("got %v", response)
	}
}

// The member types a code on this page, so it must be BetaSeries.
func TestStartRefusesOtherSites(t *testing.T) {
	for _, page := range []string{
		"http://www.betaseries.com/device", "https://betaseries.com.evil.example/device",
		"https://evilbetaseries.com/device", "javascript:alert(1)", "", "https://u@www.betaseries.com:1/",
	} {
		body, _ := json.Marshal(map[string]any{"device_code": "d", "user_code": "u", "verification_url": page})
		if response := start(t, newLogin(t, 200, string(body), nil)); response.GetFault().GetCode() != temporary || response.GetVerificationUrl() != "" {
			t.Errorf("%q: got %v", page, response)
		}
	}
}

func TestPollStatuses(t *testing.T) {
	for body, want := range map[string]pluginv1.WatchSyncDeviceAuthorizationStatus{
		`{"status":"pending"}`: pending, `{"status":"denied"}`: denied, `{"status":"expired"}`: expired,
	} {
		var received []string
		response := poll(t, newLogin(t, 200, body, &received))
		if response.GetStatus() != want || response.GetFault() != nil || response.GetCredentials() != nil {
			t.Errorf("%s: got %v", body, response)
		}
		if received[0] != `POST /v1/token {"device_code":"device-code"}` {
			t.Errorf("sent %v", received)
		}
	}
}

func TestPollReturnsWorkingCredentials(t *testing.T) {
	response := poll(t, newLogin(t, 200, `{"status":"authorized","access_token":"`+testToken+`","client_id":"`+testClientID+`"}`, nil))
	if response.GetStatus() != authorized || response.GetFault() != nil {
		t.Fatalf("got %v", response.GetFault())
	}
	conn, fault := readConnection(&pluginv1.WatchSyncAuthenticatedContext{CapabilityId: capabilityID, Credentials: response.GetCredentials()})
	if fault != nil || conn.token != testToken || conn.clientID != testClientID || !conn.connectedAt.Equal(connectedAt) {
		t.Fatalf("the credentials do not work: %v", fault)
	}
}

func TestRelayFailures(t *testing.T) {
	for name, c := range map[string]struct {
		status int
		body   string
		want   pluginv1.WatchSyncFaultCode
	}{
		"private":        {403, `{"error":"private"}`, forbidden},
		"blocked proxy":  {403, `<html>`, temporary},
		"rate limited":   {429, `{"error":"rate_limited"}`, rateLimited},
		"upstream":       {502, `{"error":"upstream"}`, temporary},
		"proxy error":    {502, `<html>`, temporary},
		"invalid":        {400, `{"error":"invalid_request"}`, temporary},
		"HTML":           {200, `<html>`, temporary},
		"empty":          {200, `{}`, temporary},
		"redirect":       {302, ``, temporary},
		"unknown status": {200, `{"status":"new"}`, temporary},
		"no token":       {200, `{"status":"authorized","client_id":"k"}`, temporary},
		"no key":         {200, `{"status":"authorized","access_token":"` + testToken + `"}`, temporary},
	} {
		t.Run(name, func(t *testing.T) {
			login := newLogin(t, c.status, c.body, nil)
			polled := poll(t, login)
			if polled.GetFault().GetCode() != c.want || polled.GetStatus() != noStatus || polled.GetCredentials() != nil {
				t.Errorf("poll: got %v", polled)
			}
			if got := start(t, login).GetFault(); got.GetCode() != c.want || strings.Contains(got.GetSafeMessage(), testToken) {
				t.Errorf("start: got %v", got)
			}
			if c.want == rateLimited && polled.GetFault().GetRetryAfter().AsDuration() != 30*time.Second {
				t.Errorf("delay = %v", polled.GetFault().GetRetryAfter())
			}
		})
	}
}

func TestLoginChecksItsInput(t *testing.T) {
	login := newLogin(t, 200, loginAnswer, nil)
	// Before beta 9, the state was the device code alone.
	for _, state := range []string{"", "device-code", "{}"} {
		if got := pollState(t, login, []byte(state)).GetFault().GetCode(); got != badRequest {
			t.Errorf("state %q: %v", state, got)
		}
	}
	started, _ := login.Start(t.Context(), &pluginv1.WatchSyncDeviceAuthorizationServiceStartRequest{CapabilityId: "trakt"})
	polled, _ := login.Poll(t.Context(), &pluginv1.WatchSyncDeviceAuthorizationServicePollRequest{CapabilityId: "trakt", ProviderState: []byte("x")})
	if started.GetFault().GetCode() != badRequest || polled.GetFault().GetCode() != badRequest {
		t.Errorf("other capability: %v %v", started, polled)
	}
}
