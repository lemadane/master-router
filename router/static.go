package router

import (
	"io/fs"
	"net/http"
	"path"
	"strings"
)

type StaticOptions struct {
	CacheControl          string
	AllowDirectoryListing bool
	IndexFile             string
}

// Static serves files from an fs.FS at a URL prefix. Directory listing is
// disabled by default; the configured index file is served without forcing a
// trailing slash, so it also works with SlashRemove.
func (r *Router) Static(prefix string, fileSystem fs.FS, options StaticOptions, middleware ...Middleware) {
	if fileSystem == nil {
		panic("router: static file system cannot be nil")
	}

	prefix = normalizePrefix(prefix)
	if prefix == "" {
		panic("router: static prefix cannot be root")
	}
	if options.IndexFile == "" {
		options.IndexFile = "index.html"
	}

	handler := http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if options.CacheControl != "" {
			w.Header().Set("Cache-Control", options.CacheControl)
		}

		relativeURL := strings.TrimPrefix(req.URL.Path, prefix)
		relativeName := strings.TrimPrefix(path.Clean("/"+relativeURL), "/")
		if relativeName == "." {
			relativeName = ""
		}

		info, err := fs.Stat(fileSystem, relativeNameOrDot(relativeName))
		if err != nil {
			http.NotFound(w, req)
			return
		}

		if info.IsDir() && !options.AllowDirectoryListing {
			indexName := path.Join(relativeName, options.IndexFile)
			if _, err := fs.Stat(fileSystem, indexName); err != nil {
				http.NotFound(w, req)
				return
			}
			relativeName = indexName
		}

		http.ServeFileFS(w, req, fileSystem, relativeName)
	})

	r.HandleHTTP(http.MethodGet, prefix, handler, middleware...)
	r.HandleHTTP(http.MethodGet, prefix+"/{path...}", handler, middleware...)
}

func relativeNameOrDot(name string) string {
	if name == "" {
		return "."
	}
	return name
}
