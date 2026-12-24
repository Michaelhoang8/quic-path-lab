package pathlab

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"time"

	quic "github.com/quic-go/quic-go"
)

const cancelCode quic.StreamErrorCode = 0x42

// StrictObject rejects duplicate/unknown keys and trailing JSON. Our protocol and
// control API accept small flat objects, never a second request in the same frame.
func StrictObject(raw []byte, target any) error {
	shape := reflect.TypeOf(target)
	if shape.Kind() != reflect.Pointer || shape.Elem().Kind() != reflect.Struct {
		return errors.New("struct_target_required")
	}
	allowed := map[string]bool{}
	for _, field := range reflect.VisibleFields(shape.Elem()) {
		allowed[field.Tag.Get("json")] = true
	}
	var fields map[string]json.RawMessage
	decoder := json.NewDecoder(bytes.NewReader(raw))
	token, err := decoder.Token()
	if err != nil || token != json.Delim('{') {
		return errors.New("object_required")
	}
	fields = make(map[string]json.RawMessage)
	for decoder.More() {
		name, err := decoder.Token()
		if err != nil {
			return err
		}
		key, ok := name.(string)
		if !ok {
			return errors.New("invalid_key")
		}
		if !allowed[key] {
			return errors.New("unknown_key")
		}
		if _, exists := fields[key]; exists {
			return errors.New("duplicate_key")
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return err
		}
		fields[key] = value
	}
	if _, err := decoder.Token(); err != nil {
		return err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return errors.New("trailing_content")
	}
	decoder = json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	return decoder.Decode(target)
}

type transferRequest struct {
	Version int `json:"version"`
	Fixture int `json:"fixture"`
	Bytes   int `json:"bytes"`
}

type StreamResult struct {
	Fixture        int     `json:"fixture"`
	Stream         int64   `json:"stream_id"`
	ExpectedBytes  int     `json:"expected_bytes"`
	ReceivedBytes  int     `json:"received_bytes"`
	ExpectedSHA256 string  `json:"expected_sha256"`
	SHA256         string  `json:"sha256"`
	Complete       bool    `json:"complete"`
	Cancelled      bool    `json:"cancelled"`
	Error          string  `json:"error,omitempty"`
	DurationMS     float64 `json:"duration_ms"`
}

// FixtureByte is a public repeatable byte pattern, not encryption or real traffic.
func FixtureByte(fixture, offset int) byte { return byte((offset*31 + fixture*17) % 251) }
func fixtureData(fixture, length int) []byte {
	data := make([]byte, length)
	for i := range data {
		data[i] = FixtureByte(fixture, i)
	}
	return data
}

func errorKind(err error) string {
	if err == nil {
		return ""
	}
	var idle *quic.IdleTimeoutError
	var handshake *quic.HandshakeTimeoutError
	var stream *quic.StreamError
	switch {
	case errors.As(err, &idle):
		return "idle_timeout"
	case errors.As(err, &handshake):
		return "handshake_timeout"
	case errors.As(err, &stream):
		return "stream_cancelled"
	case errors.Is(err, context.DeadlineExceeded):
		return "deadline_exceeded"
	case errors.Is(err, context.Canceled):
		return "context_cancelled"
	default:
		return "transport_error"
	}
}

