package rpc

import (
	"sync/atomic"
)

const (
	// heavyBytes is the size of an answer from which reading it is felt: decoding costs about a millisecond per KB in
	// the browser, and the screen is blocked meanwhile.
	heavyBytes = 16 << 10
	// yieldMs is the pause before reading a heavy answer, so the page can draw the busy bar first.
	yieldMs = 20
)

var (
	inFlight atomic.Int32
	reading  atomic.Int32
	watcher  atomic.Pointer[func(waits int, heavy bool)]
)

// WatchInFlight reports to fn how many Caller requests are waiting for an answer, and whether one of them is a big
// answer being read right now (the screen is blocked: show the wait at once). It is called every time either
// changes. One watcher at a time: the app's busy indicator. nil removes it.
func WatchInFlight(fn func(waits int, heavy bool)) {
	if fn == nil {
		watcher.Store(nil)
		return
	}
	watcher.Store(&fn)
}

// sent counts a request leaving; the returned func counts its answer (once) and reports both.
func sent() (answered func()) {
	report(inFlight.Add(1), reading.Load())
	var once atomic.Bool
	return func() {
		if once.CompareAndSwap(false, true) {
			report(inFlight.Add(-1), reading.Load())
		}
	}
}

// working marks a heavy answer as being read; the returned func marks it read.
func working() (finished func()) {
	report(inFlight.Load(), reading.Add(1))
	return func() { report(inFlight.Load(), reading.Add(-1)) }
}

func report(waits, heavy int32) {
	if fn := watcher.Load(); fn != nil {
		(*fn)(int(waits), heavy > 0)
	}
}
