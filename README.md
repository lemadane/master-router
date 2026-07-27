# MasterRouter is a Pure Go Hybrid Router

A small `net/http`-compatible router for applications that serve:

- REST APIs returning JSON
- MVC pages rendered by PTEGo or another renderer
- HTMX fragments
- content-negotiated endpoints that can return either JSON or HTML

The core has no third-party dependencies and requires Go 1.22 or newer.

## Covered production concerns

| Concern | Implementation |
|---|---|
| Route groups | Nested `Group` values with prefixes and middleware |
| Middleware behavior | Global, group, and route middleware with deterministic order |
| Error handling | `HTTPError`, field errors, custom handlers, optional MVC error view |
| Request binding | JSON, URL-encoded forms, multipart forms, and query parameters |
| Request limits | `http.MaxBytesReader`, multipart memory limit, automatic temp-file cleanup |
| Validation | Built-in tag validator and replaceable `Validator` interface |
| Content negotiation | `Accept` parsing with quality values and HTML/JSON selection |
| File serving | `fs.FS`, cache headers, index files, directory listing disabled by default |
| Security headers | No-sniff, frame protection, referrer policy, permissions policy, optional CSP/HSTS |
| Panic recovery | Top-level panic boundary with stack logging and safe 500 responses |
| Method not allowed | Custom 405 response with an accurate `Allow` header |
| Not found | Customizable 404 handler |
| Trailing slashes | Strict, remove, or append policies with 308 redirects |
| Graceful shutdown | SIGINT/SIGTERM handling and bounded `http.Server.Shutdown` |
| Server hardening | Header/body limits plus read, header, write, and idle timeouts |
| Testing | `httptest` coverage and successful race-detector run |

## Quick start

```go
package main

import (
    "net/http"

    "github.com/lemadane/master-router/router"
)

type User struct {
    ID   string `json:"id"`
    Name string `json:"name"`
}

func main() {
    config := router.DefaultConfig()
    config.Renderer = myPTEGoRenderer
    config.ErrorView = "errors/http"

    app := router.New(config)
    app.Use(
        router.RequestID("X-Request-ID"),
        router.AccessLog(config.Logger),
        router.SecurityHeaders(router.DefaultSecurityHeaders()),
    )

    api := app.Group("/api/v1")
    api.API(http.MethodGet, "/users/{id}", showUser)

    app.MVC(http.MethodGet, "/users/{id}", showUser)
    app.Auto(http.MethodGet, "/smart/users/{id}", showUser)

    if err := app.Run(":3000"); err != nil {
        panic(err)
    }
}

func showUser(ctx *router.Context) error {
    user := User{ID: ctx.Param("id"), Name: "Lemuel"}

    templateName := "users/show"
    if ctx.IsHTMX() {
        templateName = "users/card"
    }

    return ctx.Respond(http.StatusOK, templateName, user)
}
```

The controller above can be registered as API, MVC, or Auto without duplicating the lookup and business logic.

## PTEGo integration

PTEGo should implement this interface:

```go
type Renderer interface {
    Render(
        writer io.Writer,
        templateName string,
        data any,
    ) error
}
```

If the current PTEGo engine returns a string, use an adapter:

```go
type PTEGoEngine interface {
    RenderString(templateName string, data any) (string, error)
}

type PTEGoAdapter struct {
    Engine PTEGoEngine
}

func (adapter PTEGoAdapter) Render(
    writer io.Writer,
    templateName string,
    data any,
) error {
    output, err := adapter.Engine.RenderString(templateName, data)
    if err != nil {
        return err
    }

    _, err = io.WriteString(writer, output)
    return err
}
```

Then configure the router:

```go
config := router.DefaultConfig()
config.Renderer = PTEGoAdapter{Engine: pteEngine}
app := router.New(config)
```

## Response modes

### REST API

```go
app.API(http.MethodGet, "/api/users/{id}", showUser)
```

`ctx.Respond(...)` returns JSON.

### MVC/PTEGo

```go
app.MVC(http.MethodGet, "/users/{id}", showUser)
```

`ctx.Respond(...)` renders the template.

### Automatic negotiation

```go
app.Auto(http.MethodGet, "/smart/users/{id}", showUser)
```

- `Accept: application/json` returns JSON.
- `Accept: text/html` returns HTML.
- `HX-Request: true` selects HTML.
- A missing or wildcard `Accept` header uses `Config.DefaultAutoMode`.
- An unsupported `Accept` header returns 406.

Separate `/api/...` and MVC URLs are still recommended for public APIs because they are explicit and easy to document. Auto mode is useful for internal or deliberately dual-purpose endpoints.

## Binding and validation

