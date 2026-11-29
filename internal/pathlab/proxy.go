package pathlab

import (
	"container/heap"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

type datagram struct {
	id          int64
	direction   string
	data        []byte
	ingress     time.Time
	due         time.Time
	reason      string
	ordinal     int64
	hash        string
	policyArmed bool
}

type deliveryQueue []*datagram

func (q deliveryQueue) Len() int { return len(q) }
func (q deliveryQueue) Less(i, j int) bool {
	if q[i].due.Equal(q[j].due) {
		return q[i].id < q[j].id
	}
	return q[i].due.Before(q[j].due)
}
func (q deliveryQueue) Swap(i, j int)   { q[i], q[j] = q[j], q[i] }
func (q *deliveryQueue) Push(value any) { *q = append(*q, value.(*datagram)) }
func (q *deliveryQueue) Pop() any {
	old := *q
	value := old[len(old)-1]
	old[len(old)-1] = nil
	*q = old[:len(old)-1]
	return value
}

// Proxy owns two loopback UDP sockets and a bounded single delivery scheduler.
// It never edits host routes/firewall state or opens a non-loopback destination.
type Proxy struct {
	downstream *net.UDPConn
	upstream   *net.UDPConn
	server     *net.UDPAddr
	profile    Profile
	journal    *Journal
	cancel     context.CancelFunc
	workers    sync.WaitGroup
	readers    sync.WaitGroup
	incoming   chan *datagram
	next       atomic.Int64
	mu         sync.Mutex
	client     *net.UDPAddr
	armedAt    time.Time
	closed     sync.Once
}

func StartProxy(parent context.Context, server *net.UDPAddr, profile Profile, journal *Journal) (*Proxy, error) {
	if server == nil || !server.IP.IsLoopback() || server.Port < 1 {
		return nil, errors.New("loopback_destination_required")
	}
	down, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		return nil, err
	}
	up, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		down.Close()
		return nil, err
	}
	ctx, cancel := context.WithCancel(parent)
	p := &Proxy{downstream: down, upstream: up, server: server, profile: profile, journal: journal, cancel: cancel, incoming: make(chan *datagram, 256)}
	p.workers.Add(3)
	p.readers.Add(2)
	go p.read(ctx, down, ClientToServer)
	go p.read(ctx, up, ServerToClient)
	go p.schedule(ctx)
	return p, nil
}

func (p *Proxy) Address() *net.UDPAddr { return p.downstream.LocalAddr().(*net.UDPAddr) }
func (p *Proxy) Arm() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.armedAt.IsZero() {
		p.armedAt = time.Now()
		p.journal.Add(Event{Kind: "faults_armed", Reason: p.profile.ID, ReferenceMS: milliseconds(p.armedAt.Sub(p.journal.start)), ReferenceNS: p.armedAt.Sub(p.journal.start).Nanoseconds()})
	}
}

func (p *Proxy) read(ctx context.Context, socket *net.UDPConn, direction string) {
	defer p.workers.Done()
	defer p.readers.Done()
	buffer := make([]byte, 65536)
	for {
		n, source, err := socket.ReadFromUDP(buffer)
		if err != nil {
			return
		}
		p.mu.Lock()
		valid := source.IP.IsLoopback()
		if direction == ClientToServer {
			if p.client == nil && valid {
				p.client = source
			}
			valid = valid && p.client.String() == source.String()
		} else {
			valid = valid && source.String() == p.server.String()
		}
		p.mu.Unlock()
		if !valid {
			p.journal.Add(Event{Kind: "datagram_rejected", Direction: direction, Bytes: n, Reason: "unexpected_peer"})
			continue
		}
		id := p.next.Add(1)
		sum := sha256.Sum256(buffer[:n])
		packet := &datagram{id: id, direction: direction, ingress: time.Now(), hash: hex.EncodeToString(sum[:]), data: append([]byte{}, buffer[:n]...)}
		p.journal.Add(Event{Kind: "ingress", Direction: direction, Packet: id, Bytes: n, SHA256: packet.hash, IngressMS: milliseconds(packet.ingress.Sub(p.journal.start)), IngressNS: packet.ingress.Sub(p.journal.start).Nanoseconds()})
		if n > MaxDatagramBytes {
			p.drop(packet, "datagram_too_large")
			continue
		}
		select {
		case p.incoming <- packet:
		case <-ctx.Done():
			p.drop(packet, "shutdown")
			return
		default:
			p.drop(packet, "ingress_capacity")
		}
	}
}

