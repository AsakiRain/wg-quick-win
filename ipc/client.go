package ipc

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync/atomic"
)

// Dialer 建立一条 IPC 连接。
type Dialer func(ctx context.Context) (io.ReadWriteCloser, error)

// Client 是 IPC 客户端。
type Client struct {
	dialer Dialer
	nextID atomic.Uint64
}

// EventHandler handles streaming progress events before the final response.
type EventHandler func(event LogEvent)

// NewClient 创建客户端。
func NewClient(dialer Dialer) (*Client, error) {
	if dialer == nil {
		return nil, errors.New("dialer is required")
	}
	return &Client{dialer: dialer}, nil
}

// Call 发送请求并返回响应。
func (c *Client) Call(ctx context.Context, req Request) (*Response, error) {
	return c.CallStreaming(ctx, req, nil)
}

// CallStreaming sends a request, streams progress events, and returns the final response.
func (c *Client) CallStreaming(ctx context.Context, req Request, onEvent EventHandler) (*Response, error) {
	if c == nil {
		return nil, errors.New("client is nil")
	}
	if req.Type == RequestUnknown {
		return nil, errors.New("request type is required")
	}
	if req.ID == 0 {
		req.ID = c.nextID.Add(1)
	}

	conn, err := c.dialer(ctx)
	if err != nil {
		return nil, fmt.Errorf("connect failed: %w", err)
	}
	defer conn.Close()

	msg, err := NewRequestMessage(req)
	if err != nil {
		return nil, err
	}
	if err := WriteMessage(conn, msg); err != nil {
		return nil, err
	}

	for {
		respMsg, err := ReadMessage(conn)
		if err != nil {
			return nil, err
		}
		if respMsg.RequestID != req.ID {
			return nil, fmt.Errorf("response request id mismatch: got %d want %d", respMsg.RequestID, req.ID)
		}
		if respMsg.Type == MessageLog {
			event, err := DecodeLogEvent(respMsg)
			if err != nil {
				return nil, err
			}
			if onEvent != nil {
				onEvent(*event)
			}
			continue
		}
		resp, err := DecodeResponse(respMsg)
		if err != nil {
			return nil, err
		}
		if resp.RequestID != req.ID {
			return nil, fmt.Errorf("response request id mismatch: got %d want %d", resp.RequestID, req.ID)
		}
		if !resp.Success {
			return resp, errors.New(resp.Error)
		}
		return resp, nil
	}
}
