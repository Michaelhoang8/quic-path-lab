package pathlab

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	quic "github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/qlogwriter"
)

type traceFile struct {
	file     *os.File
	endpoint string
	closed   chan struct{}
	bytes    int
	err      error
}

func (f *traceFile) Write(data []byte) (int, error) {
	if f.bytes+len(data) > 16*1024*1024 {
		f.err = errors.New("qlog_capacity_exceeded")
		return 0, f.err
	}
	n, err := f.file.Write(data)
	f.bytes += n
	if err != nil {
		f.err = err
	}
	return n, err
}
func (f *traceFile) Close() error {
	defer close(f.closed)
	if err := f.file.Sync(); err != nil {
		f.err = err
	}
	return f.file.Close()
}

type Traces struct {
	mu        sync.Mutex
	directory string
	files     []*traceFile
	err       error
}

type TraceRecord struct {
	Endpoint       string         `json:"endpoint"`
	Path           string         `json:"path"`
	SourceSHA256   string         `json:"source_sha256"`
	SHA256         string         `json:"sha256"`
	Events         int            `json:"events"`
	RedactedFields int            `json:"redacted_fields"`
	Counts         map[string]int `json:"event_counts"`
}

func NewTraces(directory string) (*Traces, error) {
	if err := os.MkdirAll(directory, 0700); err != nil {
		return nil, err
	}
	return &Traces{directory: directory}, nil
}

func (t *Traces) Tracer(_ context.Context, isClient bool, id quic.ConnectionID) qlogwriter.Trace {
	t.mu.Lock()
	defer t.mu.Unlock()
	endpoint := "server"
	if isClient {
		endpoint = "client"
	}
	file, err := os.OpenFile(filepath.Join(t.directory, fmt.Sprintf("%s-%02d.raw.sqlog", endpoint, len(t.files)+1)), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		t.err = err
		return nil
	}
	tracked := &traceFile{file: file, endpoint: endpoint, closed: make(chan struct{})}
	t.files = append(t.files, tracked)
	trace := qlogwriter.NewConnectionFileSeq(tracked, isClient, id)
	go trace.Run()
	return trace
}

// Native qlog includes NEW_TOKEN/stateless-reset values. Public derivatives retain
// timing, packet/stream identifiers and lengths while replacing secret fields.
func redact(value any) int {
	count := 0
	switch typed := value.(type) {
	case map[string]any:
		for key, item := range typed {
			if key == "token" || key == "stateless_reset_token" || key == "secret" || key == "key" {
				typed[key] = "[redacted]"
				count++
			} else {
				count += redact(item)
			}
		}
	case []any:
		for _, item := range typed {
			count += redact(item)
		}
	}
	return count
}

func hashBytes(value []byte) string { sum := sha256.Sum256(value); return hex.EncodeToString(sum[:]) }

func (t *Traces) Publish(directory string) ([]TraceRecord, error) {
	t.mu.Lock()
	files := append([]*traceFile{}, t.files...)
	failure := t.err
	t.mu.Unlock()
	if failure != nil {
		return nil, failure
	}
	if err := os.MkdirAll(directory, 0755); err != nil {
		return nil, err
	}
	records := []TraceRecord{}
	for index, file := range files {
		select {
		case <-file.closed:
		case <-time.After(3 * time.Second):
			return nil, errors.New("qlog_did_not_close")
		}
		if file.err != nil {
			return nil, file.err
		}
		raw, err := os.ReadFile(file.file.Name())
		if err != nil {
			return nil, err
		}
		clean := &bytes.Buffer{}
		counts := map[string]int{}
		events, redactions := 0, 0
		for _, part := range bytes.Split(raw, []byte{qlogwriter.RecordSeparator}) {
			if len(bytes.TrimSpace(part)) == 0 {
				continue
			}
			var value map[string]any
			decoder := json.NewDecoder(bytes.NewReader(part))
			decoder.UseNumber()
			if err := decoder.Decode(&value); err != nil {
				return nil, errors.New("qlog_parse_failed")
			}
			redactions += redact(value)
			if name, ok := value["name"].(string); ok {
				counts[name]++
				events++
			}
			clean.WriteByte(qlogwriter.RecordSeparator)
			if err := json.NewEncoder(clean).Encode(value); err != nil {
				return nil, err
			}
		}
		compressed := &bytes.Buffer{}
		writer := gzip.NewWriter(compressed)
		if _, err := writer.Write(clean.Bytes()); err != nil {
			return nil, err
		}
		if err := writer.Close(); err != nil {
			return nil, err
		}
		name := fmt.Sprintf("%s-%02d.sanitized.sqlog.gz", file.endpoint, index+1)
		if err := os.WriteFile(filepath.Join(directory, name), compressed.Bytes(), 0644); err != nil {
			return nil, err
		}
		records = append(records, TraceRecord{Endpoint: file.endpoint, Path: name, SourceSHA256: hashBytes(raw), SHA256: hashBytes(compressed.Bytes()), Events: events, RedactedFields: redactions, Counts: counts})
	}
	return records, nil
}
