// Package monitor accepts only fixed operations, outcomes and durations.
package monitor

import (
	"sync"
	"time"
)

type Operation uint8

const (
	Playback Operation = iota
	Hardware
	Software
	Copy
	Scan
	Download
	List
	Query
	Cover
	Prepare
)

var names = [...]string{"playback", "hardware", "software", "copy", "scan", "download", "list", "query", "cover", "prepare"}

type Event struct {
	ID         uint64 `json:"id"`
	At         int64  `json:"at"`
	Operation  string `json:"operation"`
	Status     string `json:"status"`
	DurationMs int64  `json:"durationMs"`
}

const capacity = 128

var history struct {
	sync.Mutex
	entries  [capacity]Event
	sequence uint64
	count    int
}

func record(op Operation, status string, elapsed time.Duration) {
	if int(op) >= len(names) {
		return
	}
	history.Lock()
	defer history.Unlock()
	history.sequence++
	history.entries[(history.sequence-1)%capacity] = Event{history.sequence, time.Now().UnixMilli(), names[op], status, elapsed.Milliseconds()}
	history.count = min(history.count+1, capacity)
}

func Start(op Operation) func(bool) {
	start := time.Now()
	record(op, "start", 0)
	return func(success bool) {
		status := "failed"
		if success {
			status = "done"
		}
		record(op, status, time.Since(start))
	}
}

func Slow(op Operation, elapsed time.Duration) { record(op, "slow", elapsed) }

func Recent() []Event {
	history.Lock()
	defer history.Unlock()
	out := make([]Event, history.count)
	for i := range out {
		out[i] = history.entries[(history.sequence-1-uint64(i))%capacity]
	}
	return out
}

func Clear() {
	history.Lock()
	defer history.Unlock()
	clear(history.entries[:])
	history.count = 0
}
