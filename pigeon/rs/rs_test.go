package rs

import (
	"bytes"
	"math/rand"
	"testing"
)

func pieces(r *rand.Rand, k, size int) [][]byte {
	out := make([][]byte, k)
	for i := range out {
		out[i] = make([]byte, size)
		r.Read(out[i])
	}
	return out
}

func TestAnyEnoughBringItBack(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	const k, n = 5, 9
	c, err := New(k, n)
	if err != nil {
		t.Fatal(err)
	}
	want := pieces(r, k, 40)
	spares, err := c.Spares(want)
	if err != nil {
		t.Fatal(err)
	}
	all := append(append([][]byte{}, want...), spares...)
	tried := 0
	// Every single way of losing some.
	for mask := 0; mask < 1<<n; mask++ {
		got := map[int][]byte{}
		for i := range all {
			if mask>>i&1 == 1 {
				got[i] = all[i]
			}
		}
		back, err := c.Rebuild(got)
		if len(got) < k {
			if err == nil {
				t.Fatalf("%d pieces shouldn't be enough", len(got))
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		for i := range want {
			if !bytes.Equal(back[i], want[i]) {
				t.Fatalf("mask %b: piece %d came back wrong", mask, i)
			}
		}
		tried++
	}
	if tried != 256 {
		t.Fatalf("tried %d", tried)
	}
}

func TestBigOnes(t *testing.T) {
	r := rand.New(rand.NewSource(2))
	for _, size := range [][2]int{{1, 1}, {1, 256}, {200, 256}, {128, 200}} {
		c, err := New(size[0], size[1])
		if err != nil {
			t.Fatal(err)
		}
		want := pieces(r, size[0], 16)
		spares, _ := c.Spares(want)
		all := append(append([][]byte{}, want...), spares...)
		got := map[int][]byte{}
		for _, i := range r.Perm(size[1])[:size[0]] {
			got[i] = all[i]
		}
		back, err := c.Rebuild(got)
		if err != nil {
			t.Fatal(err)
		}
		for i := range want {
			if !bytes.Equal(back[i], want[i]) {
				t.Fatal("came back wrong")
			}
		}
	}
	for _, size := range [][2]int{{0, 1}, {3, 2}, {1, 257}} {
		if _, err := New(size[0], size[1]); err == nil {
			t.Fatalf("%v should be refused", size)
		}
	}
}

func BenchmarkSpares(b *testing.B) {
	c, _ := New(8, 12)
	data := pieces(rand.New(rand.NewSource(3)), 8, 1200)
	b.SetBytes(8 * 1200)
	for b.Loop() {
		c.Spares(data)
	}
}
