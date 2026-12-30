package zaporteiro

import (
	"sync"
	"time"
)

type recent[V any] struct {
	lifetime time.Duration
	entries  sync.Map
}

type recentEntry[V any] struct {
	value  V
	expiry *time.Timer
}

func (r *recent[V]) add(key string, value V) bool {
	entry := &recentEntry[V]{value: value}
	entry.expiry = time.AfterFunc(r.lifetime, func() { r.entries.CompareAndDelete(key, entry) })
	if _, known := r.entries.LoadOrStore(key, entry); known {
		entry.expiry.Stop()
		return false
	}
	return true
}

func (r *recent[V]) take(key string) (value V, found bool) {
	stored, found := r.entries.LoadAndDelete(key)
	if !found {
		return value, false
	}
	entry := stored.(*recentEntry[V])
	entry.expiry.Stop()
	return entry.value, true
}
