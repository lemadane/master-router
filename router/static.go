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
func (router *Router) Static(urlPrefix string, fileSystem fs.FS, staticOptions StaticOptions, middlewareList ...Middleware) {
	if fileSystem == nil {
		panic("router: static file system cannot be nil")
	}

	urlPrefix = normalizePrefixPath(urlPrefix)
	if urlPrefix == "" {
		panic("router: static prefix cannot be root")
	}
	if staticOptions.IndexFile == "" {
		staticOptions.IndexFile = "index.html"
	}

	handler := http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if staticOptions.CacheControl != "" {
			writer.Header().Set("Cache-Control", staticOptions.CacheControl)
		}

		relativeURL := strings.TrimPrefix(request.URL.Path, urlPrefix)
		relativeFileName := strings.TrimPrefix(path.Clean("/"+relativeURL), "/")
		if relativeFileName == "." {
			relativeFileName = ""
		}

		fileInfo, statError := fs.Stat(fileSystem, relativeNameOrDot(relativeFileName))
		if statError != nil {
			http.NotFound(writer, request)
			return
		}

		if fileInfo.IsDir() && !staticOptions.AllowDirectoryListing {
			indexFileName := path.Join(relativeFileName, staticOptions.IndexFile)
			if _, statError := fs.Stat(fileSystem, indexFileName); statError != nil {
				http.NotFound(writer, request)
				return
			}
			relativeFileName = indexFileName
		}

		http.ServeFileFS(writer, request, fileSystem, relativeFileName)
	})

	router.HandleHTTP(http.MethodGet, urlPrefix, handler, middlewareList...)
	router.HandleHTTP(http.MethodGet, urlPrefix+"/{path...}", handler, middlewareList...)
}

func relativeNameOrDot(fileName string) string {
	if fileName == "" {
		return "."
	}
	return fileName
}
