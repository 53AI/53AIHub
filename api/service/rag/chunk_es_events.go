package rag

import (
	"context"
	"sync"
)

// A commit-level callback avoids a service -> rag -> service import cycle.
// Callers must notify only after their database write has committed; this
// remains an advisory signal, not a substitute for periodic reconciliation.
var ragChunkChangeObserver struct {
	sync.RWMutex
	fn func(context.Context, int64, int64, string)
}

func RegisterRAGChunkChangeObserver(fn func(context.Context, int64, int64, string)) {
	ragChunkChangeObserver.Lock()
	defer ragChunkChangeObserver.Unlock()
	ragChunkChangeObserver.fn = fn
}

func NotifyRAGChunkChange(ctx context.Context, eid, fileID int64, reason string) {
	if eid <= 0 || fileID <= 0 {
		return
	}
	ragChunkChangeObserver.RLock()
	fn := ragChunkChangeObserver.fn
	ragChunkChangeObserver.RUnlock()
	if fn != nil {
		fn(ctx, eid, fileID, reason)
	}
}
