package router

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

type testRenderer struct{}

func (testRenderer) Render(w io.Writer, templateName string, data any) error {
	_, err := io.WriteString(w, templateName+":"+data.(map[string]string)["name"])
	return err
}

func newTestRouter() *Router {
	config := DefaultConfig()
	config.Renderer = testRenderer{}
	config.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	return New(config)
}

func TestAPIMVCAndAutoResponses(t *testing.T) {
	r := newTestRouter()
	handler := func(ctx *Context) error {
		return ctx.Respond(http.StatusOK, "users/show", map[string]string{"name": "Lemuel"})
	}

	r.API(http.MethodGet, "/api/users/{id}", handler)
	r.MVC(http.MethodGet, "/users/{id}", handler)
	r.Auto(http.MethodGet, "/smart/users/{id}", handler)

	api := performRequest(r, http.MethodGet, "/api/users/1", "application/json", "")
	if api.Code != http.StatusOK {
		t.Fatalf("API status = %d", api.Code)
	}
	var body map[string]string
	if err := json.Unmarshal(api.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["name"] != "Lemuel" {
		t.Fatalf("unexpected API body: %v", body)
	}

	mvc := performRequest(r, http.MethodGet, "/users/1", "text/html", "")
	if got := mvc.Body.String(); got != "users/show:Lemuel" {
		t.Fatalf("MVC body = %q", got)
	}

	auto := performRequest(r, http.MethodGet, "/smart/users/1", "application/json", "")
	if contentType := auto.Header().Get("Content-Type"); !strings.HasPrefix(contentType, "application/json") {
		t.Fatalf("Auto Content-Type = %q", contentType)
	}
}

func TestMethodNotAllowedIncludesAllow(t *testing.T) {
	r := newTestRouter()
	r.API(http.MethodGet, "/users/{id}", func(ctx *Context) error {
		return ctx.NoContent(http.StatusNoContent)
	})
	r.API(http.MethodPost, "/users/{id}", func(ctx *Context) error {
		return ctx.NoContent(http.StatusNoContent)
	})

	recorder := performRequest(r, http.MethodDelete, "/users/1", "application/json", "")
	if recorder.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d", recorder.Code)
	}
	allow := recorder.Header().Get("Allow")
	for _, expected := range []string{"GET", "HEAD", "POST"} {
		if !strings.Contains(allow, expected) {
			t.Fatalf("Allow header %q does not contain %s", allow, expected)
		}
	}
}

func TestTrailingSlashRedirect(t *testing.T) {
	r := newTestRouter()
	r.MVC(http.MethodGet, "/users", func(ctx *Context) error {
		return ctx.Text(http.StatusOK, "users")
	})

	recorder := performRequest(r, http.MethodGet, "/users/?page=2", "text/html", "")
	if recorder.Code != http.StatusPermanentRedirect {
		t.Fatalf("status = %d", recorder.Code)
	}
	if location := recorder.Header().Get("Location"); location != "/users?page=2" {
		t.Fatalf("Location = %q", location)
	}
}

func TestMiddlewareOrder(t *testing.T) {
	r := newTestRouter()
	var order []string
	named := func(name string) Middleware {
		return func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				order = append(order, name+"-before")
				next.ServeHTTP(w, req)
				order = append(order, name+"-after")
			})
		}
	}

	r.Use(named("global"))
	group := r.Group("/admin", named("group"))
	group.MVC(http.MethodGet, "/dashboard", func(ctx *Context) error {
		order = append(order, "handler")
		return ctx.NoContent(http.StatusNoContent)
	}, named("route"))

	recorder := performRequest(r, http.MethodGet, "/admin/dashboard", "text/html", "")
	if recorder.Code != http.StatusNoContent {
		t.Fatalf("status = %d", recorder.Code)
	}

	expected := "global-before,group-before,route-before,handler,route-after,group-after,global-after"
	if got := strings.Join(order, ","); got != expected {
		t.Fatalf("middleware order = %s", got)
	}
}

func TestJSONBindingAndValidation(t *testing.T) {
	type request struct {
		Name  string `json:"name" validate:"required,min=3,max=20"`
		Email string `json:"email" validate:"required,email"`
	}

	r := newTestRouter()
	r.API(http.MethodPost, "/users", func(ctx *Context) error {
		var input request
		if err := ctx.Bind(&input); err != nil {
			return err
		}
		return ctx.JSON(http.StatusCreated, input)
	})

	invalid := httptest.NewRequest(http.MethodPost, "/users", strings.NewReader(`{"name":"A","email":"bad"}`))
	invalid.Header.Set("Content-Type", "application/json")
	invalid.Header.Set("Accept", "application/json")
	invalidRecorder := httptest.NewRecorder()
	r.ServeHTTP(invalidRecorder, invalid)
	if invalidRecorder.Code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid status = %d, body=%s", invalidRecorder.Code, invalidRecorder.Body.String())
	}

	valid := httptest.NewRequest(http.MethodPost, "/users", strings.NewReader(`{"name":"Lemuel","email":"lemuel@example.com"}`))
	valid.Header.Set("Content-Type", "application/json")
	valid.Header.Set("Accept", "application/json")
	validRecorder := httptest.NewRecorder()
	r.ServeHTTP(validRecorder, valid)
	if validRecorder.Code != http.StatusCreated {
		t.Fatalf("valid status = %d, body=%s", validRecorder.Code, validRecorder.Body.String())
	}
}

