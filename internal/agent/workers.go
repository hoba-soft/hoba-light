package agent

import (
	"context"
	"sync"

	"github.com/hoba-soft/hoba-light/internal/config"
)

const defaultWorkers = config.DefaultWorkers

// Each index is processed once. Completion callbacks run on the caller goroutine.
func parallelFiles(ctx context.Context, count, workers int, process func(int), completed func(index, done int)) {
	if count == 0 {
		return
	}
	if workers < 1 {
		workers = defaultWorkers
	}
	workers = min(workers, count)
	jobs := make(chan int)
	finished := make(chan int, workers)
	var group sync.WaitGroup
	for n := 0; n < workers; n++ {
		group.Add(1)
		go func() {
			defer group.Done()
			for index := range jobs {
				if ctx.Err() != nil {
					return
				}
				process(index)
				finished <- index
			}
		}()
	}
	go func() {
		defer func() {
			close(jobs)
			group.Wait()
			close(finished)
		}()
		for index := 0; index < count; index++ {
			select {
			case jobs <- index:
			case <-ctx.Done():
				return
			}
		}
	}()
	done := 0
	for index := range finished {
		done++
		completed(index, done)
	}
}
