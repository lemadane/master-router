package router

import (
	"fmt"
	"net/http"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
)

type routeInfo struct {
	methods map[string]struct{}
}

type Router struct {
	mux    *http.ServeMux
	config Config

	mu          sync.RWMutex
	frozen      bool
	middleware  []Middleware
	routes      map[string]*routeInfo
	compiled    http.Handler
	compileOnce sync.Once
}

func New(configuration Config) *Router {
	defaultConfiguration := DefaultConfig()
	applyConfigDefaults(&configuration, defaultConfiguration)

	router := &Router{
		mux:    http.NewServeMux(),
		config: configuration,
		routes: make(map[string]*routeInfo),
	}

	// The final catch-all does a dynamic 405 Method Not Allowed check.
	// If no other method matches the path, it returns 404 Not Found.
	router.mux.Handle("/", http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var pattern string
		dummyGetRequest, _ := http.NewRequest(http.MethodGet, request.URL.Path, nil)
		_, matchedPattern := router.mux.Handler(dummyGetRequest)
		if matchedPattern != "" && matchedPattern != "/" && matchedPattern != " /" {
			pattern = matchedPattern
		} else {
			for _, httpMethod := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch, http.MethodOptions, http.MethodHead} {
				dummyRequest, _ := http.NewRequest(httpMethod, request.URL.Path, nil)
				_, matchedPattern := router.mux.Handler(dummyRequest)
				if matchedPattern != "" && matchedPattern != "/" && matchedPattern != " /" {
					pattern = matchedPattern
					break
				}
			}
		}

		if pattern != "" && pattern != "/" && pattern != " /" {
			muxPath := pattern
			if spaceIndex := strings.IndexByte(pattern, ' '); spaceIndex >= 0 {
				muxPath = pattern[spaceIndex+1:]
			}
			allowedMethods := router.allowedMethods(muxPath)
			if len(allowedMethods) > 0 {
				router.config.MethodNotAllowed(writer, request, allowedMethods)
				return
			}
		}

		router.config.NotFound(writer, request)
	}))

	return router
}

func applyConfigDefaults(configuration *Config, defaultConfiguration Config) {
	if configuration.Validator == nil {
		configuration.Validator = defaultConfiguration.Validator
	}
	if configuration.Logger == nil {
		configuration.Logger = defaultConfiguration.Logger
	}
	if configuration.DefaultAutoMode != ResponseJSON && configuration.DefaultAutoMode != ResponseHTML {
		configuration.DefaultAutoMode = defaultConfiguration.DefaultAutoMode
	}
	if configuration.MaxBodyBytes <= 0 {
		configuration.MaxBodyBytes = defaultConfiguration.MaxBodyBytes
	}
	if configuration.MaxMultipartMemory <= 0 {
		configuration.MaxMultipartMemory = defaultConfiguration.MaxMultipartMemory
	}
	if configuration.TrailingSlashPolicy == SlashDefault {
		configuration.TrailingSlashPolicy = defaultConfiguration.TrailingSlashPolicy
	}
	if configuration.RedirectStatus == 0 {
		configuration.RedirectStatus = defaultConfiguration.RedirectStatus
	}
	if configuration.ReadTimeout == 0 {
		configuration.ReadTimeout = defaultConfiguration.ReadTimeout
	}
	if configuration.ReadHeaderTimeout == 0 {
		configuration.ReadHeaderTimeout = defaultConfiguration.ReadHeaderTimeout
	}
	if configuration.WriteTimeout == 0 {
		configuration.WriteTimeout = defaultConfiguration.WriteTimeout
	}
	if configuration.IdleTimeout == 0 {
		configuration.IdleTimeout = defaultConfiguration.IdleTimeout
	}
	if configuration.ShutdownTimeout == 0 {
		configuration.ShutdownTimeout = defaultConfiguration.ShutdownTimeout
	}
	if configuration.MaxHeaderBytes <= 0 {
		configuration.MaxHeaderBytes = defaultConfiguration.MaxHeaderBytes
	}
	if configuration.NotFound == nil {
		configuration.NotFound = defaultNotFoundHandler
	}
	if configuration.MethodNotAllowed == nil {
		configuration.MethodNotAllowed = defaultMethodNotAllowedHandler
	}
	if configuration.ErrorHandler == nil {
		configuration.ErrorHandler = defaultErrorHandler(configuration.ErrorView, configuration.Logger)
	}
}

func (router *Router) Use(middleware ...Middleware) {
	router.mu.Lock()
	defer router.mu.Unlock()
	router.assertMutable()
	router.middleware = append(router.middleware, middleware...)
}