func TestSecurityHeaders(t *testing.T) {
	r := newTestRouter()
	r.Use(SecurityHeaders(DefaultSecurityHeaders()))
	r.MVC(http.MethodGet, "/", func(ctx *Context) error {
		return ctx.NoContent(http.StatusNoContent)
	})

	recorder := performRequest(r, http.MethodGet, "/", "text/html", "")
	if recorder.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("missing nosniff header")
	}
	if recorder.Header().Get("X-Frame-Options") != "DENY" {
		t.Fatal("missing frame protection")
	}
}

func TestPanicRecovery(t *testing.T) {
	r := newTestRouter()
	r.API(http.MethodGet, "/panic", func(ctx *Context) error {
		panic("boom")
	})

	recorder := performRequest(r, http.MethodGet, "/panic", "application/json", "")
	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d", recorder.Code)
	}
}

func TestStaticFilesWithoutDirectoryListing(t *testing.T) {
	r := newTestRouter()
	files := fstest.MapFS{
		"app.css":         {Data: []byte("body{}")},
		"docs/readme":     {Data: []byte("hello")},
		"site/index.html": {Data: []byte("index")},
	}
	r.Static("/assets", files, StaticOptions{CacheControl: "public, max-age=60"})

	file := performRequest(r, http.MethodGet, "/assets/app.css", "text/css", "")
	if file.Code != http.StatusOK || file.Body.String() != "body{}" {
		t.Fatalf("file response = %d %q", file.Code, file.Body.String())
	}
	if file.Header().Get("Cache-Control") != "public, max-age=60" {
		t.Fatal("missing cache-control")
	}

	directory := performRequest(r, http.MethodGet, "/assets/docs", "text/html", "")
	if directory.Code == http.StatusOK {
		t.Fatalf("directory listing should be disabled: %s", directory.Body.String())
	}

	index := performRequest(r, http.MethodGet, "/assets/site", "text/html", "")
	if index.Code != http.StatusOK || index.Body.String() != "index" {
		t.Fatalf("index response = %d %q", index.Code, index.Body.String())
	}
}

func performRequest(handler http.Handler, method, target, accept, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, target, strings.NewReader(body))
	if accept != "" {
		request.Header.Set("Accept", accept)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func TestSmartTrailingSlash(t *testing.T) {
	// 1. SlashAppend static files test
	config := DefaultConfig()
	config.TrailingSlashPolicy = SlashAppend
	r := New(config)
	files := fstest.MapFS{
		"app.css": {Data: []byte("body{}")},
	}
	r.Static("/assets", files, StaticOptions{})

	// Under SlashAppend, requesting a file /assets/app.css should NOT redirect to /assets/app.css/
	recorder := performRequest(r, http.MethodGet, "/assets/app.css", "text/css", "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("expected 200 OK under SlashAppend for file, got %d (Location=%q)", recorder.Code, recorder.Header().Get("Location"))
	}
	if recorder.Body.String() != "body{}" {
		t.Fatalf("expected 'body{}', got %q", recorder.Body.String())
	}

	// 2. Non-existent route redirect avoidance test
	// Requesting /non-existent (SlashAppend) or /non-existent/ (SlashRemove) should not redirect to the other since neither route exists
	recorder = performRequest(r, http.MethodGet, "/non-existent", "text/html", "")
	if recorder.Code == http.StatusPermanentRedirect {
		t.Fatalf("expected no redirect for non-existent route, got %d", recorder.Code)
	}
}

func TestNestedStructValidation(t *testing.T) {
	type Child struct {
		Name string `json:"name" validate:"required,min=3"`
	}
	type Parent struct {
		Children []Child          `json:"children"`
		Map      map[string]Child `json:"map"`
	}

	r := newTestRouter()
	r.API(http.MethodPost, "/validate", func(ctx *Context) error {
		var input Parent
		if err := ctx.Bind(&input); err != nil {
			return err
		}
		return ctx.JSON(http.StatusOK, input)
	})

	// Invalid input: Child name is too short
	body := `{"children":[{"name":"A"}], "map":{"key":{"name":"B"}}}`
	request := httptest.NewRequest(http.MethodPost, "/validate", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	r.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 Unprocessable Entity, got %d", recorder.Code)
	}

	var httpErr errorEnvelope
	if err := json.Unmarshal(recorder.Body.Bytes(), &httpErr); err != nil {
		t.Fatal(err)
	}
	if httpErr.Error.Fields["children[0].name"] != "must be at least 3" {
		t.Fatalf("expected error on children[0].name, got: %v", httpErr.Error.Fields)
	}
	if httpErr.Error.Fields["map[key].name"] != "must be at least 3" {
		t.Fatalf("expected error on map[key].name, got: %v", httpErr.Error.Fields)
	}
}

func TestBindParams(t *testing.T) {
	type Params struct {
		ID   int64  `param:"id" validate:"required,min=10"`
		Role string `param:"role" validate:"required,oneof=admin staff"`
	}

	r := newTestRouter()
	r.API(http.MethodGet, "/users/{id}/roles/{role}", func(ctx *Context) error {
		var p Params
		if err := ctx.BindParams(&p); err != nil {
			return err
		}
		return ctx.JSON(http.StatusOK, p)
	})

	// Valid params
	recorder := performRequest(r, http.MethodGet, "/users/15/roles/admin", "application/json", "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d, body=%s", recorder.Code, recorder.Body.String())
	}
	var res Params
	if err := json.Unmarshal(recorder.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if res.ID != 15 || res.Role != "admin" {
		t.Fatalf("expected ID=15, Role=admin, got %+v", res)
	}

	// Invalid params: ID is too small, Role is invalid
	recorder = performRequest(r, http.MethodGet, "/users/5/roles/other", "application/json", "")
	if recorder.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 Unprocessable Entity, got %d", recorder.Code)
	}
}

