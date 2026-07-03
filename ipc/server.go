package ipc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
)

// Handler 处理一个 IPC 请求并返回可 JSON 编码的数据。
type Handler interface {
	Handle(ctx context.Context, req *Request) (any, error)
}

// HandlerFunc 让普通函数可作为 Handler 使用。
type HandlerFunc func(ctx context.Context, req *Request) (any, error)

func (f HandlerFunc) Handle(ctx context.Context, req *Request) (any, error) {
	return f(ctx, req)
}

// ConnValidator validates a newly accepted client connection.
type ConnValidator interface {
	Validate(ctx context.Context, conn io.ReadWriteCloser) error
}

// ConnValidatorFunc lets a function act as a connection validator.
type ConnValidatorFunc func(ctx context.Context, conn io.ReadWriteCloser) error

func (f ConnValidatorFunc) Validate(ctx context.Context, conn io.ReadWriteCloser) error {
	return f(ctx, conn)
}

// Server 在一个 listener 上处理 IPC 请求。
type Server struct {
	listener  net.Listener
	handler   Handler
	validator ConnValidator
}

type eventSinkKey struct{}

type eventSink func(level, message string) error

// EmitLog sends a streaming progress event to clients that support it.
func EmitLog(ctx context.Context, level, message string) {
	if ctx == nil {
		return
	}
	sink, _ := ctx.Value(eventSinkKey{}).(eventSink)
	if sink == nil {
		return
	}
	_ = sink(level, message)
}

// NewServer 创建 IPC server。
func NewServer(listener net.Listener, handler Handler) (*Server, error) {
	return NewServerWithValidator(listener, handler, nil)
}

// NewServerWithValidator 创建带连接验证的 IPC server。
func NewServerWithValidator(listener net.Listener, handler Handler, validator ConnValidator) (*Server, error) {
	if listener == nil {
		return nil, errors.New("listener is required")
	}
	if handler == nil {
		return nil, errors.New("handler is required")
	}
	return &Server{listener: listener, handler: handler, validator: validator}, nil
}

// Serve 接受连接，直到 listener 关闭或 context 取消。
func (s *Server) Serve(ctx context.Context) error {
	if s == nil {
		return errors.New("server is nil")
	}

	var wg sync.WaitGroup
	defer wg.Wait()

	errCh := make(chan error, 1)
	go func() {
		<-ctx.Done()
		_ = s.listener.Close()
	}()

	for {
		conn, err := s.listener.Accept()
		if err != nil {
			select {
			case <-ctx.Done():
				return nil
			default:
			}
			errCh <- err
			return <-errCh
		}

		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = s.HandleConn(ctx, conn)
		}()
	}
}

// HandleConn 处理单个连接上的一个请求。
func (s *Server) HandleConn(ctx context.Context, conn io.ReadWriteCloser) error {
	if s == nil {
		return errors.New("server is nil")
	}
	if conn == nil {
		return errors.New("connection is required")
	}
	defer conn.Close()

	if s.validator != nil {
		if err := s.validator.Validate(ctx, conn); err != nil {
			return err
		}
	}

	msg, err := ReadMessage(conn)
	if err != nil {
		return err
	}
	req, err := DecodeRequest(msg)
	if err != nil {
		return writeErrorResponse(conn, msg.RequestID, err)
	}
	if req.ID == 0 {
		req.ID = msg.RequestID
	}
	if msg.Type != RequestUnknown && msg.Type != req.Type {
		return writeErrorResponse(conn, req.ID, fmt.Errorf("request type mismatch"))
	}

	var writeMu sync.Mutex
	streamCtx := context.WithValue(ctx, eventSinkKey{}, eventSink(func(level, message string) error {
		msg, err := NewLogEventMessage(LogEvent{
			RequestID: req.ID,
			Level:     level,
			Message:   message,
		})
		if err != nil {
			return err
		}
		writeMu.Lock()
		defer writeMu.Unlock()
		return WriteMessage(conn, msg)
	}))

	data, err := s.handler.Handle(streamCtx, req)
	if err != nil {
		EmitLog(streamCtx, "error", "request failed: "+err.Error())
		writeMu.Lock()
		defer writeMu.Unlock()
		return writeErrorResponse(conn, req.ID, err)
	}

	var raw json.RawMessage
	if data != nil {
		raw, err = json.Marshal(data)
		if err != nil {
			writeMu.Lock()
			defer writeMu.Unlock()
			return writeErrorResponse(conn, req.ID, fmt.Errorf("marshal response data failed: %w", err))
		}
	}
	respMsg, err := NewResponseMessage(Response{
		RequestID: req.ID,
		Success:   true,
		Data:      raw,
	})
	if err != nil {
		return err
	}
	writeMu.Lock()
	defer writeMu.Unlock()
	return WriteMessage(conn, respMsg)
}

func writeErrorResponse(w io.Writer, requestID uint64, err error) error {
	respMsg, msgErr := NewResponseMessage(Response{
		RequestID: requestID,
		Success:   false,
		Error:     err.Error(),
	})
	if msgErr != nil {
		return msgErr
	}
	return WriteMessage(w, respMsg)
}
