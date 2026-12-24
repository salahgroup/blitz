//go:build windows

package app

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"blitz/internal/client"
)

type jobStatus string

const (
	jobQueued    jobStatus = "queued"
	jobRunning   jobStatus = "running"
	jobDone      jobStatus = "done"
	jobFailed    jobStatus = "failed"
	jobCancelled jobStatus = "cancelled"
)

type job struct {
	id    int
	kind  string
	site  *Site
	title string
	dest  string
	run   func(ctx context.Context, j *job) error

	status  jobStatus
	prog    *client.Progress
	ctx     context.Context
	cancel  context.CancelFunc
	err     string
	files   []string
	output  tail
	elapsed time.Duration
	started time.Time

	speed    float64
	lastSeen int64
	pool     *client.Pool
}

type tail struct {
	mu sync.Mutex
	b  []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p...)
	if n := len(t.b) - 64<<10; n > 0 {
		t.b = append([]byte(nil), t.b[n:]...)
	}
	return len(p), nil
}

func (t *tail) String() string { t.mu.Lock(); defer t.mu.Unlock(); return string(t.b) }

type jobView struct {
	ID      int       `json:"id"`
	Kind    string    `json:"kind"`
	Site    string    `json:"site"`
	Title   string    `json:"title"`
	Dest    string    `json:"dest"`
	Status  jobStatus `json:"status"`
	Bytes   int64     `json:"bytes"`
	Total   int64     `json:"total"`
	Files   int64     `json:"files"`
	Count   int64     `json:"count"`
	Skipped int64     `json:"skipped"`
	Reused  int64     `json:"reused"`
	Deleted int64     `json:"deleted"`
	Check   int64     `json:"check"`
	Checked int64     `json:"checked"`
	Current string    `json:"current"`
	Speed   float64   `json:"speed"`
	Seconds float64   `json:"seconds"`
	Error   string    `json:"error"`
	Failed  []string  `json:"failed"`
	Output  string    `json:"output"`
	Retry   bool      `json:"retry"`
}

func (j *job) view() jobView {
	el := j.elapsed
	if j.status == jobRunning {
		el = time.Since(j.started)
	}
	p := j.prog
	return jobView{ID: j.id, Kind: j.kind, Site: j.site.ID, Title: j.title, Dest: j.dest, Status: j.status,
		Bytes: p.Bytes.Load(), Total: p.TotalBytes.Load(), Files: p.Files.Load(), Count: p.TotalFiles.Load(),
		Reused: p.Reused.Load(), Deleted: p.Deleted.Load(), Check: p.ToCheck.Load(), Checked: p.Checked.Load(),
		Skipped: p.Skipped.Load(), Current: p.Current(), Speed: j.speed, Seconds: el.Seconds(),
		Error: j.err, Failed: j.files, Output: j.output.String(), Retry: j.run != nil}
}

func (a *App) addJob(j *job) *job {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.nextJob++
	j.id = a.nextJob
	j.status = jobQueued
	a.jobs = append(a.jobs, j)
	a.pump()
	return j
}

func (a *App) begin(j *job) {
	j.ctx, j.cancel = context.WithCancel(context.Background())
	j.prog = &client.Progress{}
	j.status, j.started = jobRunning, time.Now()
	j.err, j.files, j.speed, j.lastSeen = "", nil, 0, 0
	j.output = tail{}
}

func (a *App) pump() {
	running := 0
	for _, j := range a.jobs {
		if j.status == jobRunning && j.run != nil {
			running++
		}
	}
	for _, j := range a.jobs {
		if running >= a.store.Settings.Jobs {
			return
		}
		if j.status != jobQueued || j.run == nil {
			continue
		}
		running++
		a.begin(j)
		go func(ctx context.Context) {
			err := j.run(ctx, j)
			a.mu.Lock()
			defer a.mu.Unlock()
			a.finish(j, err)
			a.pump()
		}(j.ctx)
	}
}

func (a *App) finish(j *job, err error) {
	j.elapsed = time.Since(j.started)
	j.speed = 0
	var fe *client.FilesError
	switch {
	case err == nil:
		j.status = jobDone
	case j.ctx.Err() != nil:
		j.status = jobCancelled
	default:
		j.status, j.err = jobFailed, french(err)
		if errors.As(err, &fe) {
			j.err = fmt.Sprintf("%d fichier(s) en échec, le reste est transféré", len(fe.Files))
			for i, f := range fe.Files {
				if i == 200 {
					j.files = append(j.files, fmt.Sprintf("… et %d autres", len(fe.Files)-i))
					break
				}
				j.files = append(j.files, f.Path+" : "+french(f.Err))
			}
		}
	}
	j.cancel()
}

func (a *App) job(id int) *job {
	for _, j := range a.jobs {
		if j.id == id {
			return j
		}
	}
	return nil
}

func (a *App) meter() {
	const every = 500 * time.Millisecond
	for range time.Tick(every) {
		a.mu.Lock()
		for _, j := range a.jobs {
			if j.status == jobRunning {
				b := j.prog.Bytes.Load() - j.prog.Reused.Load()
				now := float64(b-j.lastSeen) / every.Seconds()
				j.lastSeen = b
				if j.speed == 0 {
					j.speed = now
				} else {
					j.speed = 0.75*j.speed + 0.25*now
				}
			}
		}
		a.mu.Unlock()
	}
}
