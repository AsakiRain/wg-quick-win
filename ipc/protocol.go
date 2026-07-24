package ipc

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"
)

const (
	protocolMagic  uint32 = 0x57575157 // WQWW
	Version        uint16 = 1
	headerSize            = 20
	MaxPayloadSize        = 1 << 20
)

// RequestType 表示 IPC 请求类型。
type RequestType uint16

const (
	RequestUnknown RequestType = iota
	RequestUp
	RequestDown
	RequestStatus
	RequestSync
	RequestDDNSForceUpdate
	RequestServiceInstall
	RequestServiceUninstall
	RequestList
	RequestWG
	RequestVersion
	MessageLog RequestType = 1000
)

// Request 表示 CLI 发给服务的请求。
type Request struct {
	ID        uint64          `json:"id"`
	Type      RequestType     `json:"type"`
	Interface string          `json:"interface,omitempty"`
	Options   json.RawMessage `json:"options,omitempty"`
}

// Response 表示服务返回给 CLI 的响应。
type Response struct {
	RequestID uint64          `json:"request_id"`
	Success   bool            `json:"success"`
	Error     string          `json:"error,omitempty"`
	Data      json.RawMessage `json:"data,omitempty"`
	Timestamp time.Time       `json:"timestamp"`
}

// LogEvent is a streaming progress message emitted before the final response.
type LogEvent struct {
	RequestID uint64    `json:"request_id"`
	Level     string    `json:"level"`
	Message   string    `json:"message"`
	Timestamp time.Time `json:"timestamp"`
}

// Message 是传输层帧。
type Message struct {
	Version   uint16
	Type      RequestType
	RequestID uint64
	Payload   []byte
}

// NewRequestMessage 将请求编码为传输帧。
func NewRequestMessage(req Request) (*Message, error) {
	payload, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("marshal request failed: %w", err)
	}
	return &Message{
		Version:   Version,
		Type:      req.Type,
		RequestID: req.ID,
		Payload:   payload,
	}, nil
}

// NewResponseMessage 将响应编码为传输帧。
func NewResponseMessage(resp Response) (*Message, error) {
	if resp.Timestamp.IsZero() {
		resp.Timestamp = time.Now().UTC()
	}
	payload, err := json.Marshal(resp)
	if err != nil {
		return nil, fmt.Errorf("marshal response failed: %w", err)
	}
	return &Message{
		Version:   Version,
		Type:      RequestUnknown,
		RequestID: resp.RequestID,
		Payload:   payload,
	}, nil
}

// NewLogEventMessage encodes a streaming log/progress event.
func NewLogEventMessage(event LogEvent) (*Message, error) {
	if event.Timestamp.IsZero() {
		event.Timestamp = time.Now().UTC()
	}
	if event.Level == "" {
		event.Level = "info"
	}
	payload, err := json.Marshal(event)
	if err != nil {
		return nil, fmt.Errorf("marshal log event failed: %w", err)
	}
	return &Message{
		Version:   Version,
		Type:      MessageLog,
		RequestID: event.RequestID,
		Payload:   payload,
	}, nil
}

// WriteMessage 写入一个完整 IPC 帧。
func WriteMessage(w io.Writer, msg *Message) error {
	if msg == nil {
		return errors.New("message is required")
	}
	if len(msg.Payload) > MaxPayloadSize {
		return fmt.Errorf("payload too large: %d", len(msg.Payload))
	}

	header := make([]byte, headerSize)
	binary.BigEndian.PutUint32(header[0:4], protocolMagic)
	binary.BigEndian.PutUint16(header[4:6], msg.Version)
	binary.BigEndian.PutUint16(header[6:8], uint16(msg.Type))
	binary.BigEndian.PutUint64(header[8:16], msg.RequestID)
	binary.BigEndian.PutUint32(header[16:20], uint32(len(msg.Payload)))

	if _, err := w.Write(header); err != nil {
		return fmt.Errorf("write header failed: %w", err)
	}
	if len(msg.Payload) == 0 {
		return nil
	}
	if _, err := w.Write(msg.Payload); err != nil {
		return fmt.Errorf("write payload failed: %w", err)
	}
	return nil
}

// ReadMessage 读取并校验一个完整 IPC 帧。
func ReadMessage(r io.Reader) (*Message, error) {
	header := make([]byte, headerSize)
	if _, err := io.ReadFull(r, header); err != nil {
		return nil, fmt.Errorf("read header failed: %w", err)
	}

	if magic := binary.BigEndian.Uint32(header[0:4]); magic != protocolMagic {
		return nil, fmt.Errorf("invalid magic: 0x%x", magic)
	}
	version := binary.BigEndian.Uint16(header[4:6])
	if version != Version {
		return nil, fmt.Errorf("unsupported protocol version: %d", version)
	}

	payloadLen := binary.BigEndian.Uint32(header[16:20])
	if payloadLen > MaxPayloadSize {
		return nil, fmt.Errorf("payload too large: %d", payloadLen)
	}

	payload := make([]byte, payloadLen)
	if payloadLen > 0 {
		if _, err := io.ReadFull(r, payload); err != nil {
			return nil, fmt.Errorf("read payload failed: %w", err)
		}
	}

	return &Message{
		Version:   version,
		Type:      RequestType(binary.BigEndian.Uint16(header[6:8])),
		RequestID: binary.BigEndian.Uint64(header[8:16]),
		Payload:   payload,
	}, nil
}

// DecodeRequest 从帧 payload 解出请求。
func DecodeRequest(msg *Message) (*Request, error) {
	if msg == nil {
		return nil, errors.New("message is required")
	}
	var req Request
	if err := json.Unmarshal(msg.Payload, &req); err != nil {
		return nil, fmt.Errorf("decode request failed: %w", err)
	}
	return &req, nil
}

// DecodeResponse 从帧 payload 解出响应。
func DecodeResponse(msg *Message) (*Response, error) {
	if msg == nil {
		return nil, errors.New("message is required")
	}
	var resp Response
	if err := json.Unmarshal(msg.Payload, &resp); err != nil {
		return nil, fmt.Errorf("decode response failed: %w", err)
	}
	return &resp, nil
}

// DecodeLogEvent decodes a streaming log/progress event.
func DecodeLogEvent(msg *Message) (*LogEvent, error) {
	if msg == nil {
		return nil, errors.New("message is required")
	}
	var event LogEvent
	if err := json.Unmarshal(msg.Payload, &event); err != nil {
		return nil, fmt.Errorf("decode log event failed: %w", err)
	}
	return &event, nil
}
