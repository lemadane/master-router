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

func defaultNotFound(w http.ResponseWriter, req *http.Request) {
	writeGenericError(w, req, http.StatusNotFound, "Route not found")
}

func defaultMethodNotAllowed(w http.ResponseWriter, req *http.Request, methods []string) {
	if len(methods) > 0 {
		w.Header().Set("Allow", strings.Join(methods, ", "))
	}
	writeGenericError(w, req, http.StatusMethodNotAllowed, "Method not allowed")
}

func defaultErrorHandler(errorView string, logger *slog.Logger) ErrorHandler {
	return func(ctx *Context, err error) {
		status := http.StatusInternalServerError
		message := http.StatusText(status)
		fields := map[string]string(nil)

		var httpErr *HTTPError
		if errors.As(err, &httpErr) {
			status = httpErr.Status
			message = httpErr.Message
			fields = httpErr.Fields
		}

		if status >= 500 && logger != nil {
			logger.Error("HTTP handler failed",
				"error", err,
				"method", ctx.Request.Method,
				"path", ctx.Request.URL.Path,
				"status", status,
			)
		}

		if ctx.Mode == ResponseJSON ||
			(ctx.Mode == ResponseAuto && wantsJSON(ctx.Request, ctx.DefaultAutoMode)) {
			_ = ctx.JSON(status, errorEnvelope{Error: errorBody{
				Status: status, Message: message, Fields: fields,
			}})
			return
		}

		if errorView != "" && ctx.Renderer != nil {
			data := map[string]any{
				"Status":  status,
				"Message": message,
				"Fields":  fields,
			}
			if renderErr := ctx.View(status, errorView, data); renderErr == nil {
				return
			} else if logger != nil {
				logger.Error("failed to render error view", "error", renderErr)
			}
		}

		http.Error(ctx.Writer, message, status)
	}
}

func wantsJSON(req *http.Request, defaultMode ResponseMode) bool {
	if strings.EqualFold(req.Header.Get("HX-Request"), "true") {
		return false
	}
	accept := strings.TrimSpace(req.Header.Get("Accept"))
	if accept == "" || accept == "*/*" {
		return defaultMode == ResponseJSON
	}
	selected := negotiate(accept, "application/json", "text/html")
	return selected == "application/json"
}

func writeGenericError(w http.ResponseWriter, req *http.Request, status int, message string) {
	if wantsJSON(req, ResponseHTML) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(errorEnvelope{Error: errorBody{
			Status: status, Message: message,
		}})
		return
	}
	http.Error(w, message, status)
}
