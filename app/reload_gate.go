package main

import "sync"

// reloadGate answers "may this process be replaced now", from durable evidence.
type reloadGate struct {
	mu      sync.Mutex
	busy    OperationActivity
	replace func(path string) error
	// armed remembers a replacement that was held back.
	armed bool
	// served remembers the builds already replaced, so polling the same build does
	// not replace it twice. It holds build keys only: an action name is not a build,
	// and deduplicating on one skipped every later attempt at the same action.
	served map[string]bool
}

type OperationActivity interface {
	HasActiveOperation() bool
}

func newReloadGate(busy OperationActivity, replace func(path string) error) *reloadGate {
	return &reloadGate{busy: busy, replace: replace, served: map[string]bool{}}
}

func (g *reloadGate) pending() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.armed
}

func (g *reloadGate) consider(path string, before, after fileStamp) bool {
	if !executableReplaced(before, after) {
		return false
	}
	key := path + "|" + stampLabel(after)
	return g.buildOnce(key, func() error { return g.replace(path) })
}

// start runs a launch that has to happen every time it is needed: a daemon that died
// is a new situation, not a repeat of the last launch. It shares the busy gate with
// replacement, because both end the work in flight.
func (g *reloadGate) start(act func() error) bool {
	return g.gated(act)
}

// buildOnce runs a replacement for one build, at most once: the same binary arriving
// again is the same replacement, and repeating it would restart the daemon for
// nothing.
func (g *reloadGate) buildOnce(key string, act func() error) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.served[key] {
		return false
	}
	if !g.runLocked(act) {
		return false
	}
	g.served[key] = true
	return true
}

// gated runs an action whenever the gate is free, with no memory of earlier runs.
func (g *reloadGate) gated(act func() error) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.runLocked(act)
}

// runLocked defers an action while work is in flight and runs it once later.
func (g *reloadGate) runLocked(act func() error) bool {
	if g.busy.HasActiveOperation() {
		g.armed = true
		return false
	}
	if err := act(); err != nil {
		return false
	}
	g.armed = false
	return true
}
