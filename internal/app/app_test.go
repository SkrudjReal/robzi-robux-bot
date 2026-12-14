package app

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"
)

type testServer struct {
	closed chan struct{}
	err    error
}

func (s testServer) Start() error {
	if s.err != nil {
		return s.err
	}
	<-s.closed
	return http.ErrServerClosed
}

func (s testServer) Shutdown(context.Context) error { close(s.closed); return nil }

func TestRunServicesDrainsWorker(t *testing.T) {
	for _, fail := range []bool{false, true} {
		ctx, cancel := context.WithCancel(t.Context())
		srv := testServer{closed: make(chan struct{})}
		if fail {
			srv.err = errors.New("bind failed")
		} else {
			cancel()
		}
		stopped := make(chan struct{})
		err := runServices(ctx, time.Second, srv, func(ctx context.Context) error {
			<-ctx.Done()
			close(stopped)
			return nil
		})
		cancel()
		if !errors.Is(err, srv.err) {
			t.Fatalf("got %v, want %v", err, srv.err)
		}
		select {
		case <-stopped:
		default:
			t.Fatal("worker outlived dependencies")
		}
	}
}

func TestRunServicesWorkerError(t *testing.T) {
	srv := testServer{closed: make(chan struct{})}
	want := errors.New("worker failed")
	if err := runServices(t.Context(), time.Second, srv, func(context.Context) error { return want }); !errors.Is(err, want) {
		t.Fatal(err)
	}
}
