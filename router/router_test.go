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

func (testRenderer) Render(writer io.Writer, templateName string, data any) error {
	_, writeError := io.WriteString(writer, templateName+":"+data.(map[string]string)["name"])
	return writeError
}

func newTestRouter() *Router {
	configuration := DefaultConfig()
	configuration.Renderer = testRenderer{}
	configuration.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	return New(configuration)
}

func TestAPIMVCAndAutoResponses(testRunner *testing.T) {
	router := newTestRouter()
	handler := func(context *Context) error {
		return context.Respond(http.StatusOK, "users/show", map[string]string{"name": "Lemuel"})
	}

	router.API(http.MethodGet, "/api/users/{id}", handler)
	router.MVC(http.MethodGet, "/users/{id}", handler)
	router.Auto(http.MethodGet, "/smart/users/{id}", handler)

	apiResponse := performRequest(router, http.MethodGet, "/api/users/1", "application/json", "")
	if apiResponse.Code != http.StatusOK {
		testRunner.Fatalf("API status = %d", apiResponse.Code)
	}
	var responseBody map[string]string
	if unmarshalError := json.Unmarshal(apiResponse.Body.Bytes(), &responseBody); unmarshalError != nil {
		testRunner.Fatal(unmarshalError)
	}
	if responseBody["name"] != "Lemuel" {
		testRunner.Fatalf("unexpected API body: %v", responseBody)
	}

	mvcResponse := performRequest(router, http.MethodGet, "/users/1", "text/html", "")
	if actualOutput := mvcResponse.Body.String(); actualOutput != "users/show:Lemuel" {
		testRunner.Fatalf("MVC body = %q", actualOutput)
	}

	autoResponse := performRequest(router, http.MethodGet, "/smart/users/1", "application/json", "")
	if contentType := autoResponse.Header().Get("Content-Type"); !strings.HasPrefix(contentType, "application/json") {
		testRunner.Fatalf("Auto Content-Type = %q", contentType)
	}
}

func TestMethodNotAllowedIncludesAllow(testRunner *testing.T) {
	router := newTestRouter()
	router.API(http.MethodGet, "/users/{id}", func(context *Context) error {
		return context.NoContent(http.StatusNoContent)
	})
	router.API(http.MethodPost, "/users/{id}", func(context *Context) error {
		return context.NoContent(http.StatusNoContent)
	})

	responseRecorder := performRequest(router, http.MethodDelete, "/users/1", "application/json", "")
	if responseRecorder.Code != http.StatusMethodNotAllowed {
		testRunner.Fatalf("status = %d", responseRecorder.Code)
	}
	allowHeader := responseRecorder.Header().Get("Allow")
	for _, expectedMethod := range []string{"GET", "HEAD", "POST"} {
		if !strings.Contains(allowHeader, expectedMethod) {
			testRunner.Fatalf("Allow header %q does not contain %s", allowHeader, expectedMethod)
		}
	}
}

func TestTrailingSlashRedirect(testRunner *testing.T) {
	router := newTestRouter()
	router.MVC(http.MethodGet, "/users", func(context *Context) error {
		return context.Text(http.StatusOK, "users")
	})

	responseRecorder := performRequest(router, http.MethodGet, "/users/?page=2", "text/html", "")
	if responseRecorder.Code != http.StatusPermanentRedirect {
		testRunner.Fatalf("status = %d", responseRecorder.Code)
	}
	if locationHeader := responseRecorder.Header().Get("Location"); locationHeader != "/users?page=2" {
		testRunner.Fatalf("Location = %q", locationHeader)
	}
}

func TestMiddlewareOrder(testRunner *testing.T) {
	router := newTestRouter()
	var executionOrder []string
	namedMiddleware := func(middlewareName string) Middleware {
		return func(nextHandler http.Handler) http.Handler {
			return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				executionOrder = append(executionOrder, middlewareName+"-before")
				nextHandler.ServeHTTP(writer, request)
				executionOrder = append(executionOrder, middlewareName+"-after")
			})
		}
	}

	router.Use(namedMiddleware("global"))
	routerGroup := router.Group("/admin", namedMiddleware("group"))
	routerGroup.MVC(http.MethodGet, "/dashboard", func(context *Context) error {
		executionOrder = append(executionOrder, "handler")
		return context.NoContent(http.StatusNoContent)
	}, namedMiddleware("route"))

	responseRecorder := performRequest(router, http.MethodGet, "/admin/dashboard", "text/html", "")
	if responseRecorder.Code != http.StatusNoContent {
		testRunner.Fatalf("status = %d", responseRecorder.Code)
	}

	expectedOrder := "global-before,group-before,route-before,handler,route-after,group-after,global-after"
	if actualOutput := strings.Join(executionOrder, ","); actualOutput != expectedOrder {
		testRunner.Fatalf("middleware order = %s", actualOutput)
	}
}

