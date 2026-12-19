package kit

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestRunnerRunsOneJobAtATimeAndReportsResult(t *testing.T) {
	r := NewRunner()
	release := make(chan struct{})
	j, err := r.Start("rows", false, func(ctx context.Context, j *Job) error {
		j.Write([]byte("working\n"))
		<-release
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Start("rows", false, func(context.Context, *Job) error { return nil }); !errors.Is(err, ErrBusy) {
		t.Fatalf("second job: %v", err)
	}
	close(release)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && j.View().Status == "running" {
		time.Sleep(10 * time.Millisecond)
	}
	if v := j.View(); v.Status != "done" || !strings.HasSuffix(v.Log, "  working\n") {
		t.Fatalf("view=%+v", v)
	}
	j2, err := r.Start("rows", false, func(context.Context, *Job) error { return errors.New("boom") })
	if err != nil {
		t.Fatal(err)
	}
	for time.Now().Before(deadline) && j2.View().Status == "running" {
		time.Sleep(10 * time.Millisecond)
	}
	if v := j2.View(); v.Status != "failed" || v.Error != "boom" {
		t.Fatalf("view=%+v", v)
	}
}

func TestCancelStopsARunningJob(t *testing.T) {
	r := NewRunner()
	j, _ := r.Start("history", true, func(ctx context.Context, j *Job) error {
		<-ctx.Done()
		return ctx.Err()
	})
	if !r.Stop(j.ID) {
		t.Fatal("stop failed")
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && j.View().Status == "running" {
		time.Sleep(10 * time.Millisecond)
	}
	if j.View().Status != "cancelled" {
		t.Fatalf("status=%s", j.View().Status)
	}
}

func TestProgressAndRecentRuns(t *testing.T) {
	r := NewRunner()
	release := make(chan struct{})
	j, _ := r.StartAs("sync", true, "hourly", func(ctx context.Context, j *Job) error {
		j.Progress("Uploading artwork: Movies", 3, 10)
		<-release
		return nil
	})
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && j.Summary().Done != 3 {
		time.Sleep(5 * time.Millisecond)
	}
	if v := j.Summary(); v.Phase != "Uploading artwork: Movies" || v.Total != 10 || v.Origin != "hourly" || v.Log != "" {
		t.Fatalf("summary=%+v", v)
	}
	close(release)
	for time.Now().Before(deadline) && j.Running() {
		time.Sleep(5 * time.Millisecond)
	}
	if rec := r.Recent(); len(rec) != 1 || rec[0].Status != "done" || rec[0].Phase != "" {
		t.Fatalf("recent=%+v", rec)
	}
}
