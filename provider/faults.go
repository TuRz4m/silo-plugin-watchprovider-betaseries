package provider

import (
	"time"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	"google.golang.org/protobuf/types/known/durationpb"
)

// Messages in faults are stored and shown by Silo. They must never contain the
// token or a raw HTTP error.
func newFault(code pluginv1.WatchSyncFaultCode, message string) *pluginv1.WatchSyncFault {
	return &pluginv1.WatchSyncFault{Code: code, SafeMessage: message}
}

func invalidRequest(err error) *pluginv1.WatchSyncFault {
	return newFault(pluginv1.WatchSyncFaultCode_WATCH_SYNC_FAULT_CODE_INVALID_REQUEST, err.Error())
}

func temporaryFault(message string) *pluginv1.WatchSyncFault {
	return newFault(pluginv1.WatchSyncFaultCode_WATCH_SYNC_FAULT_CODE_TEMPORARY, message)
}

func rateLimitedFault(delay time.Duration) *pluginv1.WatchSyncFault {
	fault := newFault(pluginv1.WatchSyncFaultCode_WATCH_SYNC_FAULT_CODE_RATE_LIMITED, "BetaSeries demande de ralentir / BetaSeries asked to slow down")
	fault.RetryAfter = durationpb.New(delay)
	return fault
}

func checkCapability(id string) *pluginv1.WatchSyncFault {
	if id != capabilityID {
		return newFault(pluginv1.WatchSyncFaultCode_WATCH_SYNC_FAULT_CODE_INVALID_REQUEST, "Service inconnu / Unknown watch provider")
	}
	return nil
}
