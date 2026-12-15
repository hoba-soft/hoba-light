package agent

import (
	"context"
	"fmt"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/hoba-soft/hoba-light/internal/config"
	"github.com/hoba-soft/hoba-light/internal/sourceplugin"
)

func TestBackupPoolBoundAndCompletion(t *testing.T) {
	const count = 23
	for _, limit := range []int{1, 3, 100, 0} {
		t.Run(fmt.Sprint(limit), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				release := make(chan struct{})
				var started atomic.Int32
				var calls [count]atomic.Int32
				var last progressUpdate
				pool := newBackupPool(t.Context(), limit, "root", func(file *sourceFile) backupFileResult {
					calls[file.entry.ID].Add(1)
					started.Add(1)
					<-release
					return backupFileResult{id: file.name}
				}, func(update progressUpdate) {
					if update.done < last.done || update.done > last.done+1 || update.done > update.total {
						t.Errorf("progress changed from %+v to %+v", last, update)
					}
					last = update
				})
				for i := range count {
					entry := sourceplugin.Entry{ID: uint64(i)}
					must(t, pool.enqueue(fmt.Sprint(i), entry, nil))
				}
				synctest.Wait()
				want := min(limit, count)
				if limit == 0 {
					want = config.DefaultWorkers
				}
				if got := int(started.Load()); got != want {
					t.Errorf("started %d workers, want %d", got, want)
				}
				close(release)
				must(t, pool.finish("root", nil))
				if last.scanning || last.done != count || last.total != count {
					t.Errorf("final progress %+v", last)
				}
				for i := range calls {
					if n := calls[i].Load(); n != 1 {
						t.Errorf("file %d processed %d times", i, n)
					}
				}
			})
		})
	}
}

func TestBackupPoolTraversalOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		pool := newBackupPool(t.Context(), 2, "root", func(file *sourceFile) backupFileResult {
			if file.name == "first" {
				<-release
			}
			return backupFileResult{id: file.name, writes: backupFileWrites{added: map[string]int64{"shared": 7}}}
		}, nil)
		names := []string{"first", "second", "third"}
		for _, name := range names {
			must(t, pool.enqueue(name, sourceplugin.Entry{}, nil))
		}
		synctest.Wait()
		if pool.update.done != 2 {
			t.Errorf("expected two completions before first file, got %d", pool.update.done)
		}
		close(release)
		must(t, pool.finish("root", nil))
		var agent Agent
		var session Session
		var summary backupSummary
		agent.reduceBackupFiles(&session, pool.files, pool.update.addedBytes, &summary, nil)
		if !slices.Equal(session.Files, names) || summary.addedBytes != 7 {
			t.Fatalf("files %v, summary %+v", session.Files, summary)
		}
	})
}

func TestBackupPoolCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var calls atomic.Int32
		pool := newBackupPool(ctx, 2, "root", func(*sourceFile) backupFileResult {
			calls.Add(1)
			<-ctx.Done()
			return backupFileResult{err: ctx.Err()}
		}, nil)
		for i := range 5 {
			must(t, pool.enqueue(fmt.Sprint(i), sourceplugin.Entry{}, nil))
		}
		synctest.Wait()
		cancel()
		if err := pool.enqueue("late", sourceplugin.Entry{}, nil); err != context.Canceled {
			t.Errorf("enqueue returned %v", err)
		}
		if err := pool.finish("root", nil); err != context.Canceled {
			t.Errorf("finish returned %v", err)
		}
		if calls.Load() != 2 || pool.update.done != 2 || pool.update.errors != 2 {
			t.Errorf("calls %d, progress %+v", calls.Load(), pool.update)
		}
	})
}

func TestBackupPoolEmpty(t *testing.T) {
	pool := newBackupPool(t.Context(), 4, "root", nil, nil)
	must(t, pool.finish("root", nil))
	if pool.update.scanning || pool.update.total != 0 || pool.update.done != 0 {
		t.Fatalf("empty progress %+v", pool.update)
	}
}
