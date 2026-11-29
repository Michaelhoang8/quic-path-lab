package pathlab

import (
	"container/heap"
	"testing"
	"time"
)

func TestFaultsDoNotAffectHandshakeOrPreArmIngress(t *testing.T) {
	for _, profile := range Profiles() {
		if got := Decide(profile, 17, time.Second, false); got.Drop || got.Delay != 0 {
			t.Fatalf("%s affected handshake", profile.ID)
		}
		if got := Decide(profile, 17, -time.Nanosecond, true); got.Drop || got.Delay != 0 {
			t.Fatalf("%s affected pre-arm ingress", profile.ID)
		}
	}
}

func TestBlackoutHasExactStartAndExclusiveEnd(t *testing.T) {
	profile, _ := FindProfile("outage")
	for _, test := range []struct {
		at   time.Duration
		drop bool
	}{{30*time.Millisecond - time.Nanosecond, false}, {30 * time.Millisecond, true}, {250*time.Millisecond - time.Nanosecond, true}, {250 * time.Millisecond, false}} {
		if got := Decide(profile, 1, test.at, true); got.Drop != test.drop {
			t.Fatalf("at %s drop %v", test.at, got.Drop)
		}
	}
}

func TestPeriodicLossAndHeldPacketsAreSeparateDecisions(t *testing.T) {
	loss, _ := FindProfile("loss")
	reorder, _ := FindProfile("reorder")
	for ordinal := int64(1); ordinal <= 100; ordinal++ {
		if got := Decide(loss, ordinal, time.Second, true); got.Drop != (ordinal%17 == 0) {
			t.Fatal("wrong loss ordinal")
		}
		got := Decide(reorder, ordinal, time.Second, true)
		if got.Drop {
			t.Fatal("reordering injected loss")
		}
		if (got.Delay == 45*time.Millisecond) != (ordinal%9 == 0) {
			t.Fatal("wrong held ordinal")
		}
	}
}

func TestDeliveryQueueOrdersDueTimeThenID(t *testing.T) {
	now := time.Now()
	queue := &deliveryQueue{}
	for _, packet := range []*datagram{{id: 3, due: now.Add(time.Millisecond)}, {id: 2, due: now}, {id: 1, due: now}} {
		heap.Push(queue, packet)
	}
	for _, id := range []int64{1, 2, 3} {
		if heap.Pop(queue).(*datagram).id != id {
			t.Fatal("unstable delivery order")
		}
	}
}

func TestUnknownProfileRejected(t *testing.T) {
	if _, err := FindProfile("../../external"); err == nil {
		t.Fatal("unknown profile allowed")
	}
}
