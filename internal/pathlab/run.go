package pathlab

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"sync"
	"time"

	quic "github.com/quic-go/quic-go"
)

type NetworkStats struct {
	Ingress          int            `json:"ingress_datagrams"`
	Forwarded        int            `json:"forwarded_datagrams"`
	Dropped          int            `json:"dropped_datagrams"`
	DropReasons      map[string]int `json:"drop_reasons"`
	Reordered        int            `json:"forward_order_inversions"`
	MedianDelayMS    float64        `json:"median_proxy_delay_ms"`
	P95DelayMS       float64        `json:"p95_proxy_delay_ms"`
	MaxProgressGapMS float64        `json:"maximum_progress_gap_ms"`
}

type Result struct {
	SchemaVersion       int               `json:"schema_version"`
	ID                  string            `json:"id"`
	StartedUTC          time.Time         `json:"started_utc"`
	Profile             Profile           `json:"profile"`
	Environment         map[string]string `json:"environment"`
	HandshakeMS         float64           `json:"handshake_ms"`
	DurationMS          float64           `json:"duration_ms"`
	TLSVersion          string            `json:"tls_version"`
	CertificateVerified bool              `json:"certificate_verified"`
	LeafSHA256          string            `json:"leaf_sha256"`
	RootSHA256          string            `json:"root_sha256"`
	Streams             []StreamResult    `json:"streams"`
	Network             NetworkStats      `json:"network"`
	Traces              []TraceRecord     `json:"traces"`
	EventPath           string            `json:"event_path"`
	EventSHA256         string            `json:"event_sha256"`
	Assertions          map[string]bool   `json:"assertions"`
	Passed              bool              `json:"passed"`
	Scope               string            `json:"scope"`
}

func NewRunID(profile string) string {
	value := make([]byte, 6)
	if _, err := rand.Read(value); err != nil {
		panic(err)
	}
	return profile + "-" + time.Now().UTC().Format("20060102T150405") + "-" + hex.EncodeToString(value)
}

func config(traces *Traces) *quic.Config {
	return &quic.Config{Versions: []quic.Version{quic.Version1}, HandshakeIdleTimeout: time.Second, MaxIdleTimeout: 1200 * time.Millisecond, MaxIncomingStreams: 3, MaxIncomingUniStreams: -1, InitialPacketSize: 1280, DisablePathMTUDiscovery: true, InitialStreamReceiveWindow: 64 * 1024, MaxStreamReceiveWindow: 64 * 1024, InitialConnectionReceiveWindow: 256 * 1024, MaxConnectionReceiveWindow: 256 * 1024, Tracer: traces.Tracer}
}

func listenUDP() (*net.UDPConn, error) {
	return net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
}

