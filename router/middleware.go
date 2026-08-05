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

	return func(nextHandler http.Handler) http.Handler {
		return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			requestID := strings.TrimSpace(request.Header.Get(headerName))
			if requestID == "" || len(requestID) > 128 {
				requestID = generateRequestID()
			}
			writer.Header().Set(headerName, requestID)
			ctx := context.WithValue(request.Context(), requestIDKey, requestID)
			nextHandler.ServeHTTP(writer, request.WithContext(ctx))
		})
	}
}

func RequestIDFromContext(requestContext context.Context) string {
	contextValue, _ := requestContext.Value(requestIDKey).(string)
	return contextValue
}

func generateRequestID() string {
	idBuffer := make([]byte, 16)
	if _, readError := rand.Read(idBuffer); readError != nil {
		return time.Now().UTC().Format("20060102T150405.000000000")
	}
	return hex.EncodeToString(idBuffer)
}

func AccessLog(logger *slog.Logger) Middleware {
	if logger == nil {
		logger = slog.Default()
	}

	return func(nextHandler http.Handler) http.Handler {
		return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			startTime := time.Now()
			trackedWriter, isTrackedWriter := writer.(*responseWriter)
			if !isTrackedWriter {
				trackedWriter = wrapResponseWriter(writer)
				writer = trackedWriter
			}

			nextHandler.ServeHTTP(writer, request)

			logger.Info("HTTP request",
				"request_id", RequestIDFromContext(request.Context()),
				"method", request.Method,
				"path", request.URL.Path,
				"status", trackedWriter.status,
				"bytes", trackedWriter.bytes,
				"duration", time.Since(startTime),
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

func SecurityHeaders(securityConfig SecurityHeadersConfig) Middleware {
	defaultSecurityConfig := DefaultSecurityHeaders()
	if securityConfig.ReferrerPolicy == "" {
		securityConfig.ReferrerPolicy = defaultSecurityConfig.ReferrerPolicy
	}
	if securityConfig.PermissionsPolicy == "" {
		securityConfig.PermissionsPolicy = defaultSecurityConfig.PermissionsPolicy
	}
	if securityConfig.FrameOptions == "" {
		securityConfig.FrameOptions = defaultSecurityConfig.FrameOptions
	}
	if securityConfig.HSTSMaxAge == 0 {
		securityConfig.HSTSMaxAge = defaultSecurityConfig.HSTSMaxAge
	}

	return func(nextHandler http.Handler) http.Handler {
		return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			responseHeader := writer.Header()
			responseHeader.Set("X-Content-Type-Options", "nosniff")
			responseHeader.Set("X-Frame-Options", securityConfig.FrameOptions)
			responseHeader.Set("Referrer-Policy", securityConfig.ReferrerPolicy)
			responseHeader.Set("Permissions-Policy", securityConfig.PermissionsPolicy)
			if securityConfig.ContentSecurityPolicy != "" {
				responseHeader.Set("Content-Security-Policy", securityConfig.ContentSecurityPolicy)
			}

			if securityConfig.ForceHSTS || request.TLS != nil {
				hstsMaxAgeSeconds := int64(securityConfig.HSTSMaxAge / time.Second)
				hstsHeaderValue := "max-age=" + formatInteger(hstsMaxAgeSeconds)
				if securityConfig.HSTSIncludeSubDomains {
					hstsHeaderValue += "; includeSubDomains"
				}
				if securityConfig.HSTSPreload {
					hstsHeaderValue += "; preload"
				}
				responseHeader.Set("Strict-Transport-Security", hstsHeaderValue)
			}

			nextHandler.ServeHTTP(writer, request)
		})
	}
}

// Recovery is useful when this middleware is used outside Router. Router itself
// already has a top-level recovery boundary.
func Recovery(logger *slog.Logger) Middleware {
	if logger == nil {
		logger = slog.Default()
	}
	return func(nextHandler http.Handler) http.Handler {
		return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			trackedWriter, isTrackedWriter := writer.(*responseWriter)
			if !isTrackedWriter {
				trackedWriter = wrapResponseWriter(writer)
				writer = trackedWriter
			}
			defer func() {
				if recoveredPanic := recover(); recoveredPanic != nil {
					logger.Error("recovered HTTP panic",
						"panic", recoveredPanic,
						"method", request.Method,
						"path", request.URL.Path,
						"stack", string(debug.Stack()),
					)
					if !trackedWriter.committed {
						writeGenericErrorResponse(writer, request, http.StatusInternalServerError, "Internal Server Error")
					}
				}
			}()
			nextHandler.ServeHTTP(writer, request)
		})
	}
}

func formatInteger(integerValue int64) string {
	if integerValue == 0 {
		return "0"
	}
	var digitsBuffer [20]byte
	bufferIndex := len(digitsBuffer)
	for integerValue > 0 {
		bufferIndex--
		digitsBuffer[bufferIndex] = byte('0' + integerValue%10)
		integerValue /= 10
	}
	return string(digitsBuffer[bufferIndex:])
}
