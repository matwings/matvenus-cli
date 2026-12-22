package credentials

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"testing"
)

type memoryParts struct {
	values   map[string][]byte
	writes   int
	failAt   int
	prewrite bool
}

func (p *memoryParts) Read(_ context.Context, target string) ([]byte, error) {
	return append([]byte(nil), p.values[target]...), nil
}
func (p *memoryParts) Write(_ context.Context, target string, data []byte) error {
	p.writes++
	if p.writes == p.failAt {
		if p.prewrite {
			return errNativeWriteNotStarted
		}
		p.values[target] = append([]byte(nil), data...)
		return errors.New("Dropped receipt")
	}
	if len(data) > credentialChunkSize {
		return errors.New("Native blob limit exceeded")
	}
	p.values[target] = append([]byte(nil), data...)
	return nil
}
func (p *memoryParts) Delete(_ context.Context, target string) error {
	delete(p.values, target)
	return nil
}

func TestNativeChunksLargeRecordIsolationAndCleanup(t *testing.T) {
	ctx := context.Background()
	p := &memoryParts{values: map[string][]byte{}}
	v := chunkedVault{parts: p}
	origin, slot := "https://a.example", "one"
	for _, size := range []int{1, 2560, 2561, 4096, 16384} {
		data := bytes.Repeat([]byte{0x83}, size)
		if err := v.Set(ctx, origin, slot, data); err != nil {
			t.Fatal(err)
		}
		if got, err := v.Get(ctx, origin, slot); err != nil || !bytes.Equal(got, data) {
			t.Fatal("Native assembly mismatch", err)
		}
		if got, err := v.Get(ctx, "https://b.example", slot); err != nil || len(got) != 0 {
			t.Fatal("Origin leak", err)
		}
		if got, err := v.Get(ctx, origin, "two"); err != nil || len(got) != 0 {
			t.Fatal("Generation leak", err)
		}
		if err := v.Delete(ctx, origin, slot); err != nil || len(p.values) != 0 {
			t.Fatal("Cleanup left native parts", err)
		}
	}
}
func TestNativeChunksPartialWriteAndMissingManifest(t *testing.T) {
	ctx := context.Background()
	for _, failure := range []struct {
		index    int
		prewrite bool
	}{{1, true}, {2, true}, {2, false}, {4, true}, {4, false}} {
		t.Run(fmt.Sprint(failure), func(t *testing.T) {
			p := &memoryParts{values: map[string][]byte{}, failAt: failure.index, prewrite: failure.prewrite}
			v := chunkedVault{parts: p}
			err := v.Set(ctx, "https://a.example", "one", bytes.Repeat([]byte("k"), 6000))
			if err == nil {
				t.Fatal("Write failure ignored")
			}
			if errors.Is(err, errNativeWriteNotStarted) != (failure.index == 1 && failure.prewrite) {
				t.Fatal("Partial write incorrectly forgot cleanup intent")
			}
			if err := v.Delete(ctx, "https://a.example", "one"); err != nil || len(p.values) != 0 {
				t.Fatal("Partial native items remain", err)
			}
		})
	}
}
func TestNativeChunksRejectCorruption(t *testing.T) {
	p := &memoryParts{values: map[string][]byte{}}
	v := chunkedVault{parts: p}
	ctx := context.Background()
	if err := v.Set(ctx, "https://a.example", "one", []byte("key")); err != nil {
		t.Fatal(err)
	}
	base := nativeTarget("https://a.example", "one")
	p.values[base+"/0"] = []byte("bad")
	if data, err := v.Get(ctx, "https://a.example", "one"); err == nil || len(data) != 0 {
		t.Fatal("Accepted corrupt credential")
	}
	delete(p.values, base+"/0")
	if data, err := v.Get(ctx, "https://a.example", "one"); err == nil || len(data) != 0 {
		t.Fatal("Accepted missing chunk")
	}
}
