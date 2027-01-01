package provider

import (
	"cmp"
	"context"
	"errors"
	"time"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	defaultPollSeconds   = 5
	defaultExpirySeconds = 30 * 60
)

// DeviceAuthorization logs a profile in to BetaSeries: Silo shows a code, and
// the member types it on the BetaSeries site.
type DeviceAuthorization struct {
	pluginv1.UnimplementedWatchSyncDeviceAuthorizationServiceServer
	relay *relayClient
	now   func() time.Time
}

// NewDeviceAuthorization returns a login service that uses the public relay.
func NewDeviceAuthorization() *DeviceAuthorization {
	return &DeviceAuthorization{relay: newRelayClient(), now: time.Now}
}

// Start asks for a code to show.
func (d *DeviceAuthorization) Start(ctx context.Context, request *pluginv1.WatchSyncDeviceAuthorizationServiceStartRequest) (*pluginv1.WatchSyncDeviceAuthorizationServiceStartResponse, error) {
	if fault := checkCapability(request.GetCapabilityId()); fault != nil {
		return &pluginv1.WatchSyncDeviceAuthorizationServiceStartResponse{Fault: fault}, nil
	}
	login, fault := d.relay.startLogin(ctx)
	if fault != nil {
		return &pluginv1.WatchSyncDeviceAuthorizationServiceStartResponse{Fault: fault}, nil
	}
	return &pluginv1.WatchSyncDeviceAuthorizationServiceStartResponse{
		UserCode:        login.UserCode,
		VerificationUrl: login.VerificationURL,
		ProviderState:   []byte(login.DeviceCode),
		PollingInterval: durationpb.New(positiveSeconds(login.Interval, defaultPollSeconds)),
		ExpiresAt:       timestamppb.New(d.now().Add(positiveSeconds(login.ExpiresIn, defaultExpirySeconds))),
	}, nil
}

// Poll checks whether the member has approved the code.
func (d *DeviceAuthorization) Poll(ctx context.Context, request *pluginv1.WatchSyncDeviceAuthorizationServicePollRequest) (*pluginv1.WatchSyncDeviceAuthorizationServicePollResponse, error) {
	fault := checkCapability(request.GetCapabilityId())
	if fault == nil && len(request.GetProviderState()) == 0 {
		fault = invalidRequest(errors.New("Connexion incomplète : recommencez / Incomplete login: start again"))
	}
	if fault != nil {
		return &pluginv1.WatchSyncDeviceAuthorizationServicePollResponse{Fault: fault}, nil
	}
	login, fault := d.relay.checkLogin(ctx, string(request.GetProviderState()))
	if fault != nil {
		return &pluginv1.WatchSyncDeviceAuthorizationServicePollResponse{Fault: fault}, nil
	}
	return d.pollResponse(login), nil
}

func (d *DeviceAuthorization) pollResponse(login loginStatus) *pluginv1.WatchSyncDeviceAuthorizationServicePollResponse {
	switch login.Status {
	case "pending":
		return &pluginv1.WatchSyncDeviceAuthorizationServicePollResponse{Status: pluginv1.WatchSyncDeviceAuthorizationStatus_WATCH_SYNC_DEVICE_AUTHORIZATION_STATUS_PENDING}
	case "denied":
		return &pluginv1.WatchSyncDeviceAuthorizationServicePollResponse{Status: pluginv1.WatchSyncDeviceAuthorizationStatus_WATCH_SYNC_DEVICE_AUTHORIZATION_STATUS_DENIED}
	case "expired":
		return &pluginv1.WatchSyncDeviceAuthorizationServicePollResponse{Status: pluginv1.WatchSyncDeviceAuthorizationStatus_WATCH_SYNC_DEVICE_AUTHORIZATION_STATUS_EXPIRED}
	case "authorized":
		conn := connection{token: login.AccessToken, clientID: login.ClientID, connectedAt: d.now()}
		if conn.valid() {
			return &pluginv1.WatchSyncDeviceAuthorizationServicePollResponse{
				Status:      pluginv1.WatchSyncDeviceAuthorizationStatus_WATCH_SYNC_DEVICE_AUTHORIZATION_STATUS_AUTHORIZED,
				Credentials: conn.credentials(),
			}
		}
	}
	return &pluginv1.WatchSyncDeviceAuthorizationServicePollResponse{Fault: relayUnavailable()}
}

func positiveSeconds(seconds, fallback int) time.Duration {
	return time.Duration(cmp.Or(max(seconds, 0), fallback)) * time.Second
}
