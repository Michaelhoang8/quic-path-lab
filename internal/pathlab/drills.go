package pathlab

import (
	"context"
	"crypto/x509"
	"errors"
	"io"
	"strings"
	"time"

	quic "github.com/quic-go/quic-go"
)

type BoundaryDrills struct {
	CheckedUTC               time.Time       `json:"checked_utc"`
	Checks                   map[string]bool `json:"checks"`
	BlockedOpenMS            float64         `json:"blocked_open_ms"`
	PeerObservedCancellation bool            `json:"peer_observed_cancellation"`
	ReleasedStreamID         int64           `json:"released_stream_id"`
}

// Boundary checks use actual TLS/QUIC sockets without the impairment proxy. They
// establish certificate rejection and negotiated stream credit independently of
// the transfer profiles' fault/recovery behavior.
func RunBoundaryDrills(parent context.Context) (BoundaryDrills, error) {
	result := BoundaryDrills{CheckedUTC: time.Now().UTC(), Checks: map[string]bool{}}
	certs, err := NewCertificates()
	if err != nil {
		return result, err
	}
	for _, name := range []string{"wrong_root", "wrong_name"} {
		listener, err := quic.ListenAddr("127.0.0.1:0", certs.Server, &quic.Config{HandshakeIdleTimeout: time.Second})
		if err != nil {
			return result, err
		}
		clientTLS := certs.Client.Clone()
		if name == "wrong_root" {
			clientTLS.RootCAs = x509.NewCertPool()
		} else {
			clientTLS.ServerName = "wrong.quic-path.local"
		}
		ctx, cancel := context.WithTimeout(parent, 2*time.Second)
		connection, dialErr := quic.DialAddr(ctx, listener.Addr().String(), clientTLS, &quic.Config{HandshakeIdleTimeout: time.Second})
		if connection != nil {
			connection.CloseWithError(0, "negative_test_finished")
		}
		cancel()
		listener.Close()
		if dialErr == nil {
			return result, errors.New("invalid_certificate_accepted")
		}
		if name == "wrong_root" {
			result.Checks["unknown_root_rejected"] = strings.Contains(dialErr.Error(), "unknown authority")
		} else {
			result.Checks["wrong_server_name_rejected"] = strings.Contains(dialErr.Error(), "not wrong.quic-path.local")
		}
	}
	ctx, cancel := context.WithTimeout(parent, 4*time.Second)
	defer cancel()
	listener, err := quic.ListenAddr("127.0.0.1:0", certs.Server, &quic.Config{MaxIncomingStreams: 2, MaxIncomingUniStreams: -1})
	if err != nil {
		return result, err
	}
	defer listener.Close()
	client, err := quic.DialAddr(ctx, listener.Addr().String(), certs.Client, &quic.Config{MaxIncomingUniStreams: -1})
	if err != nil {
		return result, err
	}
	defer client.CloseWithError(0, "stream_credit_test_finished")
	server, err := listener.Accept(ctx)
	if err != nil {
		return result, err
	}
	defer server.CloseWithError(0, "stream_credit_test_finished")
	first, err := client.OpenStreamSync(ctx)
	if err != nil {
		return result, err
	}
	second, err := client.OpenStreamSync(ctx)
	if err != nil {
		return result, err
	}
	first.Write([]byte{1})
	second.Write([]byte{2})
	peerFirst, err := server.AcceptStream(ctx)
	if err != nil {
		return result, err
	}
	peerSecond, err := server.AcceptStream(ctx)
	if err != nil {
		return result, err
	}
	defer peerSecond.CancelRead(cancelCode)
	defer peerSecond.CancelWrite(cancelCode)
	value := make([]byte, 1)
	if _, err := io.ReadFull(peerFirst, value); err != nil {
		return result, err
	}
	started := time.Now()
	blocked, cancelBlocked := context.WithTimeout(ctx, 150*time.Millisecond)
	_, openErr := client.OpenStreamSync(blocked)
	result.BlockedOpenMS = milliseconds(time.Since(started))
	cancelBlocked()
	result.Checks["third_stream_waits_for_credit"] = errors.Is(openErr, context.DeadlineExceeded) && result.BlockedOpenMS >= 140
	first.CancelRead(cancelCode)
	first.CancelWrite(cancelCode)
	peerFirst.SetReadDeadline(time.Now().Add(time.Second))
	_, readErr := peerFirst.Read(value)
	var streamErr *quic.StreamError
	result.PeerObservedCancellation = errors.As(readErr, &streamErr) && streamErr.Remote && streamErr.ErrorCode == cancelCode
	peerFirst.Close()
	next, cancelNext := context.WithTimeout(ctx, time.Second)
	third, err := client.OpenStreamSync(next)
	cancelNext()
	if err != nil {
		return result, err
	}
	result.ReleasedStreamID = int64(third.StreamID())
	result.Checks["released_credit_allows_new_stream"] = third.StreamID() == 8
	result.Checks["cancellation_reaches_peer"] = result.PeerObservedCancellation
	third.CancelRead(cancelCode)
	third.CancelWrite(cancelCode)
	second.CancelRead(cancelCode)
	second.CancelWrite(cancelCode)
	uni, cancelUni := context.WithTimeout(ctx, 100*time.Millisecond)
	_, uniErr := client.OpenUniStreamSync(uni)
	cancelUni()
	result.Checks["unidirectional_streams_not_negotiated"] = errors.Is(uniErr, context.DeadlineExceeded)
	return result, nil
}