```go
type CreateUserRequest struct {
    Name string `json:"name" form:"name" validate:"required,min=3,max=80"`
    Email string `json:"email" form:"email" validate:"required,email"`
    Role string `json:"role" form:"role" validate:"required,oneof=admin staff customer"`
}

func createUser(ctx *router.Context) error {
    var request CreateUserRequest
    if err := ctx.Bind(&request); err != nil {
        return err
    }

    return ctx.Respond(
        http.StatusCreated,
        "users/show",
        request,
    )
}
```

Supported validation rules:

- `required`
- `omitempty`
- `min=N`
- `max=N`
- `len=N`
- `email`
- `uuid`
- `oneof=a b c`

### Path Parameter Binding

You can also bind path parameters directly into a struct using `BindParams` with the `param` tag:

```go
type UserParams struct {
    ID   int64  `param:"id" validate:"required,min=1"`
    Role string `param:"role" validate:"required,oneof=admin staff"`
}

func showUserRole(ctx *router.Context) error {
    var params UserParams
    if err := ctx.BindParams(&params); err != nil {
        return err
    }
    return ctx.JSON(http.StatusOK, params)
}
```

Recursive validation is fully supported inside nested structs, slices, arrays, and maps (e.g. validating validation rules inside list elements like `items[i].name`).

A different validator can be integrated by implementing:

```go
type Validator interface {
    Validate(value any) error
}
```

## Route and middleware groups

```go
admin := app.Group(
    "/admin",
    authenticate,
    requireAdmin,
)

settings := admin.Group("/settings", auditChanges)

settings.MVC(
    http.MethodGet,
    "/profile",
    showProfile,
    requirePermission("profile.read"),
)
```

Execution order is:

```text
global middleware
  -> parent group middleware
    -> nested group middleware
      -> route middleware
        -> handler
```

## Typed errors

```go
return router.NewHTTPError(
    http.StatusNotFound,
    "User not found",
    repositoryError,
)
```

API routes receive a JSON error envelope. MVC routes render `Config.ErrorView` when configured, or fall back to a safe plain-text response. Internal error causes are logged but are not exposed to the client.

## Static files

```go
app.Static(
    "/assets",
    os.DirFS("public"),
    router.StaticOptions{
        CacheControl: "public, max-age=3600",
        IndexFile: "index.html",
    },
)
```

Directory listing is disabled unless `AllowDirectoryListing` is explicitly set to `true`.

## Security headers

```go
security := router.DefaultSecurityHeaders()
security.ContentSecurityPolicy =
    "default-src 'self'; " +
    "script-src 'self'; " +
    "style-src 'self'"

app.Use(router.SecurityHeaders(security))
```

The default does not set a Content Security Policy because the correct policy depends on how PTEGo, HTMX, AlpineJS, and assets are loaded. Configure it deliberately rather than using an unsafe or application-breaking universal value.

HSTS is emitted only for TLS requests unless `ForceHSTS` is enabled. Authentication, authorization, sessions, and CSRF protection remain separate application security concerns rather than router responsibilities.

## HTMX Integration

To support interactive web applications, the router includes first-class HTMX capabilities:

### Automatic Cache Vary
Calling `ctx.IsHTMX()` or `ctx.IsBoostedHTMX()` automatically injects the `Vary: HX-Request` or `Vary: HX-Boosted` response headers to ensure caches partition HTML fragments from full page renders.

### HTMX Response Headers
You can trigger frontend behavior directly from your Go handler using dedicated helper methods:

```go
func myHandler(ctx *router.Context) error {
    // Trigger client-side events
    ctx.HXTrigger("refreshData")
    
    // Trigger events with data
    ctx.HXTriggerJSON(map[string]string{"showMessage": "Save successful"})

    // Instruct browser to do a full page refresh
    ctx.HXRefresh()

    // Redirect client-side
    ctx.HXLocation("/dashboard")

    // Push/replace client-side URLs
    ctx.HXPushURL("/new-path")

    // Specify how the swap occurs
    ctx.HXReswap("outerHTML")

    return ctx.NoContent(http.StatusNoContent)
}
```

## Trailing-slash policy

```go
config.TrailingSlashPolicy = router.SlashRemove
```

Available policies:

- `SlashStrict`
- `SlashRemove`
- `SlashAppend`

Redirects preserve query strings and use HTTP 308 by default so the HTTP method and body are preserved.

## Graceful server shutdown

```go
if err := app.Run(":3000"); err != nil {
    log.Fatal(err)
}
```

`Run` listens for SIGINT and SIGTERM. For application-controlled shutdown, use `Serve`:

```go
server := app.NewServer(":3000")
err := app.Serve(applicationContext, server)
```

## Tests

```bash
go test ./...
go test -race ./...
```

The included tests cover API/MVC/Auto responses, middleware order, validation, 405 handling, slash redirects, security headers, panic recovery, and static files.