func TestJSONBindingAndValidation(testRunner *testing.T) {
	type userRegistrationRequest struct {
		Name  string `json:"name" validate:"required,min=3,max=20"`
		Email string `json:"email" validate:"required,email"`
	}

	router := newTestRouter()
	router.API(http.MethodPost, "/users", func(context *Context) error {
		var registrationInput userRegistrationRequest
		if bindError := context.Bind(&registrationInput); bindError != nil {
			return bindError
		}
		return context.JSON(http.StatusCreated, registrationInput)
	})

	invalidRequest := httptest.NewRequest(http.MethodPost, "/users", strings.NewReader(`{"name":"A","email":"bad"}`))
	invalidRequest.Header.Set("Content-Type", "application/json")
	invalidRequest.Header.Set("Accept", "application/json")
	invalidResponseRecorder := httptest.NewRecorder()
	router.ServeHTTP(invalidResponseRecorder, invalidRequest)
	if invalidResponseRecorder.Code != http.StatusUnprocessableEntity {
		testRunner.Fatalf("invalid status = %d, body=%s", invalidResponseRecorder.Code, invalidResponseRecorder.Body.String())
	}

	validRequest := httptest.NewRequest(http.MethodPost, "/users", strings.NewReader(`{"name":"Lemuel","email":"lemuel@example.com"}`))
	validRequest.Header.Set("Content-Type", "application/json")
	validRequest.Header.Set("Accept", "application/json")
	validResponseRecorder := httptest.NewRecorder()
	router.ServeHTTP(validResponseRecorder, validRequest)
	if validResponseRecorder.Code != http.StatusCreated {
		testRunner.Fatalf("valid status = %d, body=%s", validResponseRecorder.Code, validResponseRecorder.Body.String())
	}
}

func TestSecurityHeaders(testRunner *testing.T) {
	router := newTestRouter()
	router.Use(SecurityHeaders(DefaultSecurityHeaders()))
	router.MVC(http.MethodGet, "/", func(context *Context) error {
		return context.NoContent(http.StatusNoContent)
	})

	responseRecorder := performRequest(router, http.MethodGet, "/", "text/html", "")
	if responseRecorder.Header().Get("X-Content-Type-Options") != "nosniff" {
		testRunner.Fatal("missing nosniff header")
	}
	if responseRecorder.Header().Get("X-Frame-Options") != "DENY" {
		testRunner.Fatal("missing frame protection")
	}
}

func TestPanicRecovery(testRunner *testing.T) {
	router := newTestRouter()
	router.API(http.MethodGet, "/panic", func(context *Context) error {
		panic("boom")
	})

	responseRecorder := performRequest(router, http.MethodGet, "/panic", "application/json", "")
	if responseRecorder.Code != http.StatusInternalServerError {
		testRunner.Fatalf("status = %d", responseRecorder.Code)
	}
}

func TestStaticFilesWithoutDirectoryListing(testRunner *testing.T) {
	router := newTestRouter()
	mockFiles := fstest.MapFS{
		"app.css":         {Data: []byte("body{}")},
		"docs/readme":     {Data: []byte("hello")},
		"site/index.html": {Data: []byte("index")},
	}
	router.Static("/assets", mockFiles, StaticOptions{CacheControl: "public, max-age=60"})

	fileResponse := performRequest(router, http.MethodGet, "/assets/app.css", "text/css", "")
	if fileResponse.Code != http.StatusOK || fileResponse.Body.String() != "body{}" {
		testRunner.Fatalf("file response = %d %q", fileResponse.Code, fileResponse.Body.String())
	}
	if fileResponse.Header().Get("Cache-Control") != "public, max-age=60" {
		testRunner.Fatal("missing cache-control")
	}

	directoryResponse := performRequest(router, http.MethodGet, "/assets/docs", "text/html", "")
	if directoryResponse.Code == http.StatusOK {
		testRunner.Fatalf("directory listing should be disabled: %s", directoryResponse.Body.String())
	}

	indexResponse := performRequest(router, http.MethodGet, "/assets/site", "text/html", "")
	if indexResponse.Code != http.StatusOK || indexResponse.Body.String() != "index" {
		testRunner.Fatalf("index response = %d %q", indexResponse.Code, indexResponse.Body.String())
	}
}

