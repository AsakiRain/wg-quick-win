package ipc

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"
)

func TestRequestMessageRoundTrip(t *testing.T) {
	req := Request{
		ID:        42,
		Type:      RequestUp,
		Interface: "wg0",
	}
	msg, err := NewRequestMessage(req)
	if err != nil {
		t.Fatalf("new request message failed: %v", err)
	}

	var buf bytes.Buffer
	if err := WriteMessage(&buf, msg); err != nil {
		t.Fatalf("write message failed: %v", err)
	}

	gotMsg, err := ReadMessage(&buf)
	if err != nil {
		t.Fatalf("read message failed: %v", err)
	}
	if gotMsg.Type != RequestUp || gotMsg.RequestID != 42 {
		t.Fatalf("unexpected message header: %#v", gotMsg)
	}

	gotReq, err := DecodeRequest(gotMsg)
	if err != nil {
		t.Fatalf("decode request failed: %v", err)
	}
	if gotReq.ID != req.ID || gotReq.Type != req.Type || gotReq.Interface != req.Interface {
		t.Fatalf("request mismatch: %#v", gotReq)
	}
}

func TestResponseMessageRoundTrip(t *testing.T) {
	resp := Response{
		RequestID: 42,
		Success:   true,
	}
	msg, err := NewResponseMessage(resp)
	if err != nil {
		t.Fatalf("new response message failed: %v", err)
	}

	var buf bytes.Buffer
	if err := WriteMessage(&buf, msg); err != nil {
		t.Fatalf("write message failed: %v", err)
	}

	gotMsg, err := ReadMessage(&buf)
	if err != nil {
		t.Fatalf("read message failed: %v", err)
	}
	gotResp, err := DecodeResponse(gotMsg)
	if err != nil {
		t.Fatalf("decode response failed: %v", err)
	}
	if gotResp.RequestID != resp.RequestID || !gotResp.Success || gotResp.Timestamp.IsZero() {
		t.Fatalf("response mismatch: %#v", gotResp)
	}
}

func TestReadMessageValidation(t *testing.T) {
	t.Run("invalid magic", func(t *testing.T) {
		header := make([]byte, headerSize)
		binary.BigEndian.PutUint32(header[0:4], 0xdeadbeef)
		binary.BigEndian.PutUint16(header[4:6], Version)
		if _, err := ReadMessage(bytes.NewReader(header)); err == nil || !strings.Contains(err.Error(), "invalid magic") {
			t.Fatalf("expected invalid magic error, got %v", err)
		}
	})

	t.Run("unsupported version", func(t *testing.T) {
		header := make([]byte, headerSize)
		binary.BigEndian.PutUint32(header[0:4], protocolMagic)
		binary.BigEndian.PutUint16(header[4:6], Version+1)
		if _, err := ReadMessage(bytes.NewReader(header)); err == nil || !strings.Contains(err.Error(), "unsupported protocol version") {
			t.Fatalf("expected version error, got %v", err)
		}
	})

	t.Run("payload too large", func(t *testing.T) {
		header := make([]byte, headerSize)
		binary.BigEndian.PutUint32(header[0:4], protocolMagic)
		binary.BigEndian.PutUint16(header[4:6], Version)
		binary.BigEndian.PutUint32(header[16:20], MaxPayloadSize+1)
		if _, err := ReadMessage(bytes.NewReader(header)); err == nil || !strings.Contains(err.Error(), "payload too large") {
			t.Fatalf("expected payload size error, got %v", err)
		}
	})
}

func TestWriteMessageValidation(t *testing.T) {
	if err := WriteMessage(&bytes.Buffer{}, nil); err == nil {
		t.Fatal("nil message should fail")
	}

	msg := &Message{
		Version: Version,
		Type:    RequestUp,
		Payload: make([]byte, MaxPayloadSize+1),
	}
	if err := WriteMessage(&bytes.Buffer{}, msg); err == nil || !strings.Contains(err.Error(), "payload too large") {
		t.Fatalf("expected payload size error, got %v", err)
	}
}