func (p *Proxy) drop(packet *datagram, reason string) {
	p.journal.Add(Event{Kind: "drop", Direction: packet.direction, Packet: packet.id, Ordinal: packet.ordinal, Bytes: len(packet.data), SHA256: packet.hash, Reason: reason, PolicyArmed: packet.policyArmed})
}

func (p *Proxy) schedule(ctx context.Context) {
	defer p.workers.Done()
	queue := &deliveryQueue{}
	heap.Init(queue)
	ordinal := map[string]int64{}
	timer := time.NewTimer(time.Hour)
	defer timer.Stop()
	for {
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		var tick <-chan time.Time
		if queue.Len() > 0 {
			timer.Reset(max(0, time.Until((*queue)[0].due)))
			tick = timer.C
		}
		select {
		case <-ctx.Done():
			p.downstream.Close()
			p.upstream.Close()
			p.readers.Wait()
			for queue.Len() > 0 {
				p.drop(heap.Pop(queue).(*datagram), "shutdown")
			}
			for {
				select {
				case packet := <-p.incoming:
					p.drop(packet, "shutdown")
				default:
					return
				}
			}
		case packet := <-p.incoming:
			ordinal[packet.direction]++
			packet.ordinal = ordinal[packet.direction]
			p.mu.Lock()
			armedAt := p.armedAt
			p.mu.Unlock()
			packet.policyArmed = !armedAt.IsZero()
			decision := Decide(p.profile, packet.ordinal, packet.ingress.Sub(armedAt), !armedAt.IsZero())
			if decision.Drop {
				p.drop(packet, decision.Reason)
				continue
			}
			if queue.Len() >= MaxQueuedPackets {
				p.drop(packet, "scheduler_capacity")
				continue
			}
			packet.due, packet.reason = packet.ingress.Add(decision.Delay), decision.Reason
			p.journal.Add(Event{Kind: "scheduled", Direction: packet.direction, Packet: packet.id, Ordinal: packet.ordinal, Bytes: len(packet.data), Reason: decision.Reason, DelayMS: milliseconds(decision.Delay), ScheduledMS: milliseconds(packet.due.Sub(p.journal.start)), PolicyArmed: packet.policyArmed})
			heap.Push(queue, packet)
		case <-tick:
			for queue.Len() > 0 && !(*queue)[0].due.After(time.Now()) {
				packet := heap.Pop(queue).(*datagram)
				socket, target := p.upstream, p.server
				if packet.direction == ServerToClient {
					p.mu.Lock()
					target = p.client
					p.mu.Unlock()
					socket = p.downstream
				}
				if target == nil {
					p.drop(packet, "no_client")
					continue
				}
				written, err := socket.WriteToUDP(packet.data, target)
				if err != nil || written != len(packet.data) {
					p.drop(packet, "write_failed")
					continue
				}
				p.journal.Add(Event{Kind: "forwarded", Direction: packet.direction, Packet: packet.id, Ordinal: packet.ordinal, Bytes: written, SHA256: packet.hash, Reason: packet.reason, DelayMS: milliseconds(time.Since(packet.ingress)), ScheduledMS: milliseconds(packet.due.Sub(p.journal.start))})
			}
		}
	}
}

func (p *Proxy) Close() {
	p.closed.Do(func() { p.cancel(); p.downstream.Close(); p.upstream.Close(); p.workers.Wait() })
}
