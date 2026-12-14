package jobs

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/store"
)

type memRecorder struct {
	mu   sync.Mutex
	runs []run
}

type run struct {
	job string
	ok  bool
	msg string
}

func (m *memRecorder) Record(_ context.Context, job string, _, _ time.Time, ok bool, msg string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.runs = append(m.runs, run{job, ok, msg})
	return nil
}

func (m *memRecorder) snapshot() []run {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]run(nil), m.runs...)
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not reached in time")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestAddValidates(t *testing.T) {
	s := New(nil, nil)
	noop := func(context.Context) (string, error) { return "", nil }
	if err := s.Add(Job{Name: "", Interval: time.Second, Run: noop}); err == nil {
		t.Fatal("empty name accepted")
	}
	if err := s.Add(Job{Name: "a", Interval: 0, Run: noop}); err == nil {
		t.Fatal("zero interval accepted")
	}
	if err := s.Add(Job{Name: "a", Interval: time.Second, Run: noop}); err != nil {
		t.Fatal(err)
	}
	if err := s.Add(Job{Name: "a", Interval: time.Second, Run: noop}); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("duplicate: got %v", err)
	}
}

func TestRunNowRecordsResult(t *testing.T) {
	rec := &memRecorder{}
	s := New(rec, nil)
	s.Add(Job{Name: "ok", Interval: time.Hour, Run: func(context.Context) (string, error) { return "fertig", nil }})
	s.Add(Job{Name: "bad", Interval: time.Hour, Run: func(context.Context) (string, error) { return "", errors.New("kaputt") }})

	if err := s.RunNow("ok"); !errors.Is(err, ErrNotStarted) {
		t.Fatalf("before start: got %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer func() { cancel(); s.Wait() }()
	s.Start(ctx)

	if err := s.RunNow("missing"); !errors.Is(err, ErrUnknownJob) {
		t.Fatalf("unknown job: got %v", err)
	}
	s.RunNow("ok")
	s.RunNow("bad")
	waitFor(t, func() bool { return len(rec.snapshot()) == 2 })

	byJob := map[string]run{}
	for _, r := range rec.snapshot() {
		byJob[r.job] = r
	}
	if r := byJob["ok"]; !r.ok || r.msg != "fertig" {
		t.Fatalf("ok run: %+v", r)
	}
	if r := byJob["bad"]; r.ok || r.msg != "kaputt" {
		t.Fatalf("bad run: %+v", r)
	}
	st := s.Status()
	if len(st) != 2 || st[0].Name != "ok" || !st[0].LastOK || st[1].LastOK || st[1].LastMessage != "kaputt" {
		t.Fatalf("status: %+v", st)
	}
}

func TestJobNeverRunsTwiceAtOnce(t *testing.T) {
	release := make(chan struct{})
	var running, maxRunning atomic.Int32
	s := New(nil, nil)
	s.Add(Job{Name: "slow", Interval: time.Hour, Run: func(context.Context) (string, error) {
		n := running.Add(1)
		if n > maxRunning.Load() {
			maxRunning.Store(n)
		}
		<-release
		running.Add(-1)
		return "", nil
	}})
	ctx, cancel := context.WithCancel(context.Background())
	defer func() { cancel(); s.Wait() }()
	s.Start(ctx)

	if err := s.RunNow("slow"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return s.Status()[0].Running })
	if err := s.RunNow("slow"); !errors.Is(err, ErrRunning) {
		t.Fatalf("second start: got %v", err)
	}
	close(release)
	waitFor(t, func() bool { return !s.Status()[0].Running })
	if maxRunning.Load() != 1 {
		t.Fatalf("ran %d times at once", maxRunning.Load())
	}
}

func TestPanicIsRecovered(t *testing.T) {
	rec := &memRecorder{}
	s := New(rec, nil)
	s.Add(Job{Name: "panic", Interval: time.Hour, Run: func(context.Context) (string, error) { panic("boom") }})
	ctx, cancel := context.WithCancel(context.Background())
	defer func() { cancel(); s.Wait() }()
	s.Start(ctx)
	s.RunNow("panic")
	waitFor(t, func() bool { return len(rec.snapshot()) == 1 })
	if r := rec.snapshot()[0]; r.ok || r.msg != "panic: boom" {
		t.Fatalf("panic run: %+v", r)
	}
}

func TestTickerRunsJob(t *testing.T) {
	var count atomic.Int32
	s := New(nil, nil)
	s.Add(Job{Name: "tick", Interval: 10 * time.Millisecond, Run: func(context.Context) (string, error) {
		count.Add(1)
		return "", nil
	}})
	ctx, cancel := context.WithCancel(context.Background())
	s.Start(ctx)
	waitFor(t, func() bool { return count.Load() >= 2 })
	cancel()
	s.Wait()
}

func TestIntervalFuncIsAskedBeforeEachWait(t *testing.T) {
	var count atomic.Int32
	var interval atomic.Int64
	interval.Store(int64(time.Hour))
	s := New(nil, nil)
	s.Add(Job{
		Name:         "dyn",
		Interval:     time.Hour,
		IntervalFunc: func() time.Duration { return time.Duration(interval.Load()) },
		Run: func(context.Context) (string, error) {
			count.Add(1)
			return "", nil
		},
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer func() { cancel(); s.Wait() }()
	// Das feste Intervall ist eine Stunde; läuft der Job trotzdem mehrfach, hat er das kurze
	// Intervall aus der Funktion genommen.
	interval.Store(int64(10 * time.Millisecond))
	s.Start(ctx)
	waitFor(t, func() bool { return count.Load() >= 2 })
	if got := s.Status()[0].IntervalSec; got != 0 {
		t.Fatalf("status interval: %d", got)
	}

	// 0 oder weniger heißt: das feste Intervall gilt.
	j := Job{Interval: time.Minute, IntervalFunc: func() time.Duration { return 0 }}
	if j.currentInterval() != time.Minute {
		t.Fatal("fallback to Interval")
	}
}

func TestSQLRecorder(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	r := SQLRecorder{DB: db}
	if err := r.Record(context.Background(), "job", time.Unix(1, 0), time.Unix(2, 0), true, "gut"); err != nil {
		t.Fatal(err)
	}
	var job, msg string
	var ok bool
	if err := db.QueryRow("SELECT job, ok, message FROM job_runs").Scan(&job, &ok, &msg); err != nil {
		t.Fatal(err)
	}
	if job != "job" || !ok || msg != "gut" {
		t.Fatalf("row: %s %v %s", job, ok, msg)
	}
}

func TestQuietJobSkipsEmptySuccess(t *testing.T) {
	rec := &memRecorder{}
	s := New(rec, nil)
	var msg atomic.Value
	msg.Store("")
	var fail atomic.Bool
	var calls atomic.Int32
	s.Add(Job{Name: "q", Interval: 30 * time.Minute, Quiet: true, Run: func(context.Context) (string, error) {
		calls.Add(1)
		if fail.Load() {
			return "", errors.New("kaputt")
		}
		return msg.Load().(string), nil
	}})
	ctx, cancel := context.WithCancel(context.Background())
	defer func() { cancel(); s.Wait() }()
	s.Start(ctx)

	runOnce := func() {
		n := calls.Load()
		waitFor(t, func() bool { return s.RunNow("q") == nil })
		waitFor(t, func() bool { return calls.Load() > n && !s.Status()[0].Running })
	}
	runOnce()
	msg.Store("1 plan started")
	runOnce()
	msg.Store("")
	fail.Store(true)
	runOnce()
	waitFor(t, func() bool { return len(rec.snapshot()) == 2 })
	got := rec.snapshot()
	if got[0].msg != "1 plan started" || got[1].ok {
		t.Fatalf("recorded: %+v", got)
	}
}

func TestFirstWait(t *testing.T) {
	day, stagger := 24*time.Hour, time.Minute
	cases := []struct {
		name     string
		interval time.Duration
		elapsed  time.Duration
		known    bool
		want     time.Duration
	}{
		{"short interval unchanged", 30 * time.Second, 0, false, 30 * time.Second},
		{"never ran", day, 0, false, stagger},
		{"ran 2 hours ago", day, 2 * time.Hour, true, 22 * time.Hour},
		{"overdue", day, 3 * day, true, stagger},
		{"almost due", day, day - 10*time.Second, true, stagger},
		{"clock went back", day, -time.Hour, true, day},
	}
	for _, c := range cases {
		if got := firstWait(c.interval, stagger, c.elapsed, c.known); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

type fakeHistory map[string]time.Time

func (h fakeHistory) LastSuccess(_ context.Context, job string) (time.Time, bool, error) {
	t, ok := h[job]
	return t, ok, nil
}

// Ein täglicher Job, der seit einem Tag nicht lief, läuft nach der Startpause, nicht erst nach
// 24 Stunden; einer, der gerade lief, wartet weiter. So kommen tägliche Jobs auch bei häufigen
// Neustarts dran.
func TestDailyJobRunsAfterRestart(t *testing.T) {
	var due, fresh atomic.Int32
	s := New(nil, nil)
	s.StartDelay, s.StartStep, s.StartMax = 20*time.Millisecond, 5*time.Millisecond, 50*time.Millisecond
	now := time.Now()
	s.SetHistory(fakeHistory{"due": now.Add(-25 * time.Hour), "fresh": now.Add(-time.Hour)})
	s.Add(Job{Name: "due", Interval: 24 * time.Hour, Run: func(context.Context) (string, error) { due.Add(1); return "", nil }})
	s.Add(Job{Name: "fresh", Interval: 24 * time.Hour, Run: func(context.Context) (string, error) { fresh.Add(1); return "", nil }})
	s.Add(Job{Name: "never", Interval: 24 * time.Hour, Quiet: true, Run: func(context.Context) (string, error) { return "", nil }})
	ctx, cancel := context.WithCancel(context.Background())
	s.Start(ctx)
	waitFor(t, func() bool { return due.Load() == 1 && !s.Status()[2].LastStart.IsZero() })
	time.Sleep(100 * time.Millisecond)
	cancel()
	s.Wait()
	if fresh.Load() != 0 {
		t.Fatal("fresh job ran too early")
	}
}

// Quiet-Jobs mit langem Intervall halten erfolgreiche Läufe trotzdem fest, damit der nächste
// Start den letzten Lauf kennt.
func TestQuietLongJobIsRecorded(t *testing.T) {
	rec := &memRecorder{}
	s := New(rec, nil)
	s.Add(Job{Name: "daily", Interval: 24 * time.Hour, Quiet: true, Run: func(context.Context) (string, error) { return "", nil }})
	ctx, cancel := context.WithCancel(context.Background())
	defer func() { cancel(); s.Wait() }()
	s.Start(ctx)
	s.RunNow("daily")
	waitFor(t, func() bool { return len(rec.snapshot()) == 1 })
}

func TestSQLRecorderLastSuccess(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	r := SQLRecorder{DB: db}
	ctx := context.Background()
	if _, found, err := r.LastSuccess(ctx, "job"); err != nil || found {
		t.Fatalf("empty: %v %v", found, err)
	}
	r.Record(ctx, "job", time.Unix(100, 0), time.Unix(101, 0), true, "")
	r.Record(ctx, "job", time.Unix(200, 0), time.Unix(201, 0), false, "kaputt")
	r.Record(ctx, "other", time.Unix(300, 0), time.Unix(301, 0), true, "")
	got, found, err := r.LastSuccess(ctx, "job")
	if err != nil || !found || got.Unix() != 100 {
		t.Fatalf("last success: %v %v %v", got, found, err)
	}
}

// Ein ausgefallener Job meldet sich einmal je Ausfall, ein häufiger erst nach drei Fehlschlägen.
func TestFailureHook(t *testing.T) {
	s := New(nil, slog.New(slog.DiscardHandler))
	var got []string
	s.SetFailureHook(func(job, msg string) { got = append(got, job+":"+msg) })
	fail := true
	run := func(context.Context) (string, error) {
		if fail {
			return "", errors.New("kaputt")
		}
		return "", nil
	}
	ctx := context.Background()
	daily, often := &jobState{job: Job{Name: "daily", Interval: 24 * time.Hour, Run: run}}, &jobState{job: Job{Name: "often", Interval: time.Minute, Run: run}}
	for range 2 {
		s.run(ctx, daily)
		s.run(ctx, often)
	}
	if len(got) != 1 || got[0] != "daily:kaputt" {
		t.Fatalf("after two: %v", got)
	}
	for range 3 {
		s.run(ctx, often)
	}
	if len(got) != 2 || got[1] != "often:kaputt" {
		t.Fatalf("after five: %v", got)
	}
	fail = false
	s.run(ctx, daily)
	fail = true
	s.run(ctx, daily)
	done, cancel := context.WithCancel(ctx)
	cancel()
	s.run(done, &jobState{job: Job{Name: "stopped", Interval: time.Hour, Run: run}}) // beim Beenden abgebrochen
	if len(got) != 3 || got[2] != "daily:kaputt" {
		t.Fatalf("after recovery: %v", got)
	}
}
