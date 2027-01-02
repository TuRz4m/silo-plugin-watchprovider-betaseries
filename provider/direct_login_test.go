package provider

import (
	"strings"
	"testing"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
)

const ownKey = "my-own-key"

// newOwnKeyLogin connects the login service to a BetaSeries that always answers
// the same, with the administrator's own key.
func newOwnKeyLogin(t *testing.T, status int, body string, received *[]string) loginUnderTest {
	t.Helper()
	login := newLogin(t, 500, "", nil)
	login.apiURL = newFakeSite(t, status, body, received)
	login.config = ownKeyConfig(ownKey, testSecret)
	login.config.Values[settingServiceURL] = "http://127.0.0.1:1" // must not be called
	return login
}

func TestOwnKeyStartsWithoutTheRelay(t *testing.T) {
	var received []string
	response := start(t, newOwnKeyLogin(t, 200, loginAnswer, &received))
	if response.GetFault() != nil || response.GetUserCode() != "955-247" || response.GetVerificationUrl() != "https://www.betaseries.com/device" {
		t.Fatalf("got %v", response)
	}
	if len(received) != 1 || received[0] != "POST /oauth/device client_id="+ownKey {
		t.Errorf("sent %v", received)
	}
	if strings.Contains(response.String(), testSecret) {
		t.Error("the answer contains the secret")
	}
	evil := strings.Replace(loginAnswer, "www.betaseries.com", "evil.example", 1)
	if got := start(t, newOwnKeyLogin(t, 200, evil, nil)); got.GetFault().GetCode() != temporary {
		t.Errorf("another site was accepted: %v", got)
	}
}

func TestOwnKeyReturnsWorkingCredentials(t *testing.T) {
	var received []string
	response := poll(t, newOwnKeyLogin(t, 200, `{"access_token":"`+testToken+`"}`, &received))
	if response.GetStatus() != authorized || response.GetFault() != nil {
		t.Fatalf("got %v", response.GetFault())
	}
	conn, fault := readConnection(&pluginv1.WatchSyncAuthenticatedContext{CapabilityId: capabilityID, Credentials: response.GetCredentials()})
	if fault != nil || conn.token != testToken || conn.clientID != ownKey {
		t.Fatalf("the credentials do not work: %v", fault)
	}
	if received[0] != "POST /oauth/access_token client_id="+ownKey+"&client_secret="+testSecret+"&code=device-code" {
		t.Errorf("sent %v", received)
	}
	if strings.Contains(response.String(), testSecret) {
		t.Error("the credentials contain the secret")
	}
}

func TestOwnKeyAnswers(t *testing.T) {
	for name, c := range map[string]struct {
		status  int
		body    string
		want    pluginv1.WatchSyncDeviceAuthorizationStatus
		fault   pluginv1.WatchSyncFaultCode
		message string
	}{
		"pending":      {400, `{"errors":[{"code":2001,"text":"En attente de l'identification."}]}`, pending, 0, ""},
		"expired":      {400, `{"errors":[{"code":4003}]}`, expired, 0, ""},
		"denied":       {400, `{"errors":[{"code":4004}]}`, denied, 0, ""},
		"wrong secret": {400, `{"errors":[{"code":2001,"text":"Données d'identification incorrectes."}]}`, noStatus, badRequest, "clé secrète"},
		"wrong key":    {400, `{"errors":[{"code":1001,"text":"` + testSecret + `"}]}`, noStatus, badRequest, "clé API"},
		"rate limited": {429, ``, noStatus, rateLimited, ""},
		"down":         {502, `<html>`, noStatus, temporary, "BetaSeries"},
		"redirect":     {302, ``, noStatus, temporary, "BetaSeries"},
	} {
		t.Run(name, func(t *testing.T) {
			got := poll(t, newOwnKeyLogin(t, c.status, c.body, nil))
			message := got.GetFault().GetSafeMessage()
			if got.GetStatus() != c.want || got.GetFault().GetCode() != c.fault || !strings.Contains(message, c.message) || strings.Contains(message, testSecret) {
				t.Fatalf("got %v", got)
			}
			if c.fault == rateLimited && got.GetFault().GetRetryAfter().GetSeconds() != 30 {
				t.Errorf("delay = %v", got.GetFault().GetRetryAfter())
			}
		})
	}
}

// A login must end the way it started: the code belongs to one key.
func TestALoginStartsAgainWhenTheSettingsChange(t *testing.T) {
	own := newOwnKeyLogin(t, 200, `{"access_token":"`+testToken+`"}`, nil)
	relay := newLogin(t, 200, `{"status":"authorized"}`, nil)
	otherKey := own
	otherKey.config = ownKeyConfig("another-key", testSecret)
	for name, c := range map[string]struct{ now, before loginUnderTest }{
		"relay to key": {own, relay}, "key to relay": {relay, own}, "other key": {own, otherKey},
	} {
		got := pollState(t, c.now, c.before.state("device-code"))
		if got.GetFault().GetCode() != badRequest || !strings.Contains(got.GetFault().GetSafeMessage(), "recommencez") {
			t.Errorf("%s: got %v", name, got)
		}
	}
	// A corrected secret does not concern the code.
	corrected := own
	corrected.config = ownKeyConfig(ownKey, "another-secret")
	if got := pollState(t, corrected, own.state("device-code")); got.GetStatus() != authorized {
		t.Errorf("other secret: got %v", got)
	}
}

func TestBadSettingsStopTheLogin(t *testing.T) {
	login := newLogin(t, 200, loginAnswer, nil)
	state := login.state("device-code")
	login.config = ownKeyConfig(ownKey, "")
	if got := start(t, login).GetFault(); got.GetCode() != badRequest || !strings.Contains(got.GetSafeMessage(), "clé secrète") {
		t.Errorf("start: got %v", got)
	}
	if got := pollState(t, login, state).GetFault(); got.GetCode() != badRequest {
		t.Errorf("poll: got %v", got)
	}
}
