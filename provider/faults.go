package provider

import (
	"errors"
	"fmt"
	"time"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	"google.golang.org/protobuf/types/known/durationpb"
)

// Texts shared by the faults and the failures of public ratings.
const (
	slowDownText    = "BetaSeries demande de ralentir"
	unreachableText = "BetaSeries est injoignable"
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

func reconnectFault(message string) *pluginv1.WatchSyncFault {
	return newFault(pluginv1.WatchSyncFaultCode_WATCH_SYNC_FAULT_CODE_INVALID_CREDENTIAL, message)
}

func rateLimitedFault(delay time.Duration) *pluginv1.WatchSyncFault {
	fault := newFault(pluginv1.WatchSyncFaultCode_WATCH_SYNC_FAULT_CODE_RATE_LIMITED, slowDownText)
	fault.RetryAfter = durationpb.New(delay)
	return fault
}

// faultOf explains a failed BetaSeries call. Everything but a refused login or a
// rate limit is temporary: the codes BetaSeries uses are not all documented.
func faultOf(err error) *pluginv1.WatchSyncFault {
	failure := asFailure(err)
	switch failure.kind {
	case failureUnauthorized:
		return reconnectFault("BetaSeries refuse cette connexion : déconnectez puis reconnectez")
	case failureRateLimited:
		return rateLimitedFault(failure.retryAfter)
	case failureUnavailable:
		return temporaryFault(unreachableText)
	default:
		return temporaryFault(fmt.Sprintf("BetaSeries n'a pas pu traiter cet élément (code %d)", failure.code))
	}
}

// asFailure returns the zero failure, which is temporary, for other errors.
func asFailure(err error) apiFailure {
	var failure *apiFailure
	if errors.As(err, &failure) {
		return *failure
	}
	return apiFailure{}
}

func checkCapability(id string) *pluginv1.WatchSyncFault {
	if id != capabilityID {
		return newFault(pluginv1.WatchSyncFaultCode_WATCH_SYNC_FAULT_CODE_INVALID_REQUEST, "Service inconnu")
	}
	return nil
}
