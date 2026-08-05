package router

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/signal"
	"syscall"
)

func (router *Router) NewServer(serverAddress string) *http.Server {
	return &http.Server{
		Addr:              serverAddress,
		Handler:           router,
		ReadTimeout:       router.config.ReadTimeout,
		ReadHeaderTimeout: router.config.ReadHeaderTimeout,
		WriteTimeout:      router.config.WriteTimeout,
		IdleTimeout:       router.config.IdleTimeout,
		MaxHeaderBytes:    router.config.MaxHeaderBytes,
	}
}

// Serve starts server and gracefully shuts it down when signalContext is cancelled.
func (router *Router) Serve(signalContext context.Context, httpServer *http.Server) error {
	if httpServer == nil {
		return errors.New("router: server cannot be nil")
	}
	if httpServer.Handler == nil {
		httpServer.Handler = router
	}

	serveErrorChannel := make(chan error, 1)
	go func() {
		serveError := httpServer.ListenAndServe()
		if serveError != nil && !errors.Is(serveError, http.ErrServerClosed) {
			serveErrorChannel <- serveError
			return
		}
		serveErrorChannel <- nil
	}()

	select {
	case serveError := <-serveErrorChannel:
		return serveError
	case <-signalContext.Done():
		shutdownContext, cancelShutdownContext := context.WithTimeout(context.Background(), router.config.ShutdownTimeout)
		defer cancelShutdownContext()

		if shutdownError := httpServer.Shutdown(shutdownContext); shutdownError != nil {
			_ = httpServer.Close()
			return shutdownError
		}
		return <-serveErrorChannel
	}
}

// Run is a convenience method that listens for SIGINT and SIGTERM.
func (router *Router) Run(serverAddress string) error {
	signalContext, stopSignalNotification := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignalNotification()
	return router.Serve(signalContext, router.NewServer(serverAddress))
}