func (router *Router) Handle(method, path string, mode ResponseMode, handler HandlerFunc, middleware ...Middleware) {
	if handler == nil {
		panic("router: handler cannot be nil")
	}
	method = strings.ToUpper(strings.TrimSpace(method))
	if method == "" {
		panic("router: method cannot be empty")
	}

	canonicalPath := router.canonicalRegisteredPath(path)
	muxPath := exactMuxPath(canonicalPath)

	router.mu.Lock()
	defer router.mu.Unlock()
	router.assertMutable()

	information, exists := router.routes[muxPath]
	if !exists {
		information = &routeInfo{methods: make(map[string]struct{})}
		router.routes[muxPath] = information
	}
	information.methods[method] = struct{}{}
	if method == http.MethodGet {
		information.methods[http.MethodHead] = struct{}{}
	}

	endpoint := http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		wrappedWriter, isResponseWriter := writer.(*responseWriter)
		if !isResponseWriter {
			wrappedWriter = wrapResponseWriter(writer)
			writer = wrappedWriter
		}

		context := &Context{
			Writer:             writer,
			Request:            request,
			Renderer:           router.config.Renderer,
			Validator:          router.config.Validator,
			Mode:               mode,
			DefaultAutoMode:    router.config.DefaultAutoMode,
			MaxBodyBytes:       router.config.MaxBodyBytes,
			MaxMultipartMemory: router.config.MaxMultipartMemory,
			response:           wrappedWriter,
		}
		defer func() {
			if request.MultipartForm != nil {
				_ = request.MultipartForm.RemoveAll()
			}
		}()

		if handlerError := handler(context); handlerError != nil && !context.Committed() {
			router.config.ErrorHandler(context, handlerError)
		}
	})

	pattern := method + " " + muxPath
	router.mux.Handle(pattern, chain(endpoint, middleware...))
}

// HandleHTTP registers a standard net/http handler without a Context wrapper.
func (router *Router) HandleHTTP(method, path string, handler http.Handler, middleware ...Middleware) {
	if handler == nil {
		panic("router: HTTP handler cannot be nil")
	}
	router.Handle(method, path, ResponseAuto, func(context *Context) error {
		handler.ServeHTTP(context.Writer, context.Request)
		return nil
	}, middleware...)
}

func (router *Router) API(method, path string, handler HandlerFunc, middleware ...Middleware) {
	router.Handle(method, path, ResponseJSON, handler, middleware...)
}

func (router *Router) MVC(method, path string, handler HandlerFunc, middleware ...Middleware) {
	router.Handle(method, path, ResponseHTML, handler, middleware...)
}

func (router *Router) Auto(method, path string, handler HandlerFunc, middleware ...Middleware) {
	router.Handle(method, path, ResponseAuto, handler, middleware...)
}

func (router *Router) Group(prefix string, middleware ...Middleware) *Group {
	return &Group{
		router:     router,
		prefix:     normalizePrefixPath(prefix),
		middleware: append([]Middleware(nil), middleware...),
	}
}

func (router *Router) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	wrappedWriter := wrapResponseWriter(writer)

	defer func() {
		if recoveredPanic := recover(); recoveredPanic != nil {
			router.config.Logger.Error("recovered HTTP panic",
				"panic", recoveredPanic,
				"method", request.Method,
				"path", request.URL.Path,
				"stack", string(debug.Stack()),
			)
			if !wrappedWriter.committed {
				writeGenericErrorResponse(wrappedWriter, request, http.StatusInternalServerError, "Internal Server Error")
			}
		}
	}()

	if isRedirected := router.enforceTrailingSlash(wrappedWriter, request); isRedirected {
		return
	}

	router.compileOnce.Do(func() {
		router.mu.Lock()
		router.frozen = true
		rootHandler := http.Handler(router.mux)
		rootHandler = chain(rootHandler, router.middleware...)
		router.compiled = rootHandler
		router.mu.Unlock()
	})

	router.compiled.ServeHTTP(wrappedWriter, request)
}

func (router *Router) allowedMethods(muxPath string) []string {
	router.mu.RLock()
	defer router.mu.RUnlock()

	information := router.routes[muxPath]
	if information == nil {
		return nil
	}
	methods := make([]string, 0, len(information.methods))
	for method := range information.methods {
		methods = append(methods, method)
	}
	sort.Strings(methods)
	return methods
}

func (router *Router) canonicalRegisteredPath(pathValue string) string {
	pathValue = normalizePath(pathValue)
	if strings.Contains(pathValue, "...") {
		return pathValue
	}
	switch router.config.TrailingSlashPolicy {
	case SlashRemove:
		if pathValue != "/" {
			pathValue = strings.TrimRight(pathValue, "/")
		}
	case SlashAppend:
		if pathValue != "/" && !strings.HasSuffix(pathValue, "/") {
			pathValue += "/"
		}
	}
	return pathValue
}

