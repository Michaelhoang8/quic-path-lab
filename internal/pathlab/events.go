package pathlab

import (
	"encoding/json"
	"errors"
	"os"
	"sync"
	"time"
)

type Event struct {
	Sequence    int     `json:"sequence"`
	AtMS        float64 `json:"at_ms"`
	Kind        string  `json:"kind"`
	Direction   string  `json:"direction,omitempty"`
	Packet      int64   `json:"packet,omitempty"`
	Ordinal     int64   `json:"ordinal,omitempty"`
	Bytes       int     `json:"bytes,omitempty"`
	SHA256      string  `json:"sha256,omitempty"`
	Reason      string  `json:"reason,omitempty"`
	DelayMS     float64 `json:"delay_ms,omitempty"`
	ScheduledMS float64 `json:"scheduled_ms,omitempty"`
	IngressMS   float64 `json:"ingress_ms,omitempty"`
	ReferenceMS float64 `json:"reference_ms,omitempty"`
	IngressNS   int64   `json:"ingress_ns,omitempty"`
	ReferenceNS int64   `json:"reference_ns,omitempty"`
	PolicyArmed bool    `json:"policy_armed"`
	Stream      int64   `json:"stream"`
	TotalBytes  int     `json:"total_bytes,omitempty"`
}

type Journal struct {
	mu       sync.Mutex
	start    time.Time
	events   []Event
	overflow bool
}

func NewJournal() *Journal                     { return &Journal{start: time.Now()} }
func (j *Journal) Since() time.Duration        { return time.Since(j.start) }
func milliseconds(value time.Duration) float64 { return float64(value.Nanoseconds()) / 1e6 }

func (j *Journal) Add(event Event) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if len(j.events) >= 50000 {
		j.overflow = true
		return
	}
	event.Sequence = len(j.events) + 1
	event.AtMS = milliseconds(time.Since(j.start))
	j.events = append(j.events, event)
}

func (j *Journal) Snapshot() []Event {
	j.mu.Lock()
	defer j.mu.Unlock()
	return append([]Event{}, j.events...)
}

func (j *Journal) Save(path string) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.overflow {
		return errors.New("event_capacity_exceeded")
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer file.Close()
	encoder := json.NewEncoder(file)
	for _, event := range j.events {
		if err := encoder.Encode(event); err != nil {
			return err
		}
	}
	return file.Sync()
}
