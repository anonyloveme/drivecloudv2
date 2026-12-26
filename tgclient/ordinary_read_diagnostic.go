package tgclient

import (
	"context"
	"errors"
	"github.com/gotd/td/tgerr"
	"io"
	"strings"
)

// Internal bounded diagnostic only: response bodies and logs must never expose
// raw Telegram errors, peer IDs, message references, filenames, or credentials.
type ordinaryReadError struct {
	stage, reason string
	cause         error
}

func (e *ordinaryReadError) Error() string { return MediaReadDiagnostic(e) }
func (e *ordinaryReadError) Unwrap() error { return e.cause }

func ordinaryFailure(stage, reason string, cause error) error {
	return &ordinaryReadError{stage: stage, reason: reason, cause: cause}
}

func validReadStage(s string) bool {
	switch s {
	case "readiness", "scope", "row", "peer", "message_rpc", "message", "document", "photo", "media", "fetch", "stream":
		return true
	}
	return false
}
func validReadReason(s string) bool {
	switch s {
	case "not_ready", "configuration_missing", "identity_invalid", "peer_mismatch", "changed", "client_unavailable",
		"invalid_reference", "parts_read_failed", "invalid_parts", "message_reference_missing",
		"absent", "empty", "service", "ambiguous", "no_media", "size_mismatch",
		"invalid", "unsupported", "missing_size", "unexpected_response", "incomplete",
		"unexpected_eof", "cdn_redirect", "rpc_timeout", "rpc_cancelled", "rpc_peer_invalid",
		"rpc_access_denied", "rpc_message_invalid", "rpc_auth_unavailable", "rpc_rate_limited",
		"rpc_file_reference", "rpc_file_migrate", "rpc_file_location", "rpc_range",
		"rpc_other", "unknown":
		return true
	}
	return false
}

// MediaReadDiagnostic returns only fixed enumerations. This function is safe
// to log, not intended to expose diagnostics to media clients.
func MediaReadDiagnostic(err error) string {
	var main *ordinaryMainError
	if errors.As(err, &main) && main != nil {
		return "main_fallback/" + classifyOrdinaryRead(main.cause)
	}
	return classifyOrdinaryRead(err)
}

func classifyOrdinaryRead(err error) string {
	var d *ordinaryReadError
	if errors.As(err, &d) && d != nil && validReadStage(d.stage) && validReadReason(d.reason) {
		return d.stage + "/" + d.reason
	}
	switch {
	case errors.Is(err, errOrdinaryScopeChanged):
		return "scope/changed"
	case errors.Is(err, context.DeadlineExceeded):
		return "stream/rpc_timeout"
	case errors.Is(err, context.Canceled):
		return "stream/rpc_cancelled"
	case errors.Is(err, io.ErrUnexpectedEOF):
		return "stream/unexpected_eof"
	}
	return "stream/unknown"
}

func ordinaryRPCFailure(stage string, err error) error {
	reason := "rpc_other"
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		reason = "rpc_timeout"
	case errors.Is(err, context.Canceled):
		reason = "rpc_cancelled"
	default:
		if rpc, ok := tgerr.As(err); ok {
			switch rpc.Type {
			case "CHANNEL_INVALID", "PEER_ID_INVALID":
				reason = "rpc_peer_invalid"
			case "CHANNEL_PRIVATE", "CHAT_ADMIN_REQUIRED", "USER_NOT_PARTICIPANT":
				reason = "rpc_access_denied"
			case "MESSAGE_ID_INVALID", "MSG_ID_INVALID":
				reason = "rpc_message_invalid"
			case "AUTH_KEY_UNREGISTERED", "SESSION_REVOKED", "USER_DEACTIVATED":
				reason = "rpc_auth_unavailable"
			case "FLOOD_WAIT", "FLOOD_PREMIUM_WAIT":
				reason = "rpc_rate_limited"
			case "FILE_REFERENCE_EXPIRED", "FILE_REFERENCE_INVALID", "FILE_REFERENCE_EMPTY", "FILEREF_UPGRADE_NEEDED":
				reason = "rpc_file_reference"
			case "FILE_MIGRATE":
				reason = "rpc_file_migrate"
			case "LOCATION_INVALID", "FILE_ID_INVALID":
				reason = "rpc_file_location"
			case "OFFSET_INVALID", "LIMIT_INVALID":
				reason = "rpc_range"
			case "TIMEOUT":
				reason = "rpc_timeout"
			}
		}
	}
	return ordinaryFailure(stage, reason, err)
}

// The diagnostic-only candidate retains the previous fallback decision exactly.
// Do not accidentally broaden permission retry because diagnostic labels changed.
func legacyOrdinaryReadFallback(err error) bool {
	var d *ordinaryReadError
	if errors.As(err, &d) && d != nil && d.cause != nil {
		err = d.cause
	}
	if err == nil {
		return false
	}
	raw := err.Error()
	return strings.Contains(raw, "not found") || strings.Contains(raw, "no media")
}

// Keep the old media contract: untyped reader errors may contain private
// storage details, so never return their original Error() to a caller.
func boundedOrdinaryReadError(err error) error {
	var main *ordinaryMainError
	if errors.As(err, &main) && main != nil {
		return main
	}
	var d *ordinaryReadError
	if errors.As(err, &d) && d != nil && validReadStage(d.stage) && validReadReason(d.reason) {
		return d
	}
	stage, reason, ok := strings.Cut(classifyOrdinaryRead(err), "/")
	if !ok || !validReadStage(stage) || !validReadReason(reason) {
		stage, reason = "stream", "unknown"
	}
	return ordinaryFailure(stage, reason, err)
}
