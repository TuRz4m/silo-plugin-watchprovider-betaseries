package main

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

func settings(addr string) func(string) string {
	return func(name string) string {
		return map[string]string{
			"BETASERIES_CLIENT_ID": "key", "BETASERIES_CLIENT_SECRET": "secret",
			"RELAY_ALLOWED_IPS": "192.0.2.1", "RELAY_ADDR": addr,
		}[name]
	}
}

func freeAddr(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = listener.Close() }()
	return listener.Addr().String()
}

func TestServesUntilStoppedAndReportsHealth(t *testing.T) {
	addr := freeAddr(t)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- serve(ctx, settings(addr), log) }()

	deadline := time.Now().Add(10 * time.Second)
	for checkHealth(settings(addr)) != nil {
		if time.Now().After(deadline) {
			t.Fatal("the relay did not become healthy")
		}
		time.Sleep(20 * time.Millisecond)
	}
	response, err := http.Post("http://"+addr+"/v1/device", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusForbidden {
		t.Errorf("an address outside the list got %d", response.StatusCode)
	}

	// A stranger that announces a body and never sends it must not be waited for.
	stalled, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stalled.Close() }()
	_, _ = io.WriteString(stalled, "POST /v1/device HTTP/1.1\r\nHost: relay\r\nContent-Length: 1000\r\n\r\n")
	_ = stalled.SetReadDeadline(time.Now().Add(3 * time.Second))
	if answer, err := io.ReadAll(stalled); err != nil || !strings.Contains(string(answer), "403") {
		t.Errorf("a stalled request got %q %v", answer, err)
	}

	stop()
	if err := <-done; err != nil {
		t.Errorf("stopping returned %v", err)
	}
	if checkHealth(settings(addr)) == nil {
		t.Error("a stopped relay is reported healthy")
	}
}

func TestRefusesToStartWithoutSettings(t *testing.T) {
	err := serve(t.Context(), func(string) string { return "" }, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err == nil || !strings.Contains(err.Error(), "BETASERIES_CLIENT_ID") {
		t.Fatalf("got %v", err)
	}
}

func TestHealthURL(t *testing.T) {
	for addr, want := range map[string]string{
		"":               "http://127.0.0.1:8020/healthz",
		":9000":          "http://127.0.0.1:9000/healthz",
		"0.0.0.0:9000":   "http://127.0.0.1:9000/healthz",
		"[::]:9000":      "http://127.0.0.1:9000/healthz",
		"127.0.0.1:9000": "http://127.0.0.1:9000/healthz",
		"10.0.0.5:9000":  "http://10.0.0.5:9000/healthz",
	} {
		if got, err := healthURL(addr); err != nil || got != want {
			t.Errorf("%q: got %q %v, want %q", addr, got, err, want)
		}
	}
	if _, err := healthURL("nonsense"); err == nil {
		t.Error("an invalid address was accepted")
	}
}
