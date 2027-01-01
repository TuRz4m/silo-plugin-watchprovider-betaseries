package provider

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

var connectedAt = time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)

type receivedRequest struct {
	method, path, token, contentType, userAgent, payload string
}

// fakeBetaSeries answers each request with the next status (the last one
// repeats) and records what it received.
type fakeBetaSeries struct {
	*httptest.Server
	mu       sync.Mutex
	statuses []int
	headers  http.Header
	onHit    func()
	requests []receivedRequest
}

func newFakeBetaSeries(t *testing.T, statuses ...int) *fakeBetaSeries {
	t.Helper()
	fake := &fakeBetaSeries{statuses: statuses, headers: http.Header{}}
	fake.Server = httptest.NewServer(http.HandlerFunc(fake.handle))
	t.Cleanup(fake.Close)
	return fake
}

func (f *fakeBetaSeries) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	status := http.StatusOK
	if len(f.statuses) > 0 {
		status = f.statuses[min(len(f.requests), len(f.statuses)-1)]
	}
	f.requests = append(f.requests, receivedRequest{
		method: r.Method, path: r.URL.Path, token: r.URL.Query().Get("token"),
		contentType: r.Header.Get("Content-Type"), userAgent: r.UserAgent(), payload: r.FormValue("payload"),
	})
	if f.onHit != nil {
		f.onHit()
	}
	for name, values := range f.headers {
		w.Header()[name] = values
	}
	w.WriteHeader(status)
}

func (f *fakeBetaSeries) received() []receivedRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]receivedRequest(nil), f.requests...)
}

func newTestServer(endpoint string) *Server {
	server := NewServer()
	server.client.endpoint = endpoint + webhookPath
	server.now = func() time.Time { return connectedAt }
	return server
}

func authContext() *pluginv1.WatchSyncAuthenticatedContext {
	return &pluginv1.WatchSyncAuthenticatedContext{
		CapabilityId: capabilityID,
		Credentials: &pluginv1.WatchSyncCredentials{
			AccessToken: testToken,
			SecretAttributes: map[string]string{
				attributeConnectedAt:  connectedAt.Format(time.RFC3339Nano),
				attributePlexUsername: "PlexUser",
			},
		},
	}
}

func watchedEvent(id string) *pluginv1.WatchSyncEvent {
	return &pluginv1.WatchSyncEvent{
		EventId:    id,
		Operation:  pluginv1.WatchSyncOperation_WATCH_SYNC_OPERATION_MARK_WATCHED,
		OccurredAt: timestamppb.New(connectedAt.Add(time.Minute)),
		Media:      episodeMedia(),
	}
}
