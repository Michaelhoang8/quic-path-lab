package pathlab

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	quic "github.com/quic-go/quic-go"
)

func TestStrictRequestObjects(t *testing.T) {
	invalid := []string{
		`null`, `[]`, `{"fixture":1,"fixture":2}`, `{"fixture":1,"unknown":true}`,
		`{"fixture":1} {}`, `{"fixture":1}garbage`, `{"fixture":"1"}`, `{"fixture":`,
		`{"Fixture":1}`, `{"fixture":1,"Fixture":2}`,
	}
	for _, raw := range invalid {
		var request transferRequest
		if StrictObject([]byte(raw), &request) == nil {
			t.Errorf("accepted %s", raw)
		}
	}
	var request transferRequest
	if err := StrictObject([]byte("{\"version\":1,\"fixture\":2,\"bytes\":262144}\n"), &request); err != nil || request.Fixture != 2 {
		t.Fatal(err, request)
	}
}

func TestMalformedRequestsResetActualStream(t *testing.T) {
	certs, err := NewCertificates()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	listener, err := quic.ListenAddr("127.0.0.1:0", certs.Server, &quic.Config{MaxIncomingStreams: 10})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	client, err := quic.DialAddr(ctx, listener.Addr().String(), certs.Client, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.CloseWithError(0, "test_complete")
	server, err := listener.Accept(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer server.CloseWithError(0, "test_complete")
	invalid := []string{
		"{}\n", "{\"version\":1,\"fixture\":1,\"bytes\":262144,\"fixture\":2}\n",
		"{\"version\":1,\"fixture\":1,\"bytes\":262144}\nextra",
		strings.Repeat("x", 1025) + "\n", "{\"version\":1,\"fixture\":1,\"bytes\":999999999}\n",
	}
	for _, raw := range invalid {
		stream, err := client.OpenStreamSync(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := stream.Write([]byte(raw)); err != nil {
			t.Fatal(err)
		}
		stream.Close()
		peer, err := server.AcceptStream(ctx)
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan struct{})
		go func() { serveStream(ctx, peer, NewJournal()); close(done) }()
		stream.SetReadDeadline(time.Now().Add(time.Second))
		_, err = stream.Read(make([]byte, 1))
		var failure *quic.StreamError
		if !errors.As(err, &failure) || !failure.Remote || failure.ErrorCode != 0x43 {
			t.Fatalf("malformed frame did not reset peer: %v", err)
		}
		<-done
	}
}

func TestJournalConcurrentOrderingAndBound(t *testing.T) {
	journal := NewJournal()
	var workers sync.WaitGroup
	for i := 0; i < 8; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for j := 0; j < 100; j++ {
				journal.Add(Event{Kind: "test"})
			}
		}()
	}
	workers.Wait()
	events := journal.Snapshot()
	for i, event := range events {
		if event.Sequence != i+1 || (i > 0 && event.AtMS < events[i-1].AtMS) {
			t.Fatal("journal ordering lost")
		}
	}
	events[0].Kind = "mutated"
	if journal.Snapshot()[0].Kind != "test" {
		t.Fatal("snapshot aliases state")
	}
	destination := filepath.Join(t.TempDir(), "events.jsonl")
	if err := journal.Save(destination); err != nil {
		t.Fatal(err)
	}
	if err := journal.Save(destination); err == nil {
		t.Fatal("immutable journal overwritten")
	}
	for i := 0; i < 50000; i++ {
		journal.Add(Event{Kind: "overflow"})
	}
	if err := journal.Save(filepath.Join(t.TempDir(), "overflow.jsonl")); err == nil {
		t.Fatal("truncated audit accepted")
	}
}

func TestQlogPublicationRedactsNestedCredentials(t *testing.T) {
	traces, err := NewTraces(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.CreateTemp(traces.directory, "trace")
	if err != nil {
		t.Fatal(err)
	}
	tracked := &traceFile{file: file, endpoint: "client", closed: make(chan struct{})}
	traces.files = append(traces.files, tracked)
	raw := []byte("\x1e{\"qlog_version\":\"0.3\"}\n\x1e{\"name\":\"transport:packet_sent\",\"data\":{\"frames\":[{\"token\":\"DO_NOT_PUBLISH\",\"stateless_reset_token\":\"ALSO_PRIVATE\",\"stream_id\":0}],\"key\":\"PRIVATE\"}}\n")
	tracked.Write(raw)
	tracked.Close()
	destination := t.TempDir()
	records, err := traces.Publish(destination)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 1 || records[0].Events != 1 || records[0].RedactedFields != 3 {
		t.Fatal(records)
	}
	compressed, _ := os.ReadFile(filepath.Join(destination, records[0].Path))
	reader, err := gzip.NewReader(bytes.NewReader(compressed))
	if err != nil {
		t.Fatal(err)
	}
	clean, _ := io.ReadAll(reader)
	reader.Close()
	if bytes.Contains(clean, []byte("PRIVATE")) || bytes.Contains(clean, []byte("DO_NOT_PUBLISH")) {
		t.Fatal("credential leaked")
	}
	if !bytes.Contains(clean, []byte(`"stream_id":0`)) || records[0].SHA256 != hashBytes(compressed) || records[0].SourceSHA256 != hashBytes(raw) {
		t.Fatal("trace evidence lost")
	}
}

func TestQlogCapacityFailureCannotPublish(t *testing.T) {
	traces, _ := NewTraces(t.TempDir())
	file, _ := os.CreateTemp(traces.directory, "trace")
	tracked := &traceFile{file: file, endpoint: "client", closed: make(chan struct{})}
	traces.files = append(traces.files, tracked)
	if _, err := tracked.Write(make([]byte, 16*1024*1024+1)); err == nil {
		t.Fatal("unbounded qlog")
	}
	tracked.Close()
	if _, err := traces.Publish(t.TempDir()); err == nil {
		t.Fatal("partial trace published")
	}
}

func TestParentCancellationReturnsAndClosesRun(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	root := t.TempDir()
	journal := NewJournal()
	profile, _ := FindProfile("blackhole")
	done := make(chan error, 1)
	go func() {
		_, err := Run(ctx, profile, filepath.Join(root, "private"), filepath.Join(root, "public"), journal)
		done <- err
	}()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		armed := false
		for _, event := range journal.Snapshot() {
			armed = armed || event.Kind == "faults_armed"
		}
		if armed {
			break
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(4 * time.Second):
		t.Fatal("cancelled run leaked workers")
	}
	before := len(journal.Snapshot())
	time.Sleep(30 * time.Millisecond)
	if len(journal.Snapshot()) != before {
		t.Fatal("closed run still writes events")
	}
}

func TestStreamZeroSurvivesJSONSerialization(t *testing.T) {
	raw, _ := json.Marshal(Event{Kind: "client_progress", Stream: 0})
	if !bytes.Contains(raw, []byte(`"stream":0`)) {
		t.Fatal("stream zero missing")
	}
}
