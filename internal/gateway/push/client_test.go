package push

import (
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestHTTPErrorPreservesStatus(t *testing.T) {
	for _, status := range []int{400, 503} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) }))
			defer server.Close()
			client := New(server.URL, time.Second)
			defer client.CloseIdleConnections()
			err := client.RequestPosition(t.Context(), uuid.New(), uuid.New())
			var responseError *HTTPError
			if !errors.As(err, &responseError) || responseError.StatusCode != status {
				t.Fatalf("error = %v, want HTTP %d", err, status)
			}
		})
	}
}

func TestAcceptedBodyAllowsConnectionReuse(t *testing.T) {
	var connections atomic.Int64
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"status":"accepted"}`))
	}))
	server.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			connections.Add(1)
		}
	}
	server.Start()
	defer server.Close()
	client := New(server.URL, time.Second)
	defer client.CloseIdleConnections()
	for range 2 {
		if err := client.RequestPosition(t.Context(), uuid.New(), uuid.New()); err != nil {
			t.Fatal(err)
		}
	}
	if connections.Load() != 1 {
		t.Fatalf("opened %d connections for two accepted requests", connections.Load())
	}
}
