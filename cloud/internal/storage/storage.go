package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

var ErrNotFound = errors.New("object not found")

type ObjectInfo struct {
	Key      string
	Size     int64
	Checksum string
}

type ObjectStore interface {
	Head(ctx context.Context, key string) (ObjectInfo, error)
	Get(ctx context.Context, key string) (io.ReadCloser, ObjectInfo, error)
	Put(ctx context.Context, key string, body io.Reader, size int64, contentType string) error
	PresignGet(ctx context.Context, key string, expiry time.Duration) (string, error)
	TenantPrefix(tenantID uuid.UUID) string
}

// MemoryStore is an in-process object store for tests.
type MemoryStore struct {
	mu     sync.Mutex
	prefix string
	objects map[string][]byte
	sums    map[string]string
}

func NewMemoryStore(prefix string) *MemoryStore {
	return &MemoryStore{
		prefix:  strings.Trim(prefix, "/"),
		objects: map[string][]byte{},
		sums:    map[string]string{},
	}
}

func (m *MemoryStore) Head(_ context.Context, key string) (ObjectInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.objects[key]
	if !ok {
		return ObjectInfo{}, ErrNotFound
	}
	return ObjectInfo{Key: key, Size: int64(len(b)), Checksum: m.sums[key]}, nil
}

func (m *MemoryStore) Get(_ context.Context, key string) (io.ReadCloser, ObjectInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.objects[key]
	if !ok {
		return nil, ObjectInfo{}, ErrNotFound
	}
	info := ObjectInfo{Key: key, Size: int64(len(b)), Checksum: m.sums[key]}
	return io.NopCloser(strings.NewReader(string(b))), info, nil
}

func (m *MemoryStore) Put(_ context.Context, key string, body io.Reader, _ int64, _ string) error {
	b, err := io.ReadAll(body)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.objects[key] = b
	m.sums[key] = ""
	return nil
}

func (m *MemoryStore) PresignGet(_ context.Context, key string, _ time.Duration) (string, error) {
	return "memory://" + key, nil
}

func (m *MemoryStore) TenantPrefix(tenantID uuid.UUID) string {
	return TenantPrefix(m.prefix, tenantID)
}

func (m *MemoryStore) Seed(key, checksum string, data []byte) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.objects[key] = data
	m.sums[key] = checksum
}

func TenantPrefix(global string, tenantID uuid.UUID) string {
	parts := make([]string, 0, 3)
	if p := strings.Trim(global, "/"); p != "" {
		parts = append(parts, p)
	}
	parts = append(parts, "tenants", tenantID.String())
	return strings.Join(parts, "/")
}

func JoinKey(parts ...string) string {
	clean := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.Trim(p, "/")
		if p != "" {
			clean = append(clean, p)
		}
	}
	return strings.Join(clean, "/")
}

func DerivedKey(prefix string, recordingID uuid.UUID, name string) string {
	return JoinKey(prefix, "derived", recordingID.String(), name)
}

func ChecksumMatch(expected, actual string) bool {
	expected = strings.Trim(strings.ToLower(strings.TrimSpace(expected)), `"`)
	actual = strings.Trim(strings.ToLower(strings.TrimSpace(actual)), `"`)
	if expected == "" || actual == "" {
		return true
	}
	return expected == actual
}

func MissingKeyError(key string) error {
	return fmt.Errorf("%w: %s", ErrNotFound, key)
}
