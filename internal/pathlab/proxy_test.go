package pathlab

import (
	"context"
	"net"
	"sync"
	"testing"
	"time"
)

func TestProxyRejectsNonLoopbackDestination(t *testing.T) {
	profile, _ := FindProfile("baseline")
	for _, address := range []*net.UDPAddr{nil, {IP: net.IPv4(8, 8, 8, 8), Port: 443}, {IP: net.IPv4(127, 0, 0, 1), Port: 0}} {
		if proxy, err := StartProxy(context.Background(), address, profile, NewJournal()); err == nil {
			proxy.Close()
			t.Fatal("unsafe destination accepted")
		}
	}
}

func TestProxyShutdownAccountsForEveryIngress(t *testing.T) {
	server, err := listenUDP()
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	profile, _ := FindProfile("delay")
	journal := NewJournal()
	proxy, err := StartProxy(context.Background(), server.LocalAddr().(*net.UDPAddr), profile, journal)
	if err != nil {
		t.Fatal(err)
	}
	client, err := listenUDP()
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	proxy.Arm()
	for i := 0; i < 100; i++ {
		client.WriteToUDP([]byte{byte(i)}, proxy.Address())
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if Summarize(journal.Snapshot()).Ingress >= 20 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	var workers sync.WaitGroup
	for i := 0; i < 8; i++ {
		workers.Add(1)
		go func() { defer workers.Done(); proxy.Close() }()
	}
	workers.Wait()
	events := journal.Snapshot()
	stats := Summarize(events)
	if stats.Ingress == 0 || stats.Ingress != stats.Forwarded+stats.Dropped {
		t.Fatalf("unaccounted ingress: %+v", stats)
	}
	terminal := map[int64]int{}
	for _, event := range events {
		if event.Kind == "drop" || event.Kind == "forwarded" {
			terminal[event.Packet]++
		}
	}
	for _, event := range events {
		if event.Kind == "ingress" && terminal[event.Packet] != 1 {
			t.Fatal("packet did not have exactly one terminal action")
		}
	}
}

func TestOversizedDatagramCannotEnterDeliveryQueue(t *testing.T) {
	server, _ := listenUDP()
	defer server.Close()
	profile, _ := FindProfile("baseline")
	journal := NewJournal()
	proxy, err := StartProxy(context.Background(), server.LocalAddr().(*net.UDPAddr), profile, journal)
	if err != nil {
		t.Fatal(err)
	}
	defer proxy.Close()
	client, _ := listenUDP()
	defer client.Close()
	client.WriteToUDP(make([]byte, MaxDatagramBytes+1), proxy.Address())
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if Summarize(journal.Snapshot()).Dropped > 0 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	proxy.Close()
	stats := Summarize(journal.Snapshot())
	if stats.DropReasons["datagram_too_large"] != 1 || stats.Forwarded != 0 {
		t.Fatalf("oversized datagram not rejected: %+v", stats)
	}
}
