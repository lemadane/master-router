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

func (httpError *HTTPError) Error() string {
	if httpError.Cause != nil {
		return fmt.Sprintf("%s: %v", httpError.Message, httpError.Cause)
	}
	return httpError.Message
}

func (httpError *HTTPError) Unwrap() error { return httpError.Cause }

func NewHTTPError(statusCode int, errorMessage string, causeError error) *HTTPError {
	if statusCode < 400 || statusCode > 599 {
		statusCode = http.StatusInternalServerError
	}
	if errorMessage == "" {
		errorMessage = http.StatusText(statusCode)
	}
	return &HTTPError{Status: statusCode, Message: errorMessage, Cause: causeError}
}

func ValidationHTTPError(validationError error) *HTTPError {
	fieldErrors := map[string]string{}
	var validationErrorsList ValidationErrors
	if errors.As(validationError, &validationErrorsList) {
		for _, validationErrorItem := range validationErrorsList {
			fieldErrors[validationErrorItem.Field] = validationErrorItem.Message
		}
	}
	return &HTTPError{
		Status:  http.StatusUnprocessableEntity,
		Message: "Validation failed",
		Cause:   validationError,
		Fields:  fieldErrors,
	}
}

func statusFromError(targetError error) int {
	var httpError *HTTPError
	if errors.As(targetError, &httpError) {
		return httpError.Status
	}
	return http.StatusInternalServerError
}
