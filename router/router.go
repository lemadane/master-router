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

func New(config Config) *Router {
	defaults := DefaultConfig()
	applyConfigDefaults(&config, defaults)

	r := &Router{
		mux:    http.NewServeMux(),
		config: config,
		routes: make(map[string]*routeInfo),
	}

	// The final catch-all does a dynamic 405 Method Not Allowed check.
	// If no other method matches the path, it returns 404 Not Found.
	r.mux.Handle("/", http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var pattern string
		dummyGet, _ := http.NewRequest(http.MethodGet, req.URL.Path, nil)
		_, pat := r.mux.Handler(dummyGet)
		if pat != "" && pat != "/" && pat != " /" {
			pattern = pat
		} else {
			for _, m := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch, http.MethodOptions, http.MethodHead} {
				dummy, _ := http.NewRequest(m, req.URL.Path, nil)
				_, pat := r.mux.Handler(dummy)
				if pat != "" && pat != "/" && pat != " /" {
					pattern = pat
					break
				}
			}
		}

		if pattern != "" && pattern != "/" && pattern != " /" {
			muxPath := pattern
			if space := strings.IndexByte(pattern, ' '); space >= 0 {
				muxPath = pattern[space+1:]
			}
			allowed := r.allowedMethods(muxPath)
			if len(allowed) > 0 {
				r.config.MethodNotAllowed(w, req, allowed)
				return
			}
		}

		r.config.NotFound(w, req)
	}))

	return r
}

func applyConfigDefaults(config *Config, defaults Config) {
	if config.Validator == nil {
		config.Validator = defaults.Validator
	}
	if config.Logger == nil {
		config.Logger = defaults.Logger
	}
	if config.DefaultAutoMode != ResponseJSON && config.DefaultAutoMode != ResponseHTML {
		config.DefaultAutoMode = defaults.DefaultAutoMode
	}
	if config.MaxBodyBytes <= 0 {
		config.MaxBodyBytes = defaults.MaxBodyBytes
	}
	if config.MaxMultipartMemory <= 0 {
		config.MaxMultipartMemory = defaults.MaxMultipartMemory
	}
	if config.TrailingSlashPolicy == SlashDefault {
		config.TrailingSlashPolicy = defaults.TrailingSlashPolicy
	}
	if config.RedirectStatus == 0 {
		config.RedirectStatus = defaults.RedirectStatus
	}
	if config.ReadTimeout == 0 {
		config.ReadTimeout = defaults.ReadTimeout
	}
	if config.ReadHeaderTimeout == 0 {
		config.ReadHeaderTimeout = defaults.ReadHeaderTimeout
	}
	if config.WriteTimeout == 0 {
		config.WriteTimeout = defaults.WriteTimeout
	}
	if config.IdleTimeout == 0 {
		config.IdleTimeout = defaults.IdleTimeout
	}
	if config.ShutdownTimeout == 0 {
		config.ShutdownTimeout = defaults.ShutdownTimeout
	}
	if config.MaxHeaderBytes <= 0 {
		config.MaxHeaderBytes = defaults.MaxHeaderBytes
	}
	if config.NotFound == nil {
		config.NotFound = defaultNotFound
	}
	if config.MethodNotAllowed == nil {
		config.MethodNotAllowed = defaultMethodNotAllowed
	}
	if config.ErrorHandler == nil {
		config.ErrorHandler = defaultErrorHandler(config.ErrorView, config.Logger)
	}
}

func (r *Router) Use(middleware ...Middleware) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.assertMutable()
	r.middleware = append(r.middleware, middleware...)
}

