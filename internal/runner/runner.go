// Package runner выполняет задачи по репозиториям в пуле воркеров, см. docs/spec.md, §4.
package runner

import (
	"context"
	"sync"
)

// DefaultJobs — параллелизм по умолчанию.
const DefaultJobs = 4

// Map вызывает fn для каждого элемента items не более чем в jobs потоках и
// возвращает результаты в порядке items (не в порядке завершения). Значение
// jobs меньше 1 означает DefaultJobs.
//
// Map не прерывает остальные задачи при сбое одной: fn сама превращает ошибку
// в результат. Отмена ctx передаётся в fn, новые задачи после неё всё равно
// запускаются — fn должна быстро вернуться, увидев отменённый контекст.
func Map[T, R any](ctx context.Context, jobs int, items []T, fn func(context.Context, T) R) []R {
	out := make([]R, len(items))

	if jobs < 1 {
		jobs = DefaultJobs
	}

	if jobs > len(items) {
		jobs = len(items)
	}

	idx := make(chan int)

	var wg sync.WaitGroup

	for range jobs {
		wg.Add(1)

		go func() {
			defer wg.Done()

			for i := range idx {
				out[i] = fn(ctx, items[i])
			}
		}()
	}

	for i := range items {
		idx <- i
	}

	close(idx)
	wg.Wait()

	return out
}
