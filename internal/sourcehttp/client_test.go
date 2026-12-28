package sourcehttp

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestBoundedRead(t *testing.T) {
	for _, endpoint := range []string{"", "localhost:8080", "file:///tmp/x", "http://user:pass@source", "http://source/?key=value", "http://source:65536"} {
		if _, err := New(endpoint); err == nil {
			t.Errorf("accepted endpoint %q", endpoint)
		}
	}
	canceled := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/large":
			chunk := strings.Repeat("x", 1<<20)
			for i := 0; i < 17; i++ {
				if _, err := io.WriteString(w, chunk); err != nil {
					return
				}
			}
		case "/redirect":
			http.Redirect(w, r, "/large", http.StatusFound)
		case "/wait":
			w.WriteHeader(http.StatusOK)
			w.(http.Flusher).Flush()
			select {
			case <-r.Context().Done():
				close(canceled)
			case <-time.After(5 * time.Second):
			}
		}
	}))
	defer server.Close()
	client, err := New(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	for path, want := range map[string]codes.Code{"large": codes.ResourceExhausted, "redirect": codes.Unavailable} {
		data, err := client.Get(t.Context(), path, nil)
		if data != nil || status.Code(err) != want {
			t.Errorf("%s: got %d bytes, %v", path, len(data), err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer cancel()
	_, err = client.Get(ctx, "wait", nil)
	if status.Code(err) != codes.DeadlineExceeded {
		t.Fatalf("expected deadline, got %v", err)
	}
	select {
	case <-canceled:
	case <-time.After(3 * time.Second):
		t.Fatal("cancellation did not reach HTTP handler")
	}
}