// Run performs a real connection and three stream transfers. Every listener,
// transport, stream worker and proxy belongs to this run and is closed on exit.
func Run(parent context.Context, profile Profile, privateDirectory, publicDirectory string, journal *Journal) (Result, error) {
	canonical, profileErr := FindProfile(profile.ID)
	if profileErr != nil || canonical != profile {
		return Result{}, errors.New("unknown_profile_configuration")
	}
	if journal == nil {
		journal = NewJournal()
	}
	ctx, cancel := context.WithTimeout(parent, 7*time.Second)
	defer cancel()
	if err := os.MkdirAll(publicDirectory, 0755); err != nil {
		return Result{}, err
	}
	traces, err := NewTraces(filepath.Join(privateDirectory, "raw-qlog"))
	if err != nil {
		return Result{}, err
	}
	certs, err := NewCertificates()
	if err != nil {
		return Result{}, err
	}
	serverSocket, err := listenUDP()
	if err != nil {
		return Result{}, err
	}
	defer serverSocket.Close()
	serverTransport := &quic.Transport{Conn: serverSocket, ConnectionIDLength: 8}
	defer serverTransport.Close()
	listener, err := serverTransport.Listen(certs.Server, config(traces))
	if err != nil {
		return Result{}, err
	}
	defer listener.Close()
	proxy, err := StartProxy(ctx, serverSocket.LocalAddr().(*net.UDPAddr), profile, journal)
	if err != nil {
		return Result{}, err
	}
	defer proxy.Close()
	clientSocket, err := listenUDP()
	if err != nil {
		return Result{}, err
	}
	defer clientSocket.Close()
	clientTransport := &quic.Transport{Conn: clientSocket, ConnectionIDLength: 8}
	defer clientTransport.Close()
	accepted := make(chan *quic.Conn, 1)
	acceptError := make(chan error, 1)
	go func() {
		connection, err := listener.Accept(ctx)
		if err != nil {
			acceptError <- err
		} else {
			accepted <- connection
		}
	}()
	started := time.Now()
	journal.Add(Event{Kind: "handshake_started"})
	client, err := clientTransport.Dial(ctx, proxy.Address(), certs.Client, config(traces))
	if err != nil {
		return Result{}, err
	}
	defer client.CloseWithError(0, "local_run_finished")
	var server *quic.Conn
	select {
	case server = <-accepted:
	case err := <-acceptError:
		return Result{}, err
	case <-ctx.Done():
		return Result{}, ctx.Err()
	}
	defer server.CloseWithError(0, "local_run_finished")
	state := client.ConnectionState()
	verified := len(state.TLS.VerifiedChains) > 0 && state.TLS.Version == tls.VersionTLS13 && state.TLS.NegotiatedProtocol == ALPN && hashBytes(state.TLS.PeerCertificates[0].Raw) == certs.LeafSHA256
	journal.Add(Event{Kind: "handshake_authenticated", Reason: "verified_chain_name_ALPN_TLS13"})
	result := Result{SchemaVersion: 1, ID: filepath.Base(publicDirectory), StartedUTC: journal.start.UTC(), Profile: profile, Environment: map[string]string{"go": runtime.Version(), "os": runtime.GOOS, "arch": runtime.GOARCH, "quic_go": "v0.66.0"}, HandshakeMS: milliseconds(time.Since(started)), TLSVersion: "1.3", CertificateVerified: verified, LeafSHA256: certs.LeafSHA256, RootSHA256: certs.RootSHA256, Scope: "Real loopback QUIC v1. Deterministic byte fixtures; three 256KiB streams, 4KiB writes paced at 3 ms. Proxy faults arm after authentication. No production bandwidth, NAT, WireGuard or internet-path claim."}
	var serverWorkers sync.WaitGroup
	serverWorkers.Add(1)
	go func() {
		defer serverWorkers.Done()
		for {
			stream, err := server.AcceptStream(ctx)
			if err != nil {
				return
			}
			serverWorkers.Add(1)
			go func() { defer serverWorkers.Done(); serveStream(ctx, stream, journal) }()
		}
	}()
	proxy.Arm()
	results := make(chan StreamResult, 3)
	for fixture := 1; fixture <= 3; fixture++ {
		go func() { results <- receiveStream(ctx, client, fixture, profile.CancelStream && fixture == 1, journal) }()
	}
	for i := 0; i < 3; i++ {
		select {
		case stream := <-results:
			result.Streams = append(result.Streams, stream)
		case <-ctx.Done():
			client.CloseWithError(0x44, "run_cancelled")
			stream := <-results
			result.Streams = append(result.Streams, stream)
		}
	}
	result.DurationMS = milliseconds(time.Since(journal.start))
	client.CloseWithError(0, "received_payloads_checked")
	server.CloseWithError(0, "local_run_finished")
	listener.Close()
	serverWorkers.Wait()
	clientTransport.Close()
	serverTransport.Close()
	proxy.Close()
	result.Traces, err = traces.Publish(filepath.Join(publicDirectory, "traces"))
	if err != nil {
		return Result{}, err
	}
	sort.Slice(result.Streams, func(i, j int) bool { return result.Streams[i].Fixture < result.Streams[j].Fixture })
	result.Network = Summarize(journal.Snapshot())
	result.Assertions = evaluate(result)
	result.Passed = true
	for _, passed := range result.Assertions {
		if !passed {
			result.Passed = false
		}
	}
	journal.Add(Event{Kind: "run_finished", Reason: profile.ID})
	result.EventPath = "events.jsonl"
	if err := journal.Save(filepath.Join(publicDirectory, result.EventPath)); err != nil {
		return Result{}, err
	}
	raw, err := os.ReadFile(filepath.Join(publicDirectory, result.EventPath))
	if err != nil {
		return Result{}, err
	}
	result.EventSHA256 = hashBytes(raw)
	encoded, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return Result{}, err
	}
	if err := os.WriteFile(filepath.Join(publicDirectory, "result.json"), append(encoded, '\n'), 0644); err != nil {
		return Result{}, err
	}
	return result, nil
}