func (router *Router) enforceTrailingSlash(writer http.ResponseWriter, request *http.Request) bool {
	_, pattern := router.mux.Handler(request)
	if strings.Contains(pattern, "...") {
		return false
	}

	originalPath := request.URL.Path
	targetPath := originalPath

	switch router.config.TrailingSlashPolicy {
	case SlashRemove:
		if targetPath != "/" && strings.HasSuffix(targetPath, "/") {
			targetPath = strings.TrimRight(targetPath, "/")
			if targetPath == "" {
				targetPath = "/"
			}
		}
	case SlashAppend:
		if targetPath != "/" && !strings.HasSuffix(targetPath, "/") {
			targetPath += "/"
		}
	case SlashStrict:
		return false
	}

	if targetPath == originalPath {
		return false
	}

	if !router.hasRoute(request.Method, targetPath) {
		return false
	}

	if request.URL.RawQuery != "" {
		targetPath += "?" + request.URL.RawQuery
	}
	http.Redirect(writer, request, targetPath, router.config.RedirectStatus)
	return true
}

func (router *Router) hasRoute(method, path string) bool {
	dummyRequest, requestError := http.NewRequest(method, path, nil)
	if requestError != nil {
		return false
	}
	_, pattern := router.mux.Handler(dummyRequest)
	return pattern != "" && pattern != "/" && pattern != " /"
}

func (router *Router) assertMutable() {
	if router.frozen {
		panic("router: routes and middleware cannot be changed after serving begins")
	}
}

func chain(handler http.Handler, middleware ...Middleware) http.Handler {
	for index := len(middleware) - 1; index >= 0; index-- {
		if middleware[index] != nil {
			handler = middleware[index](handler)
		}
	}
	return handler
}

func normalizePath(pathValue string) string {
	pathValue = strings.TrimSpace(pathValue)
	if pathValue == "" {
		return "/"
	}
	if !strings.HasPrefix(pathValue, "/") {
		pathValue = "/" + pathValue
	}
	return pathValue
}

func normalizePrefixPath(prefixValue string) string {
	prefixValue = strings.TrimSpace(prefixValue)
	if prefixValue == "" || prefixValue == "/" {
		return ""
	}
	return "/" + strings.Trim(prefixValue, "/")
}

func joinPaths(prefix, path string) string {
	path = normalizePath(path)
	if prefix == "" {
		return path
	}
	if path == "/" {
		return prefix
	}
	return prefix + path
}

func exactMuxPath(path string) string {
	if path == "/" {
		return "/{$}"
	}
	if strings.HasSuffix(path, "/") {
		return path + "{$}"
	}
	return path
}

func (router *Router) String() string {
	router.mu.RLock()
	defer router.mu.RUnlock()
	return fmt.Sprintf("Router{routes:%d}", len(router.routes))
}

type Group struct {
	router     *Router
	prefix     string
	middleware []Middleware
}

func (group *Group) Group(prefix string, middleware ...Middleware) *Group {
	combinedMiddleware := append(append([]Middleware(nil), group.middleware...), middleware...)
	return &Group{
		router:     group.router,
		prefix:     joinPaths(group.prefix, prefix),
		middleware: combinedMiddleware,
	}
}

func (group *Group) API(method, path string, handler HandlerFunc, middleware ...Middleware) {
	group.router.API(method, joinPaths(group.prefix, path), handler, group.combine(middleware)...)
}

func (group *Group) MVC(method, path string, handler HandlerFunc, middleware ...Middleware) {
	group.router.MVC(method, joinPaths(group.prefix, path), handler, group.combine(middleware)...)
}

func (group *Group) Auto(method, path string, handler HandlerFunc, middleware ...Middleware) {
	group.router.Auto(method, joinPaths(group.prefix, path), handler, group.combine(middleware)...)
}

func (group *Group) HandleHTTP(method, path string, handler http.Handler, middleware ...Middleware) {
	group.router.HandleHTTP(method, joinPaths(group.prefix, path), handler, group.combine(middleware)...)
}

func (group *Group) combine(routeMiddleware []Middleware) []Middleware {
	combinedMiddleware := make([]Middleware, 0, len(group.middleware)+len(routeMiddleware))
	combinedMiddleware = append(combinedMiddleware, group.middleware...)
	combinedMiddleware = append(combinedMiddleware, routeMiddleware...)
	return combinedMiddleware
}
