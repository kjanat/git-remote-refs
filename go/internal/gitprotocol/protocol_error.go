package gitprotocol

import "fmt"

type ErrorCode string

const (
	ErrorCodeInvalidURL              ErrorCode = "invalid-url"
	ErrorCodeInvalidRefName          ErrorCode = "invalid-ref-name"
	ErrorCodeInvalidPrefix           ErrorCode = "invalid-prefix"
	ErrorCodeInvalidObjectID         ErrorCode = "invalid-object-id"
	ErrorCodeAuthRequired            ErrorCode = "auth-required"
	ErrorCodeNotFound                ErrorCode = "not-found"
	ErrorCodeHTTP                    ErrorCode = "http"
	ErrorCodeNotSmartHTTP            ErrorCode = "not-smart-http"
	ErrorCodeProtocol                ErrorCode = "protocol"
	ErrorCodeRemote                  ErrorCode = "remote"
	ErrorCodeUnsupportedObjectFormat ErrorCode = "unsupported-object-format"
	ErrorCodeUnsupportedFeature      ErrorCode = "unsupported-feature"
	ErrorCodeChecksumMismatch        ErrorCode = "checksum-mismatch"
	ErrorCodeLimitExceeded           ErrorCode = "limit-exceeded"
	ErrorCodeMissingObject           ErrorCode = "missing-object"
)

type Error struct {
	Code   ErrorCode
	Status uint16
	Detail string
}

func (e *Error) Error() string {
	switch {
	case e.Detail != "":
		return fmt.Sprintf("git protocol: %s: %s", e.Code, e.Detail)
	case e.Status != 0:
		return fmt.Sprintf("git protocol: %s (HTTP %d)", e.Code, e.Status)
	default:
		return fmt.Sprintf("git protocol: %s", e.Code)
	}
}

func errorWithCode(code ErrorCode) *Error { return &Error{Code: code} }

func protocolViolation(detail string) *Error {
	return &Error{Code: ErrorCodeProtocol, Detail: detail}
}

func limitExceeded(limit string) *Error {
	return &Error{Code: ErrorCodeLimitExceeded, Detail: limit}
}

func unsupportedFeature(feature string) *Error {
	return &Error{Code: ErrorCodeUnsupportedFeature, Detail: feature}
}

func remoteFailure(message []byte) *Error {
	return &Error{Code: ErrorCodeRemote, Detail: DecodeUTF8Lossily(trimPacketNewline(message))}
}

func httpStatusFailure(status uint16) *Error {
	switch status {
	case 401, 403:
		return &Error{Code: ErrorCodeAuthRequired, Status: status}
	case 404:
		return &Error{Code: ErrorCodeNotFound, Status: 404}
	default:
		return &Error{Code: ErrorCodeHTTP, Status: status}
	}
}

func missingObject(id ObjectID) *Error {
	return &Error{Code: ErrorCodeMissingObject, Detail: id.String()}
}
