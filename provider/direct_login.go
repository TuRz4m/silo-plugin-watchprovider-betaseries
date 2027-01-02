package provider

import (
	"context"
	"errors"
	"net/http"
	"time"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"

	"github.com/TuRz4m/silo-plugin-watchprovider-betaseries/internal/betalogin"
)

var (
	errRefusedKey    = errors.New("BetaSeries refuse la clé API des paramètres de l'extension : vérifiez-la")
	errRefusedSecret = errors.New("BetaSeries refuse cette connexion : vérifiez la clé secrète dans les paramètres de l'extension, puis recommencez")
)

// directLogin logs members in with the administrator's own key, without the
// relay.
type directLogin struct {
	client *betalogin.Client
	apiKey string
}

func newDirectLogin(settings loginSettings, apiURL string) *directLogin {
	return &directLogin{apiKey: settings.apiKey, client: betalogin.New(betalogin.Options{
		ClientID: settings.apiKey, ClientSecret: settings.apiSecret, UserAgent: userAgent, BaseURL: apiURL,
	})}
}

func (d *directLogin) startLogin(ctx context.Context) (betalogin.DeviceLogin, *pluginv1.WatchSyncFault) {
	login, err := d.client.Start(ctx)
	if err != nil {
		return betalogin.DeviceLogin{}, directFault(err)
	}
	if !isComplete(login) {
		return betalogin.DeviceLogin{}, faultOf(&apiFailure{kind: failureUnavailable})
	}
	return login, nil
}

func (d *directLogin) checkLogin(ctx context.Context, deviceCode string) (loginStatus, *pluginv1.WatchSyncFault) {
	status, token, err := d.client.Exchange(ctx, deviceCode)
	if err != nil {
		return loginStatus{}, directFault(err)
	}
	if status == betalogin.StatusRefused {
		return loginStatus{}, invalidRequest(errRefusedSecret)
	}
	return loginStatus{Status: status, AccessToken: token, ClientID: d.apiKey}, nil
}

func directFault(err error) *pluginv1.WatchSyncFault {
	var answer *betalogin.Error
	if errors.As(err, &answer) {
		switch {
		case answer.HTTPStatus == http.StatusTooManyRequests:
			return rateLimitedFault(parseRetryAfter(answer.RetryAfter, time.Now()))
		case answer.Code == betalogin.CodeBadKey:
			return invalidRequest(errRefusedKey)
		}
	}
	return faultOf(&apiFailure{kind: failureUnavailable})
}