func (r *Router) Handle(method, path string, mode ResponseMode, handler HandlerFunc, middleware ...Middleware) {
	if handler == nil {
		panic("router: handler cannot be nil")
	}
	method = strings.ToUpper(strings.TrimSpace(method))
	if method == "" {
		panic("router: method cannot be empty")
	}

	canonicalPath := r.canonicalRegisteredPath(path)
	muxPath := exactMuxPath(canonicalPath)

	r.mu.Lock()
	defer r.mu.Unlock()
	r.assertMutable()

	info, exists := r.routes[muxPath]
	if !exists {
		info = &routeInfo{methods: make(map[string]struct{})}
		r.routes[muxPath] = info
	}
	info.methods[method] = struct{}{}
	if method == http.MethodGet {
		info.methods[http.MethodHead] = struct{}{}
	}

	endpoint := http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		wrapped, ok := w.(*responseWriter)
		if !ok {
			wrapped = wrapResponseWriter(w)
			w = wrapped
		}

		ctx := &Context{
			Writer:             w,
			Request:            req,
			Renderer:           r.config.Renderer,
			Validator:          r.config.Validator,
			Mode:               mode,
			DefaultAutoMode:    r.config.DefaultAutoMode,
			MaxBodyBytes:       r.config.MaxBodyBytes,
			MaxMultipartMemory: r.config.MaxMultipartMemory,
			response:           wrapped,
		}
		defer func() {
			if req.MultipartForm != nil {
				_ = req.MultipartForm.RemoveAll()
			}
		}()

		if err := handler(ctx); err != nil && !ctx.Committed() {
			r.config.ErrorHandler(ctx, err)
		}
	})

	pattern := method + " " + muxPath
	r.mux.Handle(pattern, chain(endpoint, middleware...))
}

// HandleHTTP registers a standard net/http handler without a Context wrapper.
func (r *Router) HandleHTTP(method, path string, handler http.Handler, middleware ...Middleware) {
	if handler == nil {
		panic("router: HTTP handler cannot be nil")
	}
	r.Handle(method, path, ResponseAuto, func(ctx *Context) error {
		handler.ServeHTTP(ctx.Writer, ctx.Request)
		return nil
	}, middleware...)
}

func (r *Router) API(method, path string, handler HandlerFunc, middleware ...Middleware) {
	r.Handle(method, path, ResponseJSON, handler, middleware...)
}

func (r *Router) MVC(method, path string, handler HandlerFunc, middleware ...Middleware) {
	r.Handle(method, path, ResponseHTML, handler, middleware...)
}

func (r *Router) Auto(method, path string, handler HandlerFunc, middleware ...Middleware) {
	r.Handle(method, path, ResponseAuto, handler, middleware...)
}

func (r *Router) Group(prefix string, middleware ...Middleware) *Group {
	return &Group{
		router:     r,
		prefix:     normalizePrefix(prefix),
		middleware: append([]Middleware(nil), middleware...),
	}
}

func (r *Router) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	wrapped := wrapResponseWriter(w)

	defer func() {
		if recovered := recover(); recovered != nil {
			r.config.Logger.Error("recovered HTTP panic",
				"panic", recovered,
				"method", req.Method,
				"path", req.URL.Path,
				"stack", string(debug.Stack()),
			)
			if !wrapped.committed {
				writeGenericError(wrapped, req, http.StatusInternalServerError, "Internal Server Error")
			}
		}
	}()

	if redirected := r.enforceTrailingSlash(wrapped, req); redirected {
		return
	}

	r.compileOnce.Do(func() {
		r.mu.Lock()
		r.frozen = true
		root := http.Handler(r.mux)
		root = chain(root, r.middleware...)
		r.compiled = root
		r.mu.Unlock()
	})

	r.compiled.ServeHTTP(wrapped, req)
}

func (r *Router) allowedMethods(muxPath string) []string {
	r.mu.RLock()
	defer r.mu.RUnlock()

	info := r.routes[muxPath]
	if info == nil {
		return nil
	}
	methods := make([]string, 0, len(info.methods))
	for method := range info.methods {
		methods = append(methods, method)
	}
	sort.Strings(methods)
	return methods
}

