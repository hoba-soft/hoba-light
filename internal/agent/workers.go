package agent

import (
	"context"
	"sync"

	"github.com/hoba-soft/hoba-light/internal/config"
	"github.com/hoba-soft/hoba-light/internal/sourceplugin"
)

type sourceFile struct {
	name   string
	entry  sourceplugin.Entry
	err    error
	result backupFileResult
}

// Discovery appends without waiting for file I/O. Each worker owns a single
// result at a time. The caller reads results in discovery order after finish.
type backupPool struct {
	ctx      context.Context
	limit    int
	process  func(*sourceFile) backupFileResult
	progress func(progressUpdate)
	group    sync.WaitGroup

	mu        sync.Mutex
	available *sync.Cond
	files     []*sourceFile
	next      int
	update    progressUpdate
	added     map[string]bool
}

func newBackupPool(ctx context.Context, limit int, root string, process func(*sourceFile) backupFileResult, progress func(progressUpdate)) *backupPool {
	if limit < 1 {
		limit = config.DefaultWorkers
	}
	p := &backupPool{
		ctx: ctx, limit: limit, process: process, progress: progress,
		update: progressUpdate{operation: "Backup", scanning: true},
		added:  make(map[string]bool),
	}
	p.available = sync.NewCond(&p.mu)
	p.report(root)
	return p
}

func (p *backupPool) report(name string) {
	if p.progress != nil {
		p.update.current = name
		p.progress(p.update)
	}
}

func (p *backupPool) scanFailure(name string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.update.errors++
	p.report(name)
}

func (p *backupPool) enqueue(name string, entry sourceplugin.Entry, err error) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.ctx.Err(); err != nil {
		return err
	}
	p.files = append(p.files, &sourceFile{name: name, entry: entry, err: err})
	if len(p.files) <= p.limit {
		p.group.Go(p.work)
	}
	p.update.total = len(p.files)
	p.report(name)
	p.available.Signal()
	return p.ctx.Err()
}

func (p *backupPool) take() *sourceFile {
	p.mu.Lock()
	defer p.mu.Unlock()
	for p.next == len(p.files) && p.update.scanning && p.ctx.Err() == nil {
		p.available.Wait()
	}
	if p.ctx.Err() != nil || p.next == len(p.files) {
		return nil
	}
	file := p.files[p.next]
	p.next++
	return file
}

func (p *backupPool) work() {
	for file := p.take(); file != nil; file = p.take() {
		file.result = p.process(file)
		p.mu.Lock()
		p.update.done++
		if file.result.err != nil {
			p.update.errors++
		}
		for id, size := range file.result.writes.added {
			if !p.added[id] {
				p.added[id] = true
				p.update.addedBytes += size
			}
		}
		p.report(file.name)
		p.mu.Unlock()
	}
}

func (p *backupPool) finish(root string, scanErr error) error {
	p.mu.Lock()
	p.update.scanning = false
	if scanErr == nil {
		p.report(root)
	}
	p.available.Broadcast()
	p.mu.Unlock()
	p.group.Wait()
	if scanErr != nil {
		return scanErr
	}
	return p.ctx.Err()
}
