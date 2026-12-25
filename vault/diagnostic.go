package vault

import "errors"

// DiagnosticCode is a fixed, non-sensitive classification. Never pass through
// a remote string, filename, MIME value, message ID, peer ID or RPC argument.
type DiagnosticCode string

func validDiagnostic(code DiagnosticCode) bool {
	switch code {
	case "scope_unavailable", "scope_mismatch", "scope_changed", "peer_resolve_failed", "peer_type_unsupported", "rpc_peer_invalid", "rpc_access_denied", "rpc_message_invalid", "rpc_auth_unavailable", "rpc_rate_limited", "rpc_timeout", "rpc_cancelled", "rpc_channel_read_failed", "rpc_message_read_failed", "rpc_response_type", "message_missing", "message_empty", "message_wrong_type", "message_ambiguous", "message_id_mismatch", "peer_mismatch", "marker_mismatch", "media_not_document", "document_missing", "document_id_invalid", "document_id_mismatch", "size_mismatch", "mime_normalized", "mime_mismatch", "filename_missing", "filename_normalized", "filename_mismatch", "recovery_author_mismatch", "recovery_date_mismatch", "recovery_filename_ambiguous", "recovery_filename_changed", "download_failed", "hash_mismatch", "downloaded_size_mismatch", "invalid_reference", "reconcile_lookup_failed":
		return true
	default:
		return false
	}
}

type verificationDiagnostic struct {
	cause error
	code  DiagnosticCode
}

func (e verificationDiagnostic) Error() string { return e.cause.Error() }
func (e verificationDiagnostic) Unwrap() error { return e.cause }

// WithDiagnostic may only wrap existing generic sentinels. The ordinary API
// continues to expose only those sentinels; exact owner reconciliation can
// explicitly project a fixed code.
func WithDiagnostic(cause error, code DiagnosticCode) error {
	if cause != ErrStorage && cause != ErrIntegrity && cause != ErrReconcile {
		return ErrReconcile
	}
	if !validDiagnostic(code) {
		return cause
	}
	return verificationDiagnostic{cause: cause, code: code}
}
func DiagnosticFrom(err error) DiagnosticCode {
	var d verificationDiagnostic
	if errors.As(err, &d) && validDiagnostic(d.code) {
		return d.code
	}
	return ""
}
func reconcileDiagnostic(known bool, err error, fallback DiagnosticCode) error {
	if !known {
		return ErrReconcile
	}
	code := DiagnosticFrom(err)
	if code == "" {
		code = fallback
	}
	return WithDiagnostic(ErrReconcile, code)
}
