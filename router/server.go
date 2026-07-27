package router

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/signal"
	"syscall"
)

func (r *Router) NewServer(address string) *http.Server {
	return &http.Server{
		Addr:              address,
		Handler:           r,
		ReadTimeout:       r.config.ReadTimeout,
		ReadHeaderTimeout: r.config.ReadHeaderTimeout,
		WriteTimeout:      r.config.WriteTimeout,
		IdleTimeout:       r.config.IdleTimeout,
		MaxHeaderBytes:    r.config.MaxHeaderBytes,
	}
}

// Serve starts server and gracefully shuts it down when ctx is cancelled.
func (r *Router) Serve(ctx context.Context, server *http.Server) error {
	if server == nil {
		return errors.New("router: server cannot be nil")
	}
	if server.Handler == nil {
		server.Handler = r
	}

	serveErrors := make(chan error, 1)
	go func() {
		err := server.ListenAndServe()
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErrors <- err
			return
		}
		serveErrors <- nil
	}()

	select {
	case err := <-serveErrors:
		return err
	case <-ctx.Done():
		shutdownContext, cancel := context.WithTimeout(context.Background(), r.config.ShutdownTimeout)
		defer cancel()

		if err := server.Shutdown(shutdownContext); err != nil {
			_ = server.Close()
			return err
		}
		return <-serveErrors
	}
}

// Run is a convenience method that listens for SIGINT and SIGTERM.
func (r *Router) Run(address string) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return r.Serve(ctx, r.NewServer(address))
}
