// Package provider sends Silo watches to BetaSeries through the webhook
// BetaSeries offers for Plex.
package provider

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
)

const (
	capabilityID = "betaseries"
	// configPlexUsername is the connection form field "plex_username" of the
	// "betaseries" config schema in manifest.json.
	configPlexUsername = "betaseries.plex_username"

	// Keys of the secret attributes Silo stores, encrypted, with the token.
	attributeConnectedAt  = "connected_at"
	attributePlexUsername = "plex_username"
)

var errIncompleteConnection = errors.New("Connexion BetaSeries incomplète : déconnectez puis reconnectez / Incomplete BetaSeries connection: disconnect and connect again")

// Server implements watch_sync_provider.v1. It keeps no state: Silo passes the
// credentials with every call.
type Server struct {
	pluginv1.UnimplementedWatchSyncProviderServer
	client *webhookClient
	now    func() time.Time
}

// NewServer returns a provider that talks to BetaSeries.
func NewServer() *Server {
	return &Server{client: newWebhookClient(), now: time.Now}
}

// connection is the decoded form of the credentials of one Silo profile.
type connection struct {
	token       string
	username    string
	connectedAt time.Time
}

// ExchangeAPIKey connects a profile. It can only check the format: BetaSeries
// answers a wrong token exactly like a right one.
func (s *Server) ExchangeAPIKey(_ context.Context, request *pluginv1.WatchSyncExchangeAPIKeyRequest) (*pluginv1.WatchSyncCredentialResponse, error) {
	if fault := checkCapability(request.GetCapabilityId()); fault != nil {
		return &pluginv1.WatchSyncCredentialResponse{Fault: fault}, nil
	}
	token, err := parseToken(request.GetApiKey())
	if err != nil {
		return &pluginv1.WatchSyncCredentialResponse{Fault: invalidRequest(err)}, nil
	}
	username, err := parseUsername(request.GetProviderConfig().GetValues()[configPlexUsername])
	if err == nil && strings.Contains(username, token) {
		err = errInvalidUsername
	}
	if err != nil {
		return &pluginv1.WatchSyncCredentialResponse{Fault: invalidRequest(err)}, nil
	}
	return credentialResponse(connection{token: token, username: username, connectedAt: s.now()}), nil
}

// RefreshCredentials returns the same credentials, because the token does not
// expire.
func (s *Server) RefreshCredentials(_ context.Context, request *pluginv1.WatchSyncRefreshCredentialsRequest) (*pluginv1.WatchSyncCredentialResponse, error) {
	conn, fault := readConnection(request.GetContext())
	if fault != nil {
		return &pluginv1.WatchSyncCredentialResponse{Fault: fault}, nil
	}
	return credentialResponse(conn), nil
}

func (s *Server) GetAccount(_ context.Context, request *pluginv1.WatchSyncGetAccountRequest) (*pluginv1.WatchSyncGetAccountResponse, error) {
	conn, fault := readConnection(request.GetContext())
	if fault != nil {
		return &pluginv1.WatchSyncGetAccountResponse{Fault: fault}, nil
	}
	return &pluginv1.WatchSyncGetAccountResponse{Account: conn.account()}, nil
}

// ListRemoteState reports nothing: the webhook cannot be read.
func (s *Server) ListRemoteState(_ context.Context, request *pluginv1.WatchSyncListRemoteStateRequest) (*pluginv1.WatchSyncListRemoteStateResponse, error) {
	return &pluginv1.WatchSyncListRemoteStateResponse{NextCursor: request.GetCursor()}, nil
}

func readConnection(authenticated *pluginv1.WatchSyncAuthenticatedContext) (connection, *pluginv1.WatchSyncFault) {
	if fault := checkCapability(authenticated.GetCapabilityId()); fault != nil {
		return connection{}, fault
	}
	credentials := authenticated.GetCredentials()
	attributes := credentials.GetSecretAttributes()
	token, tokenErr := parseToken(credentials.GetAccessToken())
	username, usernameErr := parseUsername(attributes[attributePlexUsername])
	connectedAt, timeErr := time.Parse(time.RFC3339Nano, attributes[attributeConnectedAt])
	if errors.Join(tokenErr, usernameErr, timeErr) != nil {
		return connection{}, newFault(pluginv1.WatchSyncFaultCode_WATCH_SYNC_FAULT_CODE_INVALID_CREDENTIAL, errIncompleteConnection.Error())
	}
	return connection{token: token, username: username, connectedAt: connectedAt}, nil
}

func credentialResponse(conn connection) *pluginv1.WatchSyncCredentialResponse {
	attributes := map[string]string{
		attributeConnectedAt: conn.connectedAt.UTC().Format(time.RFC3339Nano),
	}
	if conn.username != "" {
		attributes[attributePlexUsername] = conn.username
	}
	return &pluginv1.WatchSyncCredentialResponse{
		Credentials: &pluginv1.WatchSyncCredentials{
			AccessToken:      conn.token,
			SecretAttributes: attributes,
		},
		Account: conn.account(),
	}
}

// account identifies the connection by a hash, since BetaSeries gives no
// account ID and the token must stay secret.
func (c connection) account() *pluginv1.WatchSyncAccount {
	sum := sha256.Sum256([]byte("betaseries:" + c.token))
	return &pluginv1.WatchSyncAccount{
		ExternalSubject: hex.EncodeToString(sum[:16]),
		Username:        c.username,
		DisplayName:     "BetaSeries",
	}
}
