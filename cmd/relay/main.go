// Command relay runs the relay, for logins and public ratings. See relay/README.md.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/TuRz4m/silo-plugin-watchprovider-betaseries/relay"
)

const (
	healthTimeout   = 3 * time.Second
	shutdownTimeout = 10 * time.Second
	maxHeaderBytes  = 16 << 10
)

func main() {
	health := flag.Bool("healthcheck", false, "check that the relay is running, then exit")
	flag.Parse()
	log := slog.New(slog.NewTextHandler(os.Stdout, nil))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var err error
	if *health {
		err = checkHealth(os.Getenv)
	} else {
		err = serve(ctx, os.Getenv, log)
	}
	if err != nil {
		log.Error("relay failed", "error", err.Error())
		os.Exit(1)
	}
}

// serve runs the relay until ctx ends, then lets current requests finish.
func serve(ctx context.Context, getenv func(string) string, log *slog.Logger) error {
	config, err := relay.LoadConfig(getenv)
	if err != nil {
		return err
	}
	server := &http.Server{
		Addr:              config.Addr,
		Handler:           relay.NewHandler(config, log),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       time.Minute,
		MaxHeaderBytes:    maxHeaderBytes,
	}
	// One request per connection, so that the handler can hang up after it.
	server.SetKeepAlivesEnabled(false)
	failed := make(chan error, 1)
	go func() { failed <- server.ListenAndServe() }()
	log.Info("relay started", "address", config.Addr)

	select {
	case err := <-failed:
		return fmt.Errorf("could not listen: %w", err)
	case <-ctx.Done():
	}
	deadline, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
	defer cancel()
	if err := server.Shutdown(deadline); err != nil {
		return fmt.Errorf("could not stop cleanly: %w", err)
	}
	log.Info("relay stopped")
	return nil
}

// checkHealth lets Docker check the relay: the image has no shell or curl.
func checkHealth(getenv func(string) string) error {
	target, err := healthURL(getenv("RELAY_ADDR"))
	if err != nil {
		return err
	}
	client := &http.Client{Timeout: healthTimeout}
	response, err := client.Get(target)
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return errors.New("unhealthy: HTTP " + response.Status)
	}
	return nil
}

func healthURL(addr string) (string, error) {
	if addr == "" {
		addr = relay.DefaultAddr
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "", fmt.Errorf("RELAY_ADDR: %w", err)
	}
	if ip, err := netip.ParseAddr(host); host == "" || (err == nil && ip.IsUnspecified()) {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port) + "/healthz", nil
}
