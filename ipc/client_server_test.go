package ipc

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"testing"
)

func TestClientServerCall(t *testing.T) {
	server, err := NewServer(nilListener{}, HandlerFunc(func(ctx context.Context, req *Request) (any, error) {
		if req.Type != RequestStatus || req.Interface != "wg0" {
			t.Fatalf("unexpected request: %#v", req)
		}
		return map[string]string{"state": "running"}, nil
	}))
	if err != nil {
		t.Fatalf("new server failed: %v", err)
	}

	client, err := NewClient(pipeDialer(t, server))
	if err != nil {
		t.Fatalf("new client failed: %v", err)
	}

	resp, err := client.Call(context.Background(), Request{Type: RequestStatus, Interface: "wg0"})
	if err != nil {
		t.Fatalf("call failed: %v", err)
	}

	var data map[string]string
	if err := json.Unmarshal(resp.Data, &data); err != nil {
		t.Fatalf("decode response data failed: %v", err)
	}
	if data["state"] != "running" {
		t.Fatalf("unexpected response data: %#v", data)
	}
}

func TestClientServerErrorResponse(t *testing.T) {
	server, err := NewServer(nilListener{}, HandlerFunc(func(ctx context.Context, req *Request) (any, error) {
		return nil, errors.New("boom")
	}))
	if err != nil {
		t.Fatalf("new server failed: %v", err)
	}

	client, err := NewClient(pipeDialer(t, server))
	if err != nil {
		t.Fatalf("new client failed: %v", err)
	}

	resp, err := client.Call(context.Background(), Request{Type: RequestDown, Interface: "wg0"})
	if err == nil {
		t.Fatal("server error should be returned")
	}
	if resp == nil || resp.Success || resp.Error != "boom" {
		t.Fatalf("unexpected error response: %#v", resp)
	}
}

func TestServerValidatorRejectsConnection(t *testing.T) {
	called := false
	server, err := NewServerWithValidator(
		nilListener{},
		HandlerFunc(func(ctx context.Context, req *Request) (any, error) {
			called = true
			return nil, nil
		}),
		ConnValidatorFunc(func(ctx context.Context, conn io.ReadWriteCloser) error {
			return errors.New("access denied")
		}),
	)
	if err != nil {
		t.Fatalf("new server failed: %v", err)
	}

	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()

	errCh := make(chan error, 1)
	go func() {
		errCh <- server.HandleConn(context.Background(), serverConn)
	}()

	if err := <-errCh; err == nil || err.Error() != "access denied" {
		t.Fatalf("expected access denied, got %v", err)
	}
	if called {
		t.Fatal("handler should not run after validator rejection")
	}
}

func TestClientValidation(t *testing.T) {
	if _, err := NewClient(nil); err == nil {
		t.Fatal("nil dialer should fail")
	}

	client, err := NewClient(func(ctx context.Context) (io.ReadWriteCloser, error) {
		return nil, errors.New("nope")
	})
	if err != nil {
		t.Fatalf("new client failed: %v", err)
	}
	if _, err := client.Call(context.Background(), Request{}); err == nil {
		t.Fatal("unknown request should fail")
	}
}

func pipeDialer(t *testing.T, server *Server) Dialer {
	t.Helper()
	return func(ctx context.Context) (io.ReadWriteCloser, error) {
		clientConn, serverConn := net.Pipe()
		go func() {
			_ = server.HandleConn(ctx, serverConn)
		}()
		return clientConn, nil
	}
}

type nilListener struct{}

func (nilListener) Accept() (net.Conn, error) { return nil, errors.New("not used") }
func (nilListener) Close() error              { return nil }
func (nilListener) Addr() net.Addr            { return nil }
