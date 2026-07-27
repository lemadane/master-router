package router

import (
	"errors"
	"fmt"
	"net/http"
)

// HTTPError carries a safe client-facing message and an optional internal cause.
type HTTPError struct {
	Status  int
	Message string
	Cause   error
	Fields  map[string]string
}

func (e *HTTPError) Error() string {
	if e.Cause != nil {
		return fmt.Sprintf("%s: %v", e.Message, e.Cause)
	}
	return e.Message
}

func (e *HTTPError) Unwrap() error { return e.Cause }

func NewHTTPError(status int, message string, cause error) *HTTPError {
	if status < 400 || status > 599 {
		status = http.StatusInternalServerError
	}
	if message == "" {
		message = http.StatusText(status)
	}
	return &HTTPError{Status: status, Message: message, Cause: cause}
}

func ValidationHTTPError(err error) *HTTPError {
	fields := map[string]string{}
	var validationErrors ValidationErrors
	if errors.As(err, &validationErrors) {
		for _, item := range validationErrors {
			fields[item.Field] = item.Message
		}
	}
	return &HTTPError{
		Status:  http.StatusUnprocessableEntity,
		Message: "Validation failed",
		Cause:   err,
		Fields:  fields,
	}
}

func statusFromError(err error) int {
	var httpErr *HTTPError
	if errors.As(err, &httpErr) {
		return httpErr.Status
	}
	return http.StatusInternalServerError
}
