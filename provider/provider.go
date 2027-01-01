// Package provider syncs Silo profiles with BetaSeries through its API.
package provider

import (
	"context"
	"regexp"
	"strconv"
	"time"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
)

const (
	capabilityID = "betaseries"

	// Keys of the secret attributes Silo stores, encrypted, with the token.
	attributeConnectedAt = "connected_at"
	attributeClientID    = "client_id"
)

// Server implements watch_sync_provider.v1. It keeps no state: Silo passes the
// credentials with every call.
type Server struct {
	pluginv1.UnimplementedWatchSyncProviderServer
	api *apiClient
	now func() time.Time
}

// NewServer returns a provider that talks to BetaSeries.
func NewServer() *Server {
	return &Server{api: newAPIClient(), now: time.Now}
}

// connection is the decoded form of the credentials of one Silo profile.
type connection struct {
	token string
	// clientID is the app's public key, which every call needs. It comes from
	// the relay at login, so that it is not in this repository.
	clientID    string
	connectedAt time.Time
}

// headerValuePattern accepts what can be sent in an HTTP header.
var headerValuePattern = regexp.MustCompile(`^[!-~]+$`)

func (c connection) valid() bool {
	return headerValuePattern.MatchString(c.token) && headerValuePattern.MatchString(c.clientID) && !c.connectedAt.IsZero()
}

func (c connection) credentials() *pluginv1.WatchSyncCredentials {
	return &pluginv1.WatchSyncCredentials{
		AccessToken: c.token,
		SecretAttributes: map[string]string{
			attributeConnectedAt: c.connectedAt.UTC().Format(time.RFC3339Nano),
			attributeClientID:    c.clientID,
		},
	}
}

// RefreshCredentials returns the same credentials, because BetaSeries tokens do
// not expire.
func (s *Server) RefreshCredentials(_ context.Context, request *pluginv1.WatchSyncRefreshCredentialsRequest) (*pluginv1.WatchSyncCredentialResponse, error) {
	conn, fault := readConnection(request.GetContext())
	if fault != nil {
		return &pluginv1.WatchSyncCredentialResponse{Fault: fault}, nil
	}
	return &pluginv1.WatchSyncCredentialResponse{Credentials: conn.credentials()}, nil
}

// GetAccount says which BetaSeries member the profile is logged in as.
func (s *Server) GetAccount(ctx context.Context, request *pluginv1.WatchSyncGetAccountRequest) (*pluginv1.WatchSyncGetAccountResponse, error) {
	conn, fault := readConnection(request.GetContext())
	if fault != nil {
		return &pluginv1.WatchSyncGetAccountResponse{Fault: fault}, nil
	}
	found, err := s.fetchMember(ctx, conn)
	if kind := asFailure(err).kind; err != nil && (kind == failureUnavailable || kind == failureItem) {
		// Silo throws a new login away if this fails, so a brief failure gets a
		// second chance.
		found, err = s.fetchMember(ctx, conn)
	}
	if err != nil {
		return &pluginv1.WatchSyncGetAccountResponse{Fault: faultOf(err)}, nil
	}
	return &pluginv1.WatchSyncGetAccountResponse{Account: &pluginv1.WatchSyncAccount{
		ExternalSubject: strconv.Itoa(found.ID),
		Username:        found.Login,
		DisplayName:     found.Login,
	}}, nil
}

type member struct {
	ID    int    `json:"id"`
	Login string `json:"login"`
}

// fetchMember also serves as a check that BetaSeries works: other calls answer
// a refused token as if nobody was logged in.
func (s *Server) fetchMember(ctx context.Context, conn connection) (member, error) {
	var answer struct {
		Member member `json:"member"`
	}
	if err := s.api.get(ctx, conn, "/members/infos", nil, &answer); err != nil {
		return member{}, err
	}
	if answer.Member.ID == 0 {
		return member{}, &apiFailure{kind: failureUnavailable}
	}
	return answer.Member, nil
}

// ListRemoteState reports nothing yet.
func (s *Server) ListRemoteState(_ context.Context, request *pluginv1.WatchSyncListRemoteStateRequest) (*pluginv1.WatchSyncListRemoteStateResponse, error) {
	return &pluginv1.WatchSyncListRemoteStateResponse{NextCursor: request.GetCursor()}, nil
}

func readConnection(authenticated *pluginv1.WatchSyncAuthenticatedContext) (connection, *pluginv1.WatchSyncFault) {
	if fault := checkCapability(authenticated.GetCapabilityId()); fault != nil {
		return connection{}, fault
	}
	credentials := authenticated.GetCredentials()
	attributes := credentials.GetSecretAttributes()
	connectedAt, err := time.Parse(time.RFC3339Nano, attributes[attributeConnectedAt])
	conn := connection{token: credentials.GetAccessToken(), clientID: attributes[attributeClientID], connectedAt: connectedAt}
	if err != nil || !conn.valid() {
		return connection{}, reconnectFault("Cette connexion date d'une ancienne version : déconnectez puis reconnectez BetaSeries / This connection is from an older version: disconnect BetaSeries, then connect again")
	}
	return conn, nil
}
