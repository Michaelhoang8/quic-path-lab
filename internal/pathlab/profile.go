package pathlab

import (
	"errors"
	"time"
)

const (
	ClientToServer   = "client_to_server"
	ServerToClient   = "server_to_client"
	StreamBytes      = 256 * 1024
	ChunkBytes       = 4096
	MaxDatagramBytes = 1500
	MaxQueuedPackets = 1024
)

// Profiles are fixed local experiments, not arbitrary destinations or proxy rules.
type Profile struct {
	ID                 string `json:"id"`
	Label              string `json:"label"`
	DelayMS            int    `json:"delay_ms"`
	DropEvery          int    `json:"drop_every"`
	HoldEvery          int    `json:"hold_every"`
	HoldMS             int    `json:"hold_ms"`
	BlackoutStartMS    int    `json:"blackout_start_ms"`
	BlackoutDurationMS int    `json:"blackout_duration_ms"`
	Permanent          bool   `json:"permanent"`
	CancelStream       bool   `json:"cancel_stream"`
}

var profiles = []Profile{
	{ID: "baseline", Label: "Baseline"},
	{ID: "delay", Label: "Added delay", DelayMS: 15},
	{ID: "loss", Label: "Periodic loss", DropEvery: 17},
	{ID: "reorder", Label: "Reordered delivery", HoldEvery: 9, HoldMS: 45},
	{ID: "outage", Label: "Temporary blackout", BlackoutStartMS: 30, BlackoutDurationMS: 220},
	{ID: "blackhole", Label: "Persistent blackout", BlackoutStartMS: 30, Permanent: true},
	{ID: "cancel", Label: "Cancel one stream", CancelStream: true},
}

func Profiles() []Profile { return append([]Profile{}, profiles...) }

func FindProfile(id string) (Profile, error) {
	for _, profile := range profiles {
		if profile.ID == id {
			return profile, nil
		}
	}
	return Profile{}, errors.New("unknown_profile")
}

type Decision struct {
	Drop   bool
	Delay  time.Duration
	Reason string
}

// Decide is deterministic for an ingress ordinal and measured elapsed time. Real
// packet timing and the resulting ingress sequence are measured, not deterministic.
func Decide(profile Profile, ordinal int64, sinceArm time.Duration, armed bool) Decision {
	if !armed || sinceArm < 0 {
		return Decision{Reason: "handshake_passthrough"}
	}
	if (profile.Permanent || profile.BlackoutDurationMS > 0) && sinceArm >= time.Duration(profile.BlackoutStartMS)*time.Millisecond {
		if profile.Permanent || sinceArm < time.Duration(profile.BlackoutStartMS+profile.BlackoutDurationMS)*time.Millisecond {
			return Decision{Drop: true, Reason: "blackout"}
		}
	}
	if profile.DropEvery > 0 && ordinal%int64(profile.DropEvery) == 0 {
		return Decision{Drop: true, Reason: "periodic_loss"}
	}
	delay := time.Duration(profile.DelayMS) * time.Millisecond
	reason := "pass"
	if delay > 0 {
		reason = "fixed_delay"
	}
	if profile.HoldEvery > 0 && ordinal%int64(profile.HoldEvery) == 0 {
		delay += time.Duration(profile.HoldMS) * time.Millisecond
		reason = "reorder_hold"
	}
	return Decision{Delay: delay, Reason: reason}
}