func (r *Router) canonicalRegisteredPath(value string) string {
	value = normalizePath(value)
	if strings.Contains(value, "...") {
		return value
	}
	switch r.config.TrailingSlashPolicy {
	case SlashRemove:
		if value != "/" {
			value = strings.TrimRight(value, "/")
		}
	case SlashAppend:
		if value != "/" && !strings.HasSuffix(value, "/") {
			value += "/"
		}
	}
	return value
}

func (r *Router) enforceTrailingSlash(w http.ResponseWriter, req *http.Request) bool {
	_, pattern := r.mux.Handler(req)
	if strings.Contains(pattern, "...") {
		return false
	}

	original := req.URL.Path
	target := original

	switch r.config.TrailingSlashPolicy {
	case SlashRemove:
		if target != "/" && strings.HasSuffix(target, "/") {
			target = strings.TrimRight(target, "/")
			if target == "" {
				target = "/"
			}
		}
	case SlashAppend:
		if target != "/" && !strings.HasSuffix(target, "/") {
			target += "/"
		}
	case SlashStrict:
		return false
	}

	if target == original {
		return false
	}

	if !r.hasRoute(req.Method, target) {
		return false
	}

	if req.URL.RawQuery != "" {
		target += "?" + req.URL.RawQuery
	}
	http.Redirect(w, req, target, r.config.RedirectStatus)
	return true
}

func (r *Router) hasRoute(method, path string) bool {
	dummy, err := http.NewRequest(method, path, nil)
	if err != nil {
		return false
	}
	_, pattern := r.mux.Handler(dummy)
	return pattern != "" && pattern != "/" && pattern != " /"
}

func (r *Router) assertMutable() {
	if r.frozen {
		panic("router: routes and middleware cannot be changed after serving begins")
	}
}

func chain(handler http.Handler, middleware ...Middleware) http.Handler {
	for i := len(middleware) - 1; i >= 0; i-- {
		if middleware[i] != nil {
			handler = middleware[i](handler)
		}
	}
	return handler
}

func normalizePath(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return "/"
	}
	if !strings.HasPrefix(value, "/") {
		value = "/" + value
	}
	return value
}

func normalizePrefix(value string) string {
	value = strings.TrimSpace(value)
	if value == "" || value == "/" {
		return ""
	}
	return "/" + strings.Trim(value, "/")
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

func (r *Router) String() string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return fmt.Sprintf("Router{routes:%d}", len(r.routes))
}

type Group struct {
	router     *Router
	prefix     string
	middleware []Middleware
}

func (g *Group) Group(prefix string, middleware ...Middleware) *Group {
	combined := append(append([]Middleware(nil), g.middleware...), middleware...)
	return &Group{
		router:     g.router,
		prefix:     joinPaths(g.prefix, prefix),
		middleware: combined,
	}
}

func (g *Group) API(method, path string, handler HandlerFunc, middleware ...Middleware) {
	g.router.API(method, joinPaths(g.prefix, path), handler, g.combine(middleware)...)
}

func (g *Group) MVC(method, path string, handler HandlerFunc, middleware ...Middleware) {
	g.router.MVC(method, joinPaths(g.prefix, path), handler, g.combine(middleware)...)
}

func (g *Group) Auto(method, path string, handler HandlerFunc, middleware ...Middleware) {
	g.router.Auto(method, joinPaths(g.prefix, path), handler, g.combine(middleware)...)
}

func (g *Group) HandleHTTP(method, path string, handler http.Handler, middleware ...Middleware) {
	g.router.HandleHTTP(method, joinPaths(g.prefix, path), handler, g.combine(middleware)...)
}

func (g *Group) combine(routeMiddleware []Middleware) []Middleware {
	combined := make([]Middleware, 0, len(g.middleware)+len(routeMiddleware))
	combined = append(combined, g.middleware...)
	combined = append(combined, routeMiddleware...)
	return combined
}
