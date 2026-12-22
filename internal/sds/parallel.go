package sds

import (
	"runtime"
	"sync"
	"sync/atomic"
)

// parallel calls work(i) for every i in [0, n), using up to one goroutine per
// CPU, and returns the first error. newWorker runs once in each goroutine, so
// that workers can keep buffers between calls.
//
// If a worker panics, so does parallel. Left alone in its goroutine, the panic
// would take down the whole server instead of failing one request.
func parallel(n int, newWorker func() (work func(i int) error)) error {
	var (
		next     atomic.Int64
		failed   sync.Once
		firstErr error
		panicked any
		wg       sync.WaitGroup
	)
	stop := func() { next.Store(int64(n)) }
	for range min(n, runtime.GOMAXPROCS(0)) {
		wg.Go(func() {
			defer func() {
				if p := recover(); p != nil {
					failed.Do(func() { panicked = p })
					stop()
				}
			}()
			work := newWorker()
			for i := int(next.Add(1)) - 1; i < n; i = int(next.Add(1)) - 1 {
				if err := work(i); err != nil {
					failed.Do(func() { firstErr = err })
					stop()
					return
				}
			}
		})
	}
	wg.Wait()
	if panicked != nil {
		panic(panicked)
	}
	return firstErr
}
