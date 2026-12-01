package kv_test

import (
	"context"
	"testing"
	"time"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/kv"
)

func TestMemoryOneTimeGetDel(t *testing.T) {
	m := kv.NewMemory(time.Now)
	ok, err := m.SetNX(context.Background(), "s", "v", time.Minute)
	if err != nil || !ok {
		t.Fatalf("setnx %v %v", ok, err)
	}
	v, err := m.GetDel(context.Background(), "s")
	if err != nil || v != "v" {
		t.Fatalf("getdel %q %v", v, err)
	}
	if _, err := m.GetDel(context.Background(), "s"); err != kv.ErrMiss {
		t.Fatalf("second consume: %v", err)
	}
}

func TestMemoryIncrTTL(t *testing.T) {
	now := time.Now()
	clock := func() time.Time { return now }
	m := kv.NewMemory(clock)
	n, err := m.Incr(context.Background(), "r", time.Minute)
	if err != nil || n != 1 {
		t.Fatalf("%d %v", n, err)
	}
	n, err = m.Incr(context.Background(), "r", time.Minute)
	if err != nil || n != 2 {
		t.Fatalf("%d %v", n, err)
	}
}
