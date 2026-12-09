package orchestrator

import "fmt"

// Error is an API-facing Orchestrator error.
type Error struct {
	HTTPStatus int
	Code       string
	Message    string
	Details    []ErrorDetail
}

// ErrorDetail is one field issue.
type ErrorDetail struct {
	Field string `json:"field"`
	Issue string `json:"issue"`
}

func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	return e.Message
}

func errValidation(message string, details ...ErrorDetail) *Error {
	return &Error{HTTPStatus: 400, Code: "validation_failed", Message: message, Details: details}
}

func errNotFound(message string) *Error {
	return &Error{HTTPStatus: 404, Code: "not_found", Message: message}
}

func errConflict(message string, details ...ErrorDetail) *Error {
	return &Error{HTTPStatus: 409, Code: "conflict", Message: message, Details: details}
}

func errUnauthorized() *Error {
	return &Error{HTTPStatus: 401, Code: "unauthorized", Message: "tenant identity is required"}
}

func errUnauthorizedToken() *Error {
	return &Error{HTTPStatus: 401, Code: "unauthorized", Message: "operator token is required"}
}

func errForbidden(message string) *Error {
	return &Error{HTTPStatus: 403, Code: "forbidden", Message: message}
}

func wrapStore(err error) error {
	if err == nil {
		return nil
	}
	if err.Error() == "not found" {
		return errNotFound("resource not found")
	}
	return fmt.Errorf("orchestrator store: %w", err)
}
