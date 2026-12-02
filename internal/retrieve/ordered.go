package retrieve

import (
	"context"
	"sync"
)

// runOrdered fetches tasks 0..n-1 with up to workers in parallel and commits
// the results strictly in task order, so a checkpoint never skips over a
// block that is not stored yet. At most 2×workers results wait in memory.
// The first error stops everything and is returned.
func runOrdered[T any](ctx context.Context, n, workers int, fetch func(context.Context, int) (T, error), commit func(int, T) error) error {
	if n <= 0 {
		return nil
	}
	if workers < 1 {
		workers = 1
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	type result struct {
		i   int
		v   T
		err error
	}
	out := make(chan result, workers*2)
	slots := make(chan struct{}, workers*2) // fetched but not yet committed
	work := make(chan int)

	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range work {
				v, err := fetch(ctx, i)
				select {
				case out <- result{i, v, err}:
				case <-ctx.Done():
					return
				}
			}
		}()
	}
	go func() {
		defer close(work)
		for i := 0; i < n; i++ {
			select {
			case slots <- struct{}{}:
			case <-ctx.Done():
				return
			}
			select {
			case work <- i:
			case <-ctx.Done():
				return
			}
		}
	}()
	go func() {
		wg.Wait()
		close(out)
	}()

	pending := map[int]T{}
	next := 0
	var firstErr error
	for r := range out {
		if firstErr != nil {
			continue
		}
		if r.err != nil {
			firstErr = r.err
			cancel()
			continue
		}
		pending[r.i] = r.v
		for {
			v, ok := pending[next]
			if !ok {
				break
			}
			delete(pending, next)
			if err := commit(next, v); err != nil {
				firstErr = err
				cancel()
				break
			}
			next++
			<-slots
		}
	}
	if firstErr != nil {
		return firstErr
	}
	if next < n {
		return ctx.Err()
	}
	return nil
}