func serveStream(ctx context.Context, stream *quic.Stream, journal *Journal) {
	defer stream.Close()
	stream.SetReadDeadline(time.Now().Add(2 * time.Second))
	reader := bufio.NewReaderSize(stream, 1025)
	line, err := reader.ReadSlice('\n')
	if err != nil || len(line) > 1024 {
		stream.CancelRead(0x43)
		stream.CancelWrite(0x43)
		return
	}
	var request transferRequest
	if StrictObject(line, &request) != nil || request.Version != 1 || request.Fixture < 1 || request.Fixture > 3 || request.Bytes != StreamBytes {
		stream.CancelRead(0x43)
		stream.CancelWrite(0x43)
		return
	}
	// The request is one line followed by FIN; no ambiguous trailing request frames.
	if _, err := reader.ReadByte(); err != io.EOF {
		stream.CancelRead(0x43)
		stream.CancelWrite(0x43)
		return
	}
	journal.Add(Event{Kind: "server_stream_started", Stream: int64(stream.StreamID()), TotalBytes: request.Bytes})
	data := fixtureData(request.Fixture, request.Bytes)
	for offset := 0; offset < len(data); offset += ChunkBytes {
		select {
		case <-ctx.Done():
			stream.CancelWrite(cancelCode)
			return
		default:
		}
		end := min(offset+ChunkBytes, len(data))
		if _, err := stream.Write(data[offset:end]); err != nil {
			journal.Add(Event{Kind: "server_stream_stopped", Stream: int64(stream.StreamID()), Reason: errorKind(err), TotalBytes: offset})
			return
		}
		// Deliberate 3ms application pacing makes interruption/recovery visible.
		// Goodput in this fixture is not an estimate of maximum link bandwidth.
		timer := time.NewTimer(3 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			stream.CancelWrite(cancelCode)
			return
		case <-timer.C:
		}
	}
	journal.Add(Event{Kind: "server_stream_finished", Stream: int64(stream.StreamID()), TotalBytes: len(data)})
}

func receiveStream(ctx context.Context, connection *quic.Conn, fixture int, cancel bool, journal *Journal) StreamResult {
	started := time.Now()
	expected := fixtureData(fixture, StreamBytes)
	result := StreamResult{Fixture: fixture, ExpectedBytes: StreamBytes, ExpectedSHA256: hashBytes(expected)}
	stream, err := connection.OpenStreamSync(ctx)
	if err != nil {
		result.Error = errorKind(err)
		result.DurationMS = milliseconds(time.Since(started))
		return result
	}
	result.Stream = int64(stream.StreamID())
	defer stream.CancelRead(cancelCode)
	journal.Add(Event{Kind: "client_stream_started", Stream: result.Stream, TotalBytes: StreamBytes})
	request, _ := json.Marshal(transferRequest{Version: 1, Fixture: fixture, Bytes: StreamBytes})
	if _, err = stream.Write(append(request, '\n')); err != nil {
		result.Error = errorKind(err)
		result.DurationMS = milliseconds(time.Since(started))
		return result
	}
	if err = stream.Close(); err != nil {
		result.Error = errorKind(err)
		result.DurationMS = milliseconds(time.Since(started))
		return result
	}
	stream.SetReadDeadline(time.Now().Add(6 * time.Second))
	hasher := sha256.New()
	buffer := make([]byte, 8192)
	for {
		n, readErr := stream.Read(buffer)
		if n > 0 {
			hasher.Write(buffer[:n])
			result.ReceivedBytes += n
			journal.Add(Event{Kind: "client_progress", Stream: result.Stream, Bytes: n, TotalBytes: result.ReceivedBytes})
		}
		if cancel && result.ReceivedBytes >= 32768 {
			stream.CancelRead(cancelCode)
			result.Cancelled = true
			result.Error = "local_stream_cancel"
			journal.Add(Event{Kind: "client_stream_cancelled", Stream: result.Stream, TotalBytes: result.ReceivedBytes})
			break
		}
		if result.ReceivedBytes > StreamBytes {
			stream.CancelRead(0x43)
			result.Error = "excess_payload"
			break
		}
		if readErr == io.EOF {
			result.Complete = result.ReceivedBytes == StreamBytes
			break
		}
		if readErr != nil {
			result.Error = errorKind(readErr)
			break
		}
	}
	result.SHA256 = hex.EncodeToString(hasher.Sum(nil))
	if result.Complete && result.SHA256 != result.ExpectedSHA256 {
		result.Complete = false
		result.Error = "integrity_mismatch"
	}
	result.DurationMS = milliseconds(time.Since(started))
	journal.Add(Event{Kind: "client_stream_finished", Stream: result.Stream, TotalBytes: result.ReceivedBytes, Reason: result.Error, SHA256: result.SHA256})
	return result
}
