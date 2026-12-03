package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestAppServerCallStopsPromptlyWhenRecoveryIsCancelled(t *testing.T) {
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	requestSeen := make(chan struct{})
	server := newTestLoopbackServer(t, http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		connection, err := upgrader.Upgrade(response, request, nil)
		if err != nil {
			return
		}
		defer connection.Close()
		for {
			var message map[string]json.RawMessage
			if err := connection.ReadJSON(&message); err != nil {
				return
			}
			var method string
			_ = json.Unmarshal(message["method"], &method)
			if method == "initialize" {
				_ = connection.WriteJSON(map[string]any{
					"jsonrpc": "2.0", "id": json.RawMessage(message["id"]), "result": map[string]any{},
				})
				continue
			}
			if method == "hang" {
				close(requestSeen)
				for {
					if _, _, err := connection.ReadMessage(); err != nil {
						return
					}
				}
			}
			if method == "already-cancelled" {
				_ = connection.WriteJSON(map[string]any{
					"jsonrpc": "2.0", "id": json.RawMessage(message["id"]), "result": map[string]any{},
				})
			}
		}
	}))
	defer server.Close()
	client, err := dialAppServerRPC(context.Background(), "ws"+strings.TrimPrefix(server.URL, "http"))
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	alreadyCancelled, cancelBeforeCall := context.WithCancel(context.Background())
	cancelBeforeCall()
	if err := client.Call(alreadyCancelled, "already-cancelled", nil, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("pre-cancelled call returned %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- client.Call(ctx, "hang", map[string]any{}, nil) }()
	select {
	case <-requestSeen:
	case err := <-done:
		t.Fatalf("call returned before cancellation: %v", err)
	case <-time.After(2 * time.Second):
		t.Fatal("hanging app-server request was not received")
	}
	cancelledAt := time.Now()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled call returned %v", err)
		}
		if time.Since(cancelledAt) > time.Second {
			t.Fatal("cancelled app-server call did not stop promptly")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cancelled app-server call remained blocked")
	}
}

// Keep test listeners and the app-server's 256-port fallback search away
// from the installed service's port, including when that service is stopped.
func newTestLoopbackListener(t *testing.T) net.Listener {
	t.Helper()
	var err error
	for range 32 {
		addr := fmt.Sprintf("127.0.0.1:%d", 20000+rand.IntN(20000))
		var listener net.Listener
		listener, err = net.Listen("tcp4", addr)
		if err == nil {
			return listener
		}
	}
	t.Fatalf("could not bind an isolated test port: %v", err)
	return nil
}

func newTestLoopbackServer(t *testing.T, handler http.Handler) *httptest.Server {
	t.Helper()
	server := &httptest.Server{
		Listener: newTestLoopbackListener(t),
		Config:   &http.Server{Handler: handler},
	}
	server.Start()
	return server
}
