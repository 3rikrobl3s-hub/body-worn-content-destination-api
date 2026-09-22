package camera

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// Item is one un-acked or recently acked local alert.
type Item struct {
	LocalID      string    `json:"localId"`
	Class        string    `json:"class"`
	Zone         string    `json:"zone"`
	CameraTime   time.Time `json:"cameraTime"`
	MonoOffsetMs int64     `json:"monoOffsetMs"`
	Enqueued     time.Time `json:"enqueued"`
	Last         time.Time `json:"last"`
	Count        int       `json:"count"`
	ClipStatus   string    `json:"clipStatus"`
	ClipPath     string    `json:"clipPath"`
	ClipReason   string    `json:"clipReason"`
	ObjectKey    string    `json:"objectKey"`
	Acked        bool      `json:"acked"`
	Attempts     int       `json:"attempts"`
	ClipBody     []byte    `json:"-"`
}

type queueFile struct {
	Items []Item `json:"items"`
}

// Queue is the on-camera durable buffer. An empty path keeps items in memory.
type Queue struct {
	path  string
	mu    sync.Mutex
	items []Item
}

// OpenQueue loads a queue from path. An empty path is memory-only.
func OpenQueue(path string) (*Queue, error) {
	q := &Queue{path: path}
	if path == "" {
		return q, nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return q, nil
		}
		return nil, err
	}
	var f queueFile
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, err
	}
	q.items = f.Items
	return q, nil
}

// Dir is the folder clip files are written into. Empty when the queue is memory-only.
func (q *Queue) Dir() string {
	if q == nil || q.path == "" {
		return ""
	}
	return filepath.Dir(q.path)
}

// Put inserts or replaces by local id. An already-acked item stays acked.
func (q *Queue) Put(it Item) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	for i := range q.items {
		if q.items[i].LocalID == it.LocalID {
			if q.items[i].Acked {
				it.Acked = true
			}
			if it.ClipBody == nil {
				it.ClipBody = q.items[i].ClipBody
			}
			q.items[i] = it
			return q.flushLocked()
		}
	}
	q.items = append(q.items, it)
	return q.flushLocked()
}

// Touch updates an open alert in place and does not publish a new id.
func (q *Queue) Touch(id string, at time.Time, count int) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	for i := range q.items {
		if q.items[i].LocalID == id {
			q.items[i].Last = at
			q.items[i].Count = count
			return q.flushLocked()
		}
	}
	return nil
}

// Get copies one item.
func (q *Queue) Get(id string) (Item, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, it := range q.items {
		if it.LocalID == id {
			return it, true
		}
	}
	return Item{}, false
}

// Pending returns unacked items, oldest first.
func (q *Queue) Pending() []Item {
	q.mu.Lock()
	defer q.mu.Unlock()
	out := make([]Item, 0, len(q.items))
	for _, it := range q.items {
		if !it.Acked {
			out = append(out, it)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].Enqueued.Before(out[j].Enqueued)
	})
	return out
}

// Unacked is the pending depth reported on heartbeat.
func (q *Queue) Unacked() int {
	return len(q.Pending())
}

// Ack marks an item done. It leaves the durable log until Compact.
func (q *Queue) Ack(id string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	for i := range q.items {
		if q.items[i].LocalID == id {
			q.items[i].Acked = true
		}
	}
	return q.flushLocked()
}

// Compact drops acked items only. Unacked alerts stay.
func (q *Queue) Compact() error {
	q.mu.Lock()
	defer q.mu.Unlock()
	keep := make([]Item, 0, len(q.items))
	for _, it := range q.items {
		if !it.Acked {
			keep = append(keep, it)
		}
	}
	q.items = keep
	return q.flushLocked()
}

func (q *Queue) flushLocked() error {
	if q.path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(q.path), 0o755); err != nil {
		return err
	}
	b, err := json.Marshal(queueFile{Items: q.items})
	if err != nil {
		return err
	}
	tmp := q.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, q.path)
}