func TestHTMXHelpers(t *testing.T) {
	r := newTestRouter()
	r.API(http.MethodGet, "/htmx", func(ctx *Context) error {
		ctx.IsHTMX()
		ctx.IsBoostedHTMX()
		ctx.HXTrigger("event1")
		ctx.HXRefresh()
		ctx.HXPushURL("/new-url")
		ctx.HXReplaceURL("/replace-url")
		ctx.HXReswap("outerHTML")
		ctx.HXRetarget("#div")
		ctx.HXReselect("#content")
		ctx.HXLocation("/loc")
		return ctx.NoContent(http.StatusNoContent)
	})

	recorder := performRequest(r, http.MethodGet, "/htmx", "application/json", "")
	if recorder.Code != http.StatusNoContent {
		t.Fatalf("expected 204 NoContent, got %d", recorder.Code)
	}

	h := recorder.Header()
	vary := strings.Join(h["Vary"], ", ")
	if !strings.Contains(vary, "HX-Request") || !strings.Contains(vary, "HX-Boosted") {
		t.Fatalf("missing Vary headers: %s", vary)
	}
	if h.Get("HX-Trigger") != "event1" {
		t.Fatalf("HX-Trigger = %q", h.Get("HX-Trigger"))
	}
	if h.Get("HX-Refresh") != "true" {
		t.Fatalf("HX-Refresh = %q", h.Get("HX-Refresh"))
	}
	if h.Get("HX-Push-Url") != "/new-url" {
		t.Fatalf("HX-Push-Url = %q", h.Get("HX-Push-Url"))
	}
	if h.Get("HX-Replace-Url") != "/replace-url" {
		t.Fatalf("HX-Replace-Url = %q", h.Get("HX-Replace-Url"))
	}
	if h.Get("HX-Reswap") != "outerHTML" {
		t.Fatalf("HX-Reswap = %q", h.Get("HX-Reswap"))
	}
	if h.Get("HX-Retarget") != "#div" {
		t.Fatalf("HX-Retarget = %q", h.Get("HX-Retarget"))
	}
	if h.Get("HX-Reselect") != "#content" {
		t.Fatalf("HX-Reselect = %q", h.Get("HX-Reselect"))
	}
	if h.Get("HX-Location") != "/loc" {
		t.Fatalf("HX-Location = %q", h.Get("HX-Location"))
	}
}

func TestSlicePointersBinding(t *testing.T) {
	type Query struct {
		IDs []*int `query:"ids"`
	}

	r := newTestRouter()
	r.API(http.MethodGet, "/bind-slice-pointers", func(ctx *Context) error {
		var q Query
		if err := ctx.BindQuery(&q); err != nil {
			return err
		}
		return ctx.JSON(http.StatusOK, q)
	})

	recorder := performRequest(r, http.MethodGet, "/bind-slice-pointers?ids=10&ids=20", "application/json", "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d, body=%s", recorder.Code, recorder.Body.String())
	}
	var res Query
	if err := json.Unmarshal(recorder.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if len(res.IDs) != 2 || *res.IDs[0] != 10 || *res.IDs[1] != 20 {
		t.Fatalf("expected [10, 20], got %+v", res)
	}
}