func performRequest(requestHandler http.Handler, httpMethod, targetURL, acceptHeader, requestBody string) *httptest.ResponseRecorder {
	httpRequest := httptest.NewRequest(httpMethod, targetURL, strings.NewReader(requestBody))
	if acceptHeader != "" {
		httpRequest.Header.Set("Accept", acceptHeader)
	}
	responseRecorder := httptest.NewRecorder()
	requestHandler.ServeHTTP(responseRecorder, httpRequest)
	return responseRecorder
}

func TestSmartTrailingSlash(testRunner *testing.T) {
	// 1. SlashAppend static files test
	configuration := DefaultConfig()
	configuration.TrailingSlashPolicy = SlashAppend
	router := New(configuration)
	mockFiles := fstest.MapFS{
		"app.css": {Data: []byte("body{}")},
	}
	router.Static("/assets", mockFiles, StaticOptions{})

	// Under SlashAppend, requesting a file /assets/app.css should NOT redirect to /assets/app.css/
	responseRecorder := performRequest(router, http.MethodGet, "/assets/app.css", "text/css", "")
	if responseRecorder.Code != http.StatusOK {
		testRunner.Fatalf("expected 200 OK under SlashAppend for file, got %d (Location=%q)", responseRecorder.Code, responseRecorder.Header().Get("Location"))
	}
	if responseRecorder.Body.String() != "body{}" {
		testRunner.Fatalf("expected 'body{}', got %q", responseRecorder.Body.String())
	}

	// 2. Non-existent route redirect avoidance test
	// Requesting /non-existent (SlashAppend) or /non-existent/ (SlashRemove) should not redirect to the other since neither route exists
	responseRecorder = performRequest(router, http.MethodGet, "/non-existent", "text/html", "")
	if responseRecorder.Code == http.StatusPermanentRedirect {
		testRunner.Fatalf("expected no redirect for non-existent route, got %d", responseRecorder.Code)
	}
}

func TestNestedStructValidation(testRunner *testing.T) {
	type Child struct {
		Name string `json:"name" validate:"required,min=3"`
	}
	type Parent struct {
		Children []Child          `json:"children"`
		Map      map[string]Child `json:"map"`
	}

	router := newTestRouter()
	router.API(http.MethodPost, "/validate", func(context *Context) error {
		var parentInput Parent
		if bindError := context.Bind(&parentInput); bindError != nil {
			return bindError
		}
		return context.JSON(http.StatusOK, parentInput)
	})

	// Invalid input: Child name is too short
	requestBody := `{"children":[{"name":"A"}], "map":{"key":{"name":"B"}}}`
	httpRequest := httptest.NewRequest(http.MethodPost, "/validate", strings.NewReader(requestBody))
	httpRequest.Header.Set("Content-Type", "application/json")
	responseRecorder := httptest.NewRecorder()
	router.ServeHTTP(responseRecorder, httpRequest)
	if responseRecorder.Code != http.StatusUnprocessableEntity {
		testRunner.Fatalf("expected 422 Unprocessable Entity, got %d", responseRecorder.Code)
	}

	var httpError errorEnvelope
	if unmarshalError := json.Unmarshal(responseRecorder.Body.Bytes(), &httpError); unmarshalError != nil {
		testRunner.Fatal(unmarshalError)
	}
	if httpError.Error.Fields["children[0].name"] != "must be at least 3" {
		testRunner.Fatalf("expected error on children[0].name, got: %v", httpError.Error.Fields)
	}
	if httpError.Error.Fields["map[key].name"] != "must be at least 3" {
		testRunner.Fatalf("expected error on map[key].name, got: %v", httpError.Error.Fields)
	}
}

func TestBindParams(testRunner *testing.T) {
	type PathParameters struct {
		ID   int64  `param:"id" validate:"required,min=10"`
		Role string `param:"role" validate:"required,oneof=admin staff"`
	}

	router := newTestRouter()
	router.API(http.MethodGet, "/users/{id}/roles/{role}", func(context *Context) error {
		var pathParameters PathParameters
		if bindError := context.BindPathParameters(&pathParameters); bindError != nil {
			return bindError
		}
		return context.JSON(http.StatusOK, pathParameters)
	})

	// Valid params
	responseRecorder := performRequest(router, http.MethodGet, "/users/15/roles/admin", "application/json", "")
	if responseRecorder.Code != http.StatusOK {
		testRunner.Fatalf("expected 200 OK, got %d, body=%s", responseRecorder.Code, responseRecorder.Body.String())
	}
	var parsedResponse PathParameters
	if unmarshalError := json.Unmarshal(responseRecorder.Body.Bytes(), &parsedResponse); unmarshalError != nil {
		testRunner.Fatal(unmarshalError)
	}
	if parsedResponse.ID != 15 || parsedResponse.Role != "admin" {
		testRunner.Fatalf("expected ID=15, Role=admin, got %+v", parsedResponse)
	}

	// Invalid params: ID is too small, Role is invalid
	responseRecorder = performRequest(router, http.MethodGet, "/users/5/roles/other", "application/json", "")
	if responseRecorder.Code != http.StatusUnprocessableEntity {
		testRunner.Fatalf("expected 422 Unprocessable Entity, got %d", responseRecorder.Code)
	}
}