func Summarize(events []Event) NetworkStats {
	stats := NetworkStats{DropReasons: map[string]int{}}
	delays := []float64{}
	latest := map[string]int64{}
	progress := map[int64]float64{}
	for _, event := range events {
		switch event.Kind {
		case "ingress":
			stats.Ingress++
		case "drop":
			stats.Dropped++
			stats.DropReasons[event.Reason]++
		case "forwarded":
			stats.Forwarded++
			delays = append(delays, event.DelayMS)
			if event.Ordinal < latest[event.Direction] {
				stats.Reordered++
			}
			latest[event.Direction] = max(latest[event.Direction], event.Ordinal)
		case "client_progress":
			if previous, ok := progress[event.Stream]; ok {
				stats.MaxProgressGapMS = max(stats.MaxProgressGapMS, event.AtMS-previous)
			}
			progress[event.Stream] = event.AtMS
		}
	}
	sort.Float64s(delays)
	if len(delays) > 0 {
		stats.MedianDelayMS = quantile(delays, .5)
		stats.P95DelayMS = quantile(delays, .95)
	}
	return stats
}

func quantile(sorted []float64, fraction float64) float64 {
	position := float64(len(sorted)-1) * fraction
	lower := int(position)
	upper := min(lower+1, len(sorted)-1)
	return sorted[lower] + (sorted[upper]-sorted[lower])*(position-float64(lower))
}

func evaluate(result Result) map[string]bool {
	complete, cancelled, idle := 0, 0, 0
	for _, stream := range result.Streams {
		if stream.Complete {
			complete++
		}
		if stream.Cancelled {
			cancelled++
		}
		if stream.Error == "idle_timeout" {
			idle++
		}
	}
	checks := map[string]bool{"certificate_chain_name_and_ALPN_verified": result.CertificateVerified, "all_ingress_datagrams_accounted": result.Network.Ingress == result.Network.Forwarded+result.Network.Dropped, "no_proxy_capacity_loss": result.Network.DropReasons["scheduler_capacity"] == 0 && result.Network.DropReasons["ingress_capacity"] == 0, "three_stream_results": len(result.Streams) == 3}
	switch result.Profile.ID {
	case "blackhole":
		checks["persistent_blackout_times_out"] = complete == 0 && idle == 3 && result.Network.DropReasons["blackout"] > 0
	case "cancel":
		checks["cancel_isolated_from_other_streams"] = cancelled == 1 && complete == 2
	default:
		checks["three_complete_matching_payloads"] = complete == 3
	}
	lost := 0
	for _, trace := range result.Traces {
		lost += trace.Counts["recovery:packet_lost"]
	}
	if result.Profile.ID == "loss" {
		checks["actual_drop_and_transport_loss_observed"] = result.Network.DropReasons["periodic_loss"] > 0 && lost > 0
	}
	if result.Profile.ID == "reorder" {
		checks["actual_forward_order_changed"] = result.Network.Reordered > 0
	}
	if result.Profile.ID == "outage" {
		checks["blackout_recovery_is_observed"] = result.Network.DropReasons["blackout"] > 0 && result.Network.MaxProgressGapMS >= 100 && complete == 3
	}
	if result.Profile.ID == "delay" {
		checks["configured_delay_observed"] = result.Network.MedianDelayMS >= 15
	}
	return checks
}
