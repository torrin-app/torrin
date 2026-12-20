package publish

import (
	"context"
	"strconv"
	"strings"
)

const (
	defaultBytesPerUploadSlot = 7_000_000_000_000 // ~1 upload per 7TB (UPLOAD_SLOT_TB)
	minUploadSlots            = 2
	maxUploadSlots            = 16
)

// capFunc reports a node's total disk capacity (from its heartbeat).
type capFunc func(context.Context, string) (int64, bool)

// SetUploadSlots caps concurrent uploads per node so a weaker box can't be
// flooded with more simultaneous transfers than its disks can absorb. The cap
// is derived from each node's reported capacity: one slot per bytesPerSlot of
// disk (so bigger boxes get more, new boxes size themselves). override maps
// node->slots and wins when set. bytesPerSlot<=0 uses the default.
func (p *Publisher) SetUploadSlots(override map[string]int, cap capFunc, bytesPerSlot int64) {
	p.slotCfg = override
	p.slotCap = cap
	p.slotPer = bytesPerSlot
	if p.slotPer <= 0 {
		p.slotPer = defaultBytesPerUploadSlot
	}
	p.slots = make(map[string]chan struct{})
}

func (p *Publisher) slotsFor(ctx context.Context, node string) int {
	if v, ok := p.slotCfg[node]; ok {
		return v
	}
	if p.slotCap != nil {
		if total, ok := p.slotCap(ctx, node); ok && total > 0 {
			n := int(total / p.slotPer)
			if n < minUploadSlots {
				n = minUploadSlots
			}
			if n > maxUploadSlots {
				n = maxUploadSlots
			}
			return n
		}
	}
	return 0 // capacity unknown and no override -> no cap
}

// acquireSlot blocks until the node has a free upload slot, returning a release
// func. An uncapped node returns immediately; ctx cancellation aborts the wait.
func (p *Publisher) acquireSlot(ctx context.Context, node string) (func(), bool) {
	limit := p.slotsFor(ctx, node)
	if limit <= 0 || p.slots == nil {
		return func() {}, true
	}
	p.slotMu.Lock()
	sem := p.slots[node]
	if sem == nil {
		sem = make(chan struct{}, limit)
		p.slots[node] = sem
	}
	p.slotMu.Unlock()
	select {
	case sem <- struct{}{}:
		return func() { <-sem }, true
	case <-ctx.Done():
		return func() {}, false
	}
}

// ParseUploadSlots parses "box1:4,box3:8" into a node->slots override map.
func ParseUploadSlots(spec string) map[string]int {
	m := map[string]int{}
	for _, part := range strings.Split(spec, ",") {
		id, n, ok := strings.Cut(strings.TrimSpace(part), ":")
		if !ok {
			continue
		}
		if v, err := strconv.Atoi(strings.TrimSpace(n)); err == nil && v > 0 {
			m[strings.TrimSpace(id)] = v
		}
	}
	return m
}
