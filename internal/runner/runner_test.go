package runner

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestMapKeepsOrder(t *testing.T) {
	items := []int{5, 4, 3, 2, 1, 0}

	got := Map(context.Background(), 3, items, func(_ context.Context, n int) int {
		time.Sleep(time.Duration(n) * 5 * time.Millisecond) // быстрые заканчиваются раньше

		return n * 10
	})

	for i, n := range items {
		if got[i] != n*10 {
			t.Fatalf("got[%d] = %d, ожидалось %d", i, got[i], n*10)
		}
	}
}

func TestMapLimitsParallelism(t *testing.T) {
	for _, jobs := range []int{1, 2, 4} {
		var cur, peak atomic.Int32

		Map(context.Background(), jobs, make([]struct{}, 12), func(context.Context, struct{}) int {
			n := cur.Add(1)

			for {
				p := peak.Load()
				if n <= p || peak.CompareAndSwap(p, n) {
					break
				}
			}

			time.Sleep(5 * time.Millisecond)
			cur.Add(-1)

			return 0
		})

		if int(peak.Load()) > jobs {
			t.Errorf("jobs=%d: одновременно работало %d задач", jobs, peak.Load())
		}

		if jobs > 1 && peak.Load() < 2 {
			t.Errorf("jobs=%d: параллелизма не было", jobs)
		}
	}
}

func TestMapDefaultsAndEmpty(t *testing.T) {
	if got := Map(context.Background(), 0, []int(nil), func(context.Context, int) int { return 1 }); len(got) != 0 {
		t.Fatalf("для пустого списка ожидался пустой результат: %v", got)
	}

	var mu sync.Mutex

	calls := 0

	got := Map(context.Background(), -5, []int{1, 2, 3}, func(_ context.Context, n int) int {
		mu.Lock()
		calls++
		mu.Unlock()

		return n
	})

	if calls != 3 || len(got) != 3 {
		t.Fatalf("calls=%d, got=%v", calls, got)
	}
}

func TestMapPassesContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	got := Map(ctx, 2, []int{1, 2}, func(ctx context.Context, _ int) error { return ctx.Err() })
	for _, err := range got {
		if err == nil {
			t.Fatal("контекст не передан в задачу")
		}
	}
}
