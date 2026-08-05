package router

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
)

type errorEnvelope struct {
	Error errorBody `json:"error"`
}

type errorBody struct {
	Status  int               `json:"status"`
	Message string            `json:"message"`
	Fields  map[string]string `json:"fields,omitempty"`
}

func defaultNotFoundHandler(writer http.ResponseWriter, request *http.Request) {
	writeGenericErrorResponse(writer, request, http.StatusNotFound, "Route not found")
}

func defaultMethodNotAllowedHandler(writer http.ResponseWriter, request *http.Request, allowedMethods []string) {
	if len(allowedMethods) > 0 {
		writer.Header().Set("Allow", strings.Join(allowedMethods, ", "))
	}
	writeGenericErrorResponse(writer, request, http.StatusMethodNotAllowed, "Method not allowed")
}

func defaultErrorHandler(errorViewTemplate string, logger *slog.Logger) ErrorHandler {
	return func(context *Context, handlerError error) {
		statusCode := http.StatusInternalServerError
		errorMessage := http.StatusText(statusCode)
		errorFields := map[string]string(nil)

		var httpError *HTTPError
		if errors.As(handlerError, &httpError) {
			statusCode = httpError.Status
			errorMessage = httpError.Message
			errorFields = httpError.Fields
		}

		if statusCode >= 500 && logger != nil {
			logger.Error("HTTP handler failed",
				"error", handlerError,
				"method", context.Request.Method,
				"path", context.Request.URL.Path,
				"status", statusCode,
			)
		}

		if context.Mode == ResponseJSON ||
			(context.Mode == ResponseAuto && wantsJSONResponse(context.Request, context.DefaultAutoMode)) {
			_ = context.JSON(statusCode, errorEnvelope{Error: errorBody{
				Status: statusCode, Message: errorMessage, Fields: errorFields,
			}})
			return
		}

		if errorViewTemplate != "" && context.Renderer != nil {
			errorData := map[string]any{
				"Status":  statusCode,
				"Message": errorMessage,
				"Fields":  errorFields,
			}
			if renderError := context.View(statusCode, errorViewTemplate, errorData); renderError == nil {
				return
			} else if logger != nil {
				logger.Error("failed to render error view", "error", renderError)
			}
		}

		http.Error(context.Writer, errorMessage, statusCode)
	}
}

func wantsJSONResponse(request *http.Request, defaultResponseMode ResponseMode) bool {
	if strings.EqualFold(request.Header.Get("HX-Request"), "true") {
		return false
	}
	acceptHeader := strings.TrimSpace(request.Header.Get("Accept"))
	if acceptHeader == "" || acceptHeader == "*/*" {
		return defaultResponseMode == ResponseJSON
	}
	selectedMediaType := negotiateMediaType(acceptHeader, "application/json", "text/html")
	return selectedMediaType == "application/json"
}

func writeGenericErrorResponse(writer http.ResponseWriter, request *http.Request, statusCode int, errorMessage string) {
	if wantsJSONResponse(request, ResponseHTML) {
		writer.Header().Set("Content-Type", "application/json; charset=utf-8")
		writer.WriteHeader(statusCode)
		_ = json.NewEncoder(writer).Encode(errorEnvelope{Error: errorBody{
			Status: statusCode, Message: errorMessage,
		}})
		return
	}
	http.Error(writer, errorMessage, statusCode)
}
