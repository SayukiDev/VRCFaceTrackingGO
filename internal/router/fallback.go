package router

import (
	"context"
	"slices"
	"time"

	"go.uber.org/zap"
)

// DefaultFallbackTimeout is how long a module may stay without data before
// the next one is tried, when fallback is switched on.
const DefaultFallbackTimeout = 10 * time.Second

// FallbackTimeout returns how long a started module may stay without data
// before the next module in the priority list replaces it. 0 means never.
func (r *Router) FallbackTimeout() time.Duration {
	return time.Duration(r.fallbackTimeout.Load())
}

// SetFallbackTimeout changes the fallback timeout; 0 or less switches
// fallback off. It applies to the running modules that have not delivered
// data yet as well.
func (r *Router) SetFallbackTimeout(d time.Duration) {
	r.fallbackTimeout.Store(int64(max(d, 0)))
}

// checkFallback returns the modules that were started FallbackTimeout ago
// and still deliver no data, and that another module could stand in for.
// Each module is returned once; pass it to fallBack.
//
// Most modules initialise fine without their device, so "no data" is the
// only sign that a module is the wrong one. Data means the output keeps
// changing: one change alone may be the module setting its idle values.
// Once a module delivered data it is never replaced, whatever happens to
// the device later. A module holding a manually assigned kind is the
// user's choice and is not replaced either.
func (r *Router) checkFallback(now time.Time) []*entry {
	timeout := r.FallbackTimeout()
	r.mu.Lock()
	defer r.mu.Unlock()
	var due []*entry
	for _, e := range r.entries {
		if e.receiving || e.replacing {
			continue
		}
		if !e.info.Active {
			// Switched off by the user: the wait starts over on resume.
			e.since, e.firstChange = now, time.Time{}
			continue
		}
		last := e.mod.LastChange()
		if last.After(e.since) {
			if e.firstChange.IsZero() {
				e.firstChange = last
			} else if !last.Equal(e.firstChange) {
				e.receiving = true
				continue
			}
		}
		if timeout <= 0 || now.Sub(e.since) < timeout {
			continue
		}
		// A change this recent may be the start of data; look again on
		// the next check.
		if now.Sub(last) < staleCheckInterval {
			continue
		}
		if e.manual || len(r.fallbackOrderLocked(e)) == 0 {
			continue
		}
		e.replacing = true
		due = append(due, e)
	}
	return due
}

// fallbackOrderLocked returns the candidates to try in place of e: the
// rest of the priority list after e, then the list from its top, and e
// itself last. It is empty when no other module could take a kind of e.
func (r *Router) fallbackOrderLocked(e *entry) []candidate {
	i := slices.IndexFunc(r.plan, func(c candidate) bool { return c.info.ID == e.info.ID })
	if i < 0 {
		return nil
	}
	order := slices.Concat(r.plan[i+1:], r.plan[:i+1])
	if !slices.ContainsFunc(order[:len(order)-1], func(c candidate) bool {
		running := slices.ContainsFunc(r.entries, func(o *entry) bool { return o.info.ID == c.info.ID })
		return !running && (c.wants.Eye && e.info.UsingEye || c.wants.Expression && e.info.UsingExpression)
	}) {
		return nil
	}
	return order
}

// fallBack stops e, which delivers no data, and starts the next modules in
// line for the kinds it held. When none of them starts, e comes back.
func (r *Router) fallBack(ctx context.Context, e *entry) {
	r.initMu.Lock()
	defer r.initMu.Unlock()
	if ctx.Err() != nil {
		return
	}
	r.mu.Lock()
	order := r.fallbackOrderLocked(e)
	r.mu.Unlock()
	// A reload in the meantime already replaced e.
	if len(order) == 0 || !r.remove(e) {
		return
	}
	r.logger.Warn("Module received no data, falling back to the next module",
		zap.String("module", e.info.Name), zap.Duration("after", r.FallbackTimeout()))
	e.mod.Stop()
	r.start(ctx, order)

	r.mu.Lock()
	defer r.mu.Unlock()
	r.notifyLocked()
}
