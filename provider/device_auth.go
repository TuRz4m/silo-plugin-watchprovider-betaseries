package provider

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"time"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/TuRz4m/silo-plugin-watchprovider-betaseries/internal/betalogin"
)

const (
	defaultPollSeconds   = 5
	defaultExpirySeconds = 30 * 60
)

var (
	errIncompleteLogin = errors.New("Connexion incomplète : recommencez")
	errSettingsChanged = errors.New("Les paramètres de l'extension ont changé pendant la connexion : recommencez")
)

// loginService is one of the two ways to log a member in: the relay, or the
// administrator's own key.
type loginService interface {
	startLogin(ctx context.Context) (betalogin.DeviceLogin, *pluginv1.WatchSyncFault)
	checkLogin(ctx context.Context, deviceCode string) (loginStatus, *pluginv1.WatchSyncFault)
}

// startedLogin is what Silo keeps between the two steps of a login. With names
// the way it started, as the code is worth nothing with another.
type startedLogin struct {
	With       string `json:"with"`
	DeviceCode string `json:"device_code"`
}

// DeviceAuthorization logs a profile in to BetaSeries: Silo shows a code, and
// the member types it on the BetaSeries site.
type DeviceAuthorization struct {
	pluginv1.UnimplementedWatchSyncDeviceAuthorizationServiceServer
	apiURL string // empty for BetaSeries, set by tests
	now    func() time.Time
}

// NewDeviceAuthorization returns a login service that follows the extension's
// settings.
func NewDeviceAuthorization() *DeviceAuthorization {
	return &DeviceAuthorization{now: time.Now}
}

func (d *DeviceAuthorization) service(settings loginSettings) loginService {
	if settings.serviceURL != "" {
		return newRelayClient(settings.serviceURL)
	}
	return newDirectLogin(settings, d.apiURL)
}

// Start asks for a code to show.
func (d *DeviceAuthorization) Start(ctx context.Context, request *pluginv1.WatchSyncDeviceAuthorizationServiceStartRequest) (*pluginv1.WatchSyncDeviceAuthorizationServiceStartResponse, error) {
	if fault := checkCapability(request.GetCapabilityId()); fault != nil {
		return &pluginv1.WatchSyncDeviceAuthorizationServiceStartResponse{Fault: fault}, nil
	}
	settings, err := readLoginSettings(configValues(request.GetProviderConfig()))
	if err != nil {
		return &pluginv1.WatchSyncDeviceAuthorizationServiceStartResponse{Fault: invalidRequest(err)}, nil
	}
	login, fault := d.service(settings).startLogin(ctx)
	if fault != nil {
		return &pluginv1.WatchSyncDeviceAuthorizationServiceStartResponse{Fault: fault}, nil
	}
	return &pluginv1.WatchSyncDeviceAuthorizationServiceStartResponse{
		UserCode:        login.UserCode,
		VerificationUrl: login.VerificationURL,
		ProviderState:   []byte(encode(startedLogin{With: settings.id(), DeviceCode: login.DeviceCode})),
		PollingInterval: durationpb.New(positiveSeconds(login.Interval, defaultPollSeconds)),
		ExpiresAt:       timestamppb.New(d.now().Add(positiveSeconds(login.ExpiresIn, defaultExpirySeconds))),
	}, nil
}

// Poll checks whether the member has approved the code.
func (d *DeviceAuthorization) Poll(ctx context.Context, request *pluginv1.WatchSyncDeviceAuthorizationServicePollRequest) (*pluginv1.WatchSyncDeviceAuthorizationServicePollResponse, error) {
	if fault := checkCapability(request.GetCapabilityId()); fault != nil {
		return &pluginv1.WatchSyncDeviceAuthorizationServicePollResponse{Fault: fault}, nil
	}
	settings, err := readLoginSettings(configValues(request.GetProviderConfig()))
	if err != nil {
		return &pluginv1.WatchSyncDeviceAuthorizationServicePollResponse{Fault: invalidRequest(err)}, nil
	}
	var started startedLogin
	if json.Unmarshal(request.GetProviderState(), &started) != nil || started.DeviceCode == "" {
		return &pluginv1.WatchSyncDeviceAuthorizationServicePollResponse{Fault: invalidRequest(errIncompleteLogin)}, nil
	}
	if started.With != settings.id() {
		return &pluginv1.WatchSyncDeviceAuthorizationServicePollResponse{Fault: invalidRequest(errSettingsChanged)}, nil
	}
	login, fault := d.service(settings).checkLogin(ctx, started.DeviceCode)
	if fault != nil {
		return &pluginv1.WatchSyncDeviceAuthorizationServicePollResponse{Fault: fault}, nil
	}
	return d.pollResponse(login), nil
}

func (d *DeviceAuthorization) pollResponse(login loginStatus) *pluginv1.WatchSyncDeviceAuthorizationServicePollResponse {
	switch login.Status {
	case betalogin.StatusPending:
		return &pluginv1.WatchSyncDeviceAuthorizationServicePollResponse{Status: pluginv1.WatchSyncDeviceAuthorizationStatus_WATCH_SYNC_DEVICE_AUTHORIZATION_STATUS_PENDING}
	case betalogin.StatusDenied:
		return &pluginv1.WatchSyncDeviceAuthorizationServicePollResponse{Status: pluginv1.WatchSyncDeviceAuthorizationStatus_WATCH_SYNC_DEVICE_AUTHORIZATION_STATUS_DENIED}
	case betalogin.StatusExpired:
		return &pluginv1.WatchSyncDeviceAuthorizationServicePollResponse{Status: pluginv1.WatchSyncDeviceAuthorizationStatus_WATCH_SYNC_DEVICE_AUTHORIZATION_STATUS_EXPIRED}
	case betalogin.StatusAuthorized:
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
