// Pigeon sends real packets over a bad connection three ways and counts what arrives in time.
//
//	go run . -seconds 60 -output flights.json
//
// Fifty times a second somebody says something. It's torn into eight packets and has to be whole on the other side
// within 150 thousandths of a second, or it's too late to be any use, like a word on a phone call. In between is a
// link that holds every packet for a while and loses some of them.
package main

import (
	"encoding/binary"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"math/rand"
	"net"
	"os"
	"runtime"
	"sort"
	"sync"
	"time"

	"github.com/Michaelhoang8/quic-path-lab/pigeon/rs"
)

const (
	pieces   = 8
	spares   = 4
	size     = 150
	every    = 20 * time.Millisecond
	deadline = 150 * time.Millisecond
	head     = 14
)

const (
	piece  byte = 1
	missed byte = 2
)

// Flight is one way of sending over one connection.
type Flight struct {
	Way    string  `json:"way"`
	Far    int     `json:"far"`
	Loss   float64 `json:"loss"`
	Said   int     `json:"said"`
	InTime int     `json:"inTime"`
	Late   int     `json:"late"`
	Never  int     `json:"never"`
	Sent   int     `json:"sent"`
	Lost   int     `json:"lost"`
	Middle float64 `json:"middle"`
	Slow   float64 `json:"slow"`
}

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

func socket() *net.UDPConn {
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	check(err)
	check(c.SetReadBuffer(1 << 20))
	return c
}

// link holds everything it's given for a while, and drops some. It never changes the order.
type link struct {
	in     *net.UDPConn
	mu     sync.Mutex
	chance *rand.Rand
	loss   float64
	hold   time.Duration
	passed int
	lost   int
}

func (l *link) run(to *net.UDPAddr) {
	type held struct {
		due  time.Time
		data []byte
	}
	line := make(chan held, 4096)
	go func() {
		for h := range line {
			time.Sleep(time.Until(h.due))
			l.in.WriteToUDP(h.data, to)
		}
	}()
	go func() {
		defer close(line)
		buf := make([]byte, 2048)
		for {
			n, _, err := l.in.ReadFromUDP(buf)
			if err != nil {
				return
			}
			l.mu.Lock()
			l.passed++
			gone := l.chance.Float64() < l.loss
			if gone {
				l.lost++
			}
			l.mu.Unlock()
			if !gone {
				line <- held{time.Now().Add(l.hold), append([]byte(nil), buf[:n]...)}
			}
		}
	}()
}

func address(c *net.UDPConn) *net.UDPAddr { return c.LocalAddr().(*net.UDPAddr) }

func pack(kind byte, word uint32, number byte, body []byte) []byte {
	out := make([]byte, head+len(body))
	out[0] = kind
	binary.BigEndian.PutUint32(out[1:], word)
	out[5] = number
	copy(out[head:], body)
	return out
}

// fill makes the same words every time, so the far end can tell if one came back wrong.
func fill(word uint32) [][]byte {
	r := rand.New(rand.NewSource(int64(word) + 7))
	out := make([][]byte, pieces)
	for i := range out {
		out[i] = make([]byte, size)
		r.Read(out[i])
	}
	return out
}