func TestHTMXHelpers(testRunner *testing.T) {
	router := newTestRouter()
	router.API(http.MethodGet, "/htmx", func(context *Context) error {
		context.IsHTMX()
		context.IsBoostedHTMX()
		context.HXTrigger("event1")
		context.HXRefresh()
		context.HXPushURL("/new-url")
		context.HXReplaceURL("/replace-url")
		context.HXReswap("outerHTML")
		context.HXRetarget("#div")
		context.HXReselect("#content")
		context.HXLocation("/loc")
		return context.NoContent(http.StatusNoContent)
	})

	responseRecorder := performRequest(router, http.MethodGet, "/htmx", "application/json", "")
	if responseRecorder.Code != http.StatusNoContent {
		testRunner.Fatalf("expected 204 NoContent, got %d", responseRecorder.Code)
	}

	responseHeaders := responseRecorder.Header()
	varyHeader := strings.Join(responseHeaders["Vary"], ", ")
	if !strings.Contains(varyHeader, "HX-Request") || !strings.Contains(varyHeader, "HX-Boosted") {
		testRunner.Fatalf("missing Vary headers: %s", varyHeader)
	}
	if responseHeaders.Get("HX-Trigger") != "event1" {
		testRunner.Fatalf("HX-Trigger = %q", responseHeaders.Get("HX-Trigger"))
	}
	if responseHeaders.Get("HX-Refresh") != "true" {
		testRunner.Fatalf("HX-Refresh = %q", responseHeaders.Get("HX-Refresh"))
	}
	if responseHeaders.Get("HX-Push-Url") != "/new-url" {
		testRunner.Fatalf("HX-Push-Url = %q", responseHeaders.Get("HX-Push-Url"))
	}
	if responseHeaders.Get("HX-Replace-Url") != "/replace-url" {
		testRunner.Fatalf("HX-Replace-Url = %q", responseHeaders.Get("HX-Replace-Url"))
	}
	if responseHeaders.Get("HX-Reswap") != "outerHTML" {
		testRunner.Fatalf("HX-Reswap = %q", responseHeaders.Get("HX-Reswap"))
	}
	if responseHeaders.Get("HX-Retarget") != "#div" {
		testRunner.Fatalf("HX-Retarget = %q", responseHeaders.Get("HX-Retarget"))
	}
	if responseHeaders.Get("HX-Reselect") != "#content" {
		testRunner.Fatalf("HX-Reselect = %q", responseHeaders.Get("HX-Reselect"))
	}
	if responseHeaders.Get("HX-Location") != "/loc" {
		testRunner.Fatalf("HX-Location = %q", responseHeaders.Get("HX-Location"))
	}
}

func TestSlicePointersBinding(testRunner *testing.T) {
	type QueryParameters struct {
		IDs []*int `query:"ids"`
	}

	router := newTestRouter()
	router.API(http.MethodGet, "/bind-slice-pointers", func(context *Context) error {
		var queryParameters QueryParameters
		if bindError := context.BindQuery(&queryParameters); bindError != nil {
			return bindError
		}
		return context.JSON(http.StatusOK, queryParameters)
	})

	responseRecorder := performRequest(router, http.MethodGet, "/bind-slice-pointers?ids=10&ids=20", "application/json", "")
	if responseRecorder.Code != http.StatusOK {
		testRunner.Fatalf("expected 200 OK, got %d, body=%s", responseRecorder.Code, responseRecorder.Body.String())
	}
	var parsedResponse QueryParameters
	if unmarshalError := json.Unmarshal(responseRecorder.Body.Bytes(), &parsedResponse); unmarshalError != nil {
		testRunner.Fatal(unmarshalError)
	}
	if len(parsedResponse.IDs) != 2 || *parsedResponse.IDs[0] != 10 || *parsedResponse.IDs[1] != 20 {
		testRunner.Fatalf("expected [10, 20], got %+v", parsedResponse)
	}
}
