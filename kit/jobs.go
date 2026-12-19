package kit

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/poweredbyporkers/silo-plugin-common/provision"
)

type Job struct {
	ID          string
	Step        string
	Apply       bool
	Origin      string
	Started     time.Time
	Finished    time.Time
	Status      string
	Err         string
	Credentials []provision.Credential
	phase       string
	done, total int
	lastMove    time.Time
	midLine     bool
	mu          sync.Mutex
	out         bytes.Buffer
	cancel      context.CancelFunc
	now         func() time.Time
}

func (j *Job) clock() time.Time {
	if j.now != nil {
		return j.now()
	}
	return time.Now()
}

func (j *Job) SetCredentials(c []provision.Credential) {
	j.mu.Lock()
	j.Credentials = c
	j.mu.Unlock()
}

func (j *Job) Running() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.Status == "running"
}

func (j *Job) Progress(phase string, done, total int) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.phase, j.done, j.total = phase, done, total
	j.lastMove = j.clock()
}

func (j *Job) Write(p []byte) (int, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.lastMove = j.clock()
	stamp := j.clock().Format("15:04:05") + "  "
	for _, b := range p {
		if !j.midLine {
			j.out.WriteString(stamp)
			j.midLine = true
		}
		j.out.WriteByte(b)
		if b == '\n' {
			j.midLine = false
		}
	}
	return len(p), nil
}

type JobView struct {
	ID          string       `json:"id"`
	Step        string       `json:"step"`
	Apply       bool         `json:"apply"`
	Origin      string       `json:"origin"`
	Status      string       `json:"status"`
	Error       string       `json:"error,omitempty"`
	Started     time.Time    `json:"started"`
	Finished    *time.Time   `json:"finished,omitempty"`
	Phase       string       `json:"phase,omitempty"`
	Done        int          `json:"done"`
	Total       int          `json:"total"`
	LastMove    time.Time    `json:"last_progress"`
	Now         time.Time    `json:"now"`
	Log         string       `json:"log,omitempty"`
	Credentials []credential `json:"credentials,omitempty"`
}

type credential struct {
	User     string `json:"user"`
	Email    string `json:"email"`
	Password string `json:"password"`
}

func (j *Job) summary() JobView {
	v := JobView{ID: j.ID, Step: j.Step, Apply: j.Apply, Origin: j.Origin, Status: j.Status, Error: j.Err, Started: j.Started,
		Phase: j.phase, Done: j.done, Total: j.total, LastMove: j.lastMove, Now: j.clock().UTC()}
	if !j.Finished.IsZero() {
		f := j.Finished
		v.Finished = &f
	}
	return v
}

func (j *Job) Summary() JobView {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.summary()
}

func (j *Job) View() JobView {
	j.mu.Lock()
	defer j.mu.Unlock()
	v := j.summary()
	v.Log = j.out.String()
	for _, c := range j.Credentials {
		v.Credentials = append(v.Credentials, credential{User: c.User, Email: c.Email, Password: c.Password})
	}
	return v
}

type Runner struct {
	mu     sync.Mutex
	jobs   map[string]*Job
	order  []string
	active string
	seq    int
}

var ErrBusy = errors.New("another job is still running")

func NewRunner() *Runner { return &Runner{jobs: map[string]*Job{}} }

type Task func(ctx context.Context, j *Job) error

func (r *Runner) Start(step string, apply bool, t Task) (*Job, error) {
	return r.StartAs(step, apply, "manual", t)
}

func (r *Runner) StartAs(step string, apply bool, origin string, t Task) (*Job, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.active != "" {
		return nil, ErrBusy
	}
	r.seq++
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Hour)
	now := time.Now().UTC()
	j := &Job{ID: fmt.Sprintf("j%d", r.seq), Step: step, Apply: apply, Origin: origin, Started: now, Status: "running", cancel: cancel, phase: "starting", lastMove: now}
	r.jobs[j.ID] = j
	r.order = append(r.order, j.ID)
	for len(r.order) > 30 {
		delete(r.jobs, r.order[0])
		r.order = r.order[1:]
	}
	r.active = j.ID
	go func() {
		defer cancel()
		err := t(ctx, j)
		r.mu.Lock()
		defer r.mu.Unlock()
		j.mu.Lock()
		j.Finished = time.Now().UTC()
		switch {
		case errors.Is(ctx.Err(), context.Canceled):
			j.Status = "cancelled"
		case err != nil:
			j.Status = "failed"
			j.Err = err.Error()
		default:
			j.Status = "done"
		}
		j.phase = ""
		j.mu.Unlock()
		r.active = ""
	}()
	return j, nil
}

func (r *Runner) Get(id string) (*Job, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	j, ok := r.jobs[id]
	return j, ok
}

func (r *Runner) Latest() *Job {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.order) == 0 {
		return nil
	}
	return r.jobs[r.order[len(r.order)-1]]
}

func (r *Runner) Recent() []JobView {
	r.mu.Lock()
	ids := append([]string(nil), r.order...)
	r.mu.Unlock()
	out := make([]JobView, 0, len(ids))
	for i := len(ids) - 1; i >= 0; i-- {
		if j, ok := r.Get(ids[i]); ok {
			out = append(out, j.Summary())
		}
	}
	return out
}

func (r *Runner) Stop(id string) bool {
	j, ok := r.Get(id)
	if !ok || j.cancel == nil {
		return false
	}
	j.cancel()
	return true
}
