package router

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net/http"
	"runtime/debug"
	"strings"
	"time"
)

type contextKey string

const requestIDKey contextKey = "purego-router-request-id"

func RequestID(headerName string) Middleware {
	if headerName == "" {
		headerName = "X-Request-ID"
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			id := strings.TrimSpace(req.Header.Get(headerName))
			if id == "" || len(id) > 128 {
				id = newRequestID()
			}
			w.Header().Set(headerName, id)
			ctx := context.WithValue(req.Context(), requestIDKey, id)
			next.ServeHTTP(w, req.WithContext(ctx))
		})
	}
}

func RequestIDFrom(ctx context.Context) string {
	value, _ := ctx.Value(requestIDKey).(string)
	return value
}

func newRequestID() string {
	buffer := make([]byte, 16)
	if _, err := rand.Read(buffer); err != nil {
		return time.Now().UTC().Format("20060102T150405.000000000")
	}
	return hex.EncodeToString(buffer)
}

func AccessLog(logger *slog.Logger) Middleware {
	if logger == nil {
		logger = slog.Default()
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			started := time.Now()
			tracked, ok := w.(*responseWriter)
			if !ok {
				tracked = wrapResponseWriter(w)
				w = tracked
			}

			next.ServeHTTP(w, req)

			logger.Info("HTTP request",
				"request_id", RequestIDFrom(req.Context()),
				"method", req.Method,
				"path", req.URL.Path,
				"status", tracked.status,
				"bytes", tracked.bytes,
				"duration", time.Since(started),
			)
		})
	}
}

type SecurityHeadersConfig struct {
	ContentSecurityPolicy string
	ReferrerPolicy        string
	PermissionsPolicy     string
	FrameOptions          string
	HSTSMaxAge            time.Duration
	HSTSIncludeSubDomains bool
	HSTSPreload           bool
	ForceHSTS             bool
}

func DefaultSecurityHeaders() SecurityHeadersConfig {
	return SecurityHeadersConfig{
		ReferrerPolicy:    "strict-origin-when-cross-origin",
		PermissionsPolicy: "camera=(), microphone=(), geolocation=()",
		FrameOptions:      "DENY",
		HSTSMaxAge:        180 * 24 * time.Hour,
	}
}

func SecurityHeaders(config SecurityHeadersConfig) Middleware {
	defaults := DefaultSecurityHeaders()
	if config.ReferrerPolicy == "" {
		config.ReferrerPolicy = defaults.ReferrerPolicy
	}
	if config.PermissionsPolicy == "" {
		config.PermissionsPolicy = defaults.PermissionsPolicy
	}
	if config.FrameOptions == "" {
		config.FrameOptions = defaults.FrameOptions
	}
	if config.HSTSMaxAge == 0 {
		config.HSTSMaxAge = defaults.HSTSMaxAge
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			header := w.Header()
			header.Set("X-Content-Type-Options", "nosniff")
			header.Set("X-Frame-Options", config.FrameOptions)
			header.Set("Referrer-Policy", config.ReferrerPolicy)
			header.Set("Permissions-Policy", config.PermissionsPolicy)
			if config.ContentSecurityPolicy != "" {
				header.Set("Content-Security-Policy", config.ContentSecurityPolicy)
			}

			if config.ForceHSTS || req.TLS != nil {
				seconds := int64(config.HSTSMaxAge / time.Second)
				value := "max-age=" + formatInt(seconds)
				if config.HSTSIncludeSubDomains {
					value += "; includeSubDomains"
				}
				if config.HSTSPreload {
					value += "; preload"
				}
				header.Set("Strict-Transport-Security", value)
			}

			next.ServeHTTP(w, req)
		})
	}
}

// Recovery is useful when this middleware is used outside Router. Router itself
// already has a top-level recovery boundary.
func Recovery(logger *slog.Logger) Middleware {
	if logger == nil {
		logger = slog.Default()
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			tracked, ok := w.(*responseWriter)
			if !ok {
				tracked = wrapResponseWriter(w)
				w = tracked
			}
			defer func() {
				if recovered := recover(); recovered != nil {
					logger.Error("recovered HTTP panic",
						"panic", recovered,
						"method", req.Method,
						"path", req.URL.Path,
						"stack", string(debug.Stack()),
					)
					if !tracked.committed {
						writeGenericError(w, req, http.StatusInternalServerError, "Internal Server Error")
					}
				}
			}()
			next.ServeHTTP(w, req)
		})
	}
}

func formatInt(value int64) string {
	if value == 0 {
		return "0"
	}
	var buffer [20]byte
	index := len(buffer)
	for value > 0 {
		index--
		buffer[index] = byte('0' + value%10)
		value /= 10
	}
	return string(buffer[index:])
}
