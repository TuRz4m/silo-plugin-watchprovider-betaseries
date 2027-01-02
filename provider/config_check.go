package provider

import (
	"context"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
)

// ConfigurationCheck tests the extension's settings when an administrator asks
// for it.
type ConfigurationCheck struct {
	pluginv1.UnimplementedConfigurationChecksServer
	login *DeviceAuthorization
}

// ConfigurationCheck returns the check of the settings this login uses.
func (d *DeviceAuthorization) ConfigurationCheck() *ConfigurationCheck {
	return &ConfigurationCheck{login: d}
}

// TestConfiguration starts a login that nobody will finish. This proves that the
// relay accepts this server, or that BetaSeries knows the key. It cannot prove
// that the secret is right: BetaSeries checks it only once a member approves.
func (c *ConfigurationCheck) TestConfiguration(ctx context.Context, request *pluginv1.TestConfigurationRequest) (*pluginv1.TestConfigurationResponse, error) {
	settings, err := readLoginSettings(entryValues(request.GetConfig()))
	if err != nil {
		return &pluginv1.TestConfigurationResponse{Message: err.Error()}, nil
	}
	if _, fault := c.login.service(settings).startLogin(ctx); fault != nil {
		if settings.serviceURL != "" && fault.GetCode() == pluginv1.WatchSyncFaultCode_WATCH_SYNC_FAULT_CODE_TEMPORARY {
			return &pluginv1.TestConfigurationResponse{Message: "Aucun service de connexion ne répond à cette adresse : vérifiez-la, ou réessayez plus tard"}, nil
		}
		return &pluginv1.TestConfigurationResponse{Message: fault.GetSafeMessage()}, nil
	}
	return &pluginv1.TestConfigurationResponse{Ok: true}, nil
}
