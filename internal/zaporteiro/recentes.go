package zaporteiro

import (
	"sync"
	"time"
)

type recent[V any] struct {
	lifetime time.Duration
	entries  sync.Map
}

func (r *recent[V]) add(key string, value V) bool {
	entry := &value
	if _, known := r.entries.LoadOrStore(key, entry); known {
		return false
	}
	time.AfterFunc(r.lifetime, func() { r.entries.CompareAndDelete(key, entry) })
	return true
}
