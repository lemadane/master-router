package router

import (
	"io"
	"log/slog"
	"net/http"
	"time"
)

// Renderer lets the router render MVC responses without depending on a
// particular template engine. PTEGo can implement this interface directly.
type Renderer interface {
	Render(writer io.Writer, templateName string, data any) error
}

// HandlerFunc is the application handler signature.
type HandlerFunc func(*Context) error

// Middleware is compatible with the standard net/http middleware shape.
type Middleware func(http.Handler) http.Handler

// ResponseMode controls how Context.Respond serializes a value.
type ResponseMode uint8

const (
	ResponseAuto ResponseMode = iota
	ResponseJSON
	ResponseHTML
)

// TrailingSlashPolicy controls canonical URL handling.
type TrailingSlashPolicy uint8

const (
	// SlashDefault applies the router default policy.
	SlashDefault TrailingSlashPolicy = iota
	// SlashStrict preserves registered paths exactly.
	SlashStrict
	// SlashRemove canonicalizes non-root routes without a trailing slash.
	SlashRemove
	// SlashAppend canonicalizes non-root routes with a trailing slash.
	SlashAppend
)

// Validator is intentionally small so applications can replace the built-in
// tag validator while keeping the router free of third-party dependencies.
type Validator interface {
	Validate(targetValue any) error
}

// ErrorHandler converts application errors into HTTP responses.
type ErrorHandler func(*Context, error)

// MethodNotAllowedHandler handles requests whose path exists but method does not.
type MethodNotAllowedHandler func(responseWriter http.ResponseWriter, request *http.Request, allowedMethods []string)

// NotFoundHandler handles unmatched routes.
type NotFoundHandler func(responseWriter http.ResponseWriter, request *http.Request)

// Config controls router behavior.
type Config struct {
	Renderer  Renderer
	Validator Validator
	Logger    *slog.Logger

	ErrorView           string
	DefaultAutoMode     ResponseMode
	MaxBodyBytes        int64
	MaxMultipartMemory  int64
	TrailingSlashPolicy TrailingSlashPolicy
	RedirectStatus      int

	ReadTimeout       time.Duration
	ReadHeaderTimeout time.Duration
	WriteTimeout      time.Duration
	IdleTimeout       time.Duration
	ShutdownTimeout   time.Duration
	MaxHeaderBytes    int

	NotFound         NotFoundHandler
	MethodNotAllowed MethodNotAllowedHandler
	ErrorHandler     ErrorHandler
}

func DefaultConfig() Config {
	return Config{
		Validator:           NewTagValidator(),
		Logger:              slog.Default(),
		DefaultAutoMode:     ResponseHTML,
		MaxBodyBytes:        1 << 20, // 1 MiB
		MaxMultipartMemory:  8 << 20, // 8 MiB
		TrailingSlashPolicy: SlashRemove,
		RedirectStatus:      http.StatusPermanentRedirect,
		ReadTimeout:         15 * time.Second,
		ReadHeaderTimeout:   5 * time.Second,
		WriteTimeout:        30 * time.Second,
		IdleTimeout:         60 * time.Second,
		ShutdownTimeout:     10 * time.Second,
		MaxHeaderBytes:      1 << 20,
	}
}
