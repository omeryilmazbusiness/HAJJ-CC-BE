package kv

import (
	"context"
	"sync"
	"time"
)

type memEntry struct {
	value string
	exp   time.Time
}

// Memory is a process-local Store for tests and single-node development.
type Memory struct {
	mu   sync.Mutex
	data map[string]memEntry
	now  func() time.Time
	// purged is when expired entries were last thrown away.
	purged time.Time
}

// NewMemory builds an in-process KV.
func NewMemory(now func() time.Time) *Memory {
	if now == nil {
		now = time.Now
	}
	return &Memory{data: map[string]memEntry{}, now: now}
}

func (m *Memory) SetNX(_ context.Context, key, value string, ttl time.Duration) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.purgeLocked()
	if e, ok := m.data[key]; ok && e.exp.After(m.now()) {
		return false, nil
	}
	m.data[key] = memEntry{value: value, exp: m.now().Add(ttl)}
	return true, nil
}

func (m *Memory) Get(_ context.Context, key string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.purgeLocked()
	e, ok := m.data[key]
	if !ok || !e.exp.After(m.now()) {
		return "", ErrMiss
	}
	return e.value, nil
}

func (m *Memory) GetDel(_ context.Context, key string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.purgeLocked()
	e, ok := m.data[key]
	if !ok || !e.exp.After(m.now()) {
		return "", ErrMiss
	}
	delete(m.data, key)
	return e.value, nil
}

func (m *Memory) Incr(_ context.Context, key string, ttl time.Duration) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.purgeLocked()
	now := m.now()
	e, ok := m.data[key]
	var n int64
	if !ok || !e.exp.After(now) {
		n = 1
		m.data[key] = memEntry{value: "1", exp: now.Add(ttl)}
		return n, nil
	}
	// parse count
	for _, ch := range e.value {
		if ch < '0' || ch > '9' {
			n = 0
			break
		}
		n = n*10 + int64(ch-'0')
	}
	n++
	e.value = itoa(n)
	m.data[key] = e
	return n, nil
}

func (m *Memory) Ping(context.Context) error { return nil }
func (m *Memory) Close() error               { return nil }

// purgeEvery bounds how often everything is looked through: under many requests
// that would cost more than the requests. Expired entries are never answered with.
const purgeEvery = 5 * time.Second

func (m *Memory) purgeLocked() {
	now := m.now()
	if d := now.Sub(m.purged); d >= 0 && d < purgeEvery {
		return
	}
	m.purged = now
	for k, e := range m.data {
		if !e.exp.After(now) {
			delete(m.data, k)
		}
	}
}

func itoa(n int64) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