func fly(way string, far int, loss float64, seconds int, seed int64) Flight {
	sender, receiver := socket(), socket()
	out := &link{in: socket(), chance: rand.New(rand.NewSource(seed)), loss: loss, hold: time.Duration(far) * time.Millisecond}
	back := &link{in: socket(), chance: rand.New(rand.NewSource(seed + 1)), loss: loss, hold: time.Duration(far) * time.Millisecond}
	out.run(address(receiver))
	back.run(address(sender))
	code, err := rs.New(pieces, pieces+spares)
	check(err)

	words := seconds * int(time.Second/every)
	start := time.Now().Add(100 * time.Millisecond)
	said := func(word uint32) time.Time { return start.Add(time.Duration(word) * every) }
	sent := 0
	var mu sync.Mutex
	kept := map[uint32][][]byte{}
	send := func(p []byte) {
		sender.WriteToUDP(p, address(out.in))
		mu.Lock()
		sent++
		mu.Unlock()
	}

	// If asked again, the sender sends that piece again.
	go func() {
		buf := make([]byte, 2048)
		for {
			n, _, err := sender.ReadFromUDP(buf)
			if err != nil {
				return
			}
			if n < head || buf[0] != missed {
				continue
			}
			word, number := binary.BigEndian.Uint32(buf[1:]), buf[5]
			mu.Lock()
			body := kept[word]
			mu.Unlock()
			if body != nil && int(number) < pieces {
				send(pack(piece, word, number, body[number]))
			}
		}
	}()

	type hearing struct {
		got   map[int][]byte
		whole time.Time
		asked [pieces]time.Time
	}
	heard := make([]hearing, words)
	var ear sync.Mutex
	latest := -1
	ask := func(word, number int) {
		receiver.WriteToUDP(pack(missed, uint32(word), byte(number), nil), address(back.in))
	}
	// The far end asks as soon as something newer turns up with a gap behind it, and again if that gets lost too.
	chase := func(now time.Time, word, upTo int) {
		if way != "ask again" || word < 0 || word >= words {
			return
		}
		h := &heard[word]
		if !h.whole.IsZero() || now.After(said(uint32(word)).Add(deadline)) {
			return
		}
		again := time.Duration(2*far+15) * time.Millisecond
		for i := 0; i < upTo; i++ {
			if h.got[i] == nil && now.Sub(h.asked[i]) > again {
				h.asked[i] = now
				ask(word, i)
			}
		}
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		buf := make([]byte, 2048)
		for {
			n, _, err := receiver.ReadFromUDP(buf)
			if err != nil {
				return
			}
			now := time.Now()
			word, number := int(binary.BigEndian.Uint32(buf[1:])), int(buf[5])
			if n != head+size || buf[0] != piece || word >= words {
				continue
			}
			ear.Lock()
			h := &heard[word]
			if h.got == nil {
				h.got = map[int][]byte{}
			}
			if h.got[number] == nil {
				h.got[number] = append([]byte(nil), buf[head:n]...)
			}
			if h.whole.IsZero() && len(h.got) >= pieces {
				if back, err := code.Rebuild(h.got); err == nil {
					for i, p := range fill(uint32(word)) {
						if string(p) != string(back[i]) {
							log.Fatalf("word %d came back wrong", word)
						}
					}
					h.whole = time.Now()
				}
			}
			if word >= latest {
				for w := max(0, word-10); w < word; w++ {
					chase(now, w, pieces)
				}
				chase(now, word, min(number, pieces))
				latest = word
			}
			ear.Unlock()
		}
	}()
	// Nothing at all may turn up for a while, so look over the last few words on a clock too.
	stop := make(chan struct{})
	go func() {
		for tick := time.NewTicker(5 * time.Millisecond); ; {
			select {
			case <-stop:
				tick.Stop()
				return
			case now := <-tick.C:
				ear.Lock()
				due := int(now.Sub(start.Add(time.Duration(far+10)*time.Millisecond)) / every)
				for w := max(0, due-8); w <= due; w++ {
					if w >= 0 && w < words && heard[w].got == nil {
						heard[w].got = map[int][]byte{}
					}
					chase(now, w, pieces)
				}
				ear.Unlock()
			}
		}
	}()

	for word := 0; word < words; word++ {
		body := fill(uint32(word))
		mu.Lock()
		kept[uint32(word)] = body
		delete(kept, uint32(word-100))
		mu.Unlock()
		time.Sleep(time.Until(said(uint32(word))))
		for i, p := range body {
			send(pack(piece, uint32(word), byte(i), p))
		}
		if way == "send spares" {
			extra, err := code.Spares(body)
			check(err)
			for i, p := range extra {
				send(pack(piece, uint32(word), byte(pieces+i), p))
			}
		}
	}
	time.Sleep(time.Duration(2*far)*time.Millisecond + 2*deadline)
	close(stop)
	for _, c := range []*net.UDPConn{receiver, sender, out.in, back.in} {
		c.Close()
	}
	<-done

	f := Flight{Way: way, Far: far, Loss: loss, Said: words, Sent: sent}
	out.mu.Lock()
	f.Lost = out.lost
	out.mu.Unlock()
	var took []float64
	for word := range heard {
		h := heard[word]
		if h.whole.IsZero() {
			f.Never++
			continue
		}
		d := h.whole.Sub(said(uint32(word)))
		took = append(took, float64(d.Microseconds())/1000)
		if d <= deadline {
			f.InTime++
		} else {
			f.Late++
		}
	}
	sort.Float64s(took)
	if len(took) > 0 {
		f.Middle, f.Slow = took[len(took)/2], took[len(took)*99/100]
	}
	return f
}

func main() {
	seconds := flag.Int("seconds", 60, "how long each connection talks for")
	output := flag.String("output", "flights.json", "where to write the results")
	flag.Parse()
	var flights []Flight
	for _, loss := range []float64{0.01, 0.05, 0.1, 0.2} {
		// Six distances at a time, all three ways. They're light, and don't share a socket.
		var wait sync.WaitGroup
		batch := make([]Flight, 0, 18)
		var mu sync.Mutex
		for _, far := range []int{10, 25, 40, 55, 80, 120} {
			for i, way := range []string{"just send", "ask again", "send spares"} {
				wait.Add(1)
				go func() {
					defer wait.Done()
					f := fly(way, far, loss, *seconds, int64(far*100+i*10)+int64(loss*1000))
					mu.Lock()
					batch = append(batch, f)
					mu.Unlock()
				}()
			}
		}
		wait.Wait()
		sort.Slice(batch, func(a, b int) bool {
			if batch[a].Far != batch[b].Far {
				return batch[a].Far < batch[b].Far
			}
			return batch[a].Way < batch[b].Way
		})
		for _, f := range batch {
			fmt.Printf("%4.0f%% lost, %3d ms away, %-12s %5.1f%% in time, %.2f sent for each needed\n", f.Loss*100, f.Far, f.Way, 100*float64(f.InTime)/float64(f.Said), float64(f.Sent)/float64(f.Said*pieces))
		}
		flights = append(flights, batch...)
	}
	raw, err := json.MarshalIndent(map[string]any{"seconds": *seconds, "pieces": pieces, "spares": spares, "deadline": deadline.Milliseconds(), "every": every.Milliseconds(), "go": runtime.Version(), "flights": flights}, "", " ")
	check(err)
	check(os.WriteFile(*output, append(raw, '\n'), 0o644))
}
