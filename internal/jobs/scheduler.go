// Package jobs führt wiederkehrende Aufgaben aller Module aus: Webseiten prüfen, Sicherungen,
// Mailabruf, Aufräumen. Jeder Lauf wird mit Ergebnis festgehalten, damit die Oberfläche einen
// gemeinsamen Verlauf zeigen kann.
package jobs

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"
)

// Func ist die Arbeit eines Jobs. Die Meldung erscheint im Verlauf, auch bei Erfolg.
type Func func(ctx context.Context) (message string, err error)

// Job beschreibt eine Aufgabe, die alle Interval einmal läuft.
type Job struct {
	Name     string
	Interval time.Duration
	Run      Func
	// IntervalFunc darf das Intervall zur Laufzeit liefern, etwa aus den Einstellungen der
	// Installation. Sie wird vor jedem Warten neu gefragt; ein Wert von 0 oder weniger heißt:
	// Interval gilt.
	IntervalFunc func() time.Duration
	// Quiet: ein erfolgreicher Lauf ohne Meldung landet nicht in job_runs. Für Jobs, die jede
	// Minute nur nachsehen, ob etwas zu tun ist; sonst wüchse der Verlauf um 1440 Zeilen am Tag.
	Quiet bool
}

// currentInterval ist das Intervall, das für das nächste Warten gilt.
func (j Job) currentInterval() time.Duration {
	if j.IntervalFunc != nil {
		if d := j.IntervalFunc(); d > 0 {
			return d
		}
	}
	return j.Interval
}

// Recorder hält einen abgeschlossenen Lauf fest.
type Recorder interface {
	Record(ctx context.Context, job string, started, finished time.Time, ok bool, message string) error
}

// History kennt den Beginn des letzten erfolgreichen Laufs eines Jobs, auch über einen Neustart
// hinweg. Ohne History wartet der erste Lauf das volle Intervall bzw. die Startpause.
type History interface {
	LastSuccess(ctx context.Context, job string) (started time.Time, found bool, err error)
}

// Status ist der aktuelle Stand eines Jobs für die Oberfläche.
type Status struct {
	Name        string    `json:"name"`
	IntervalSec int64     `json:"intervalSec"`
	Running     bool      `json:"running"`
	LastStart   time.Time `json:"lastStart,omitzero"`
	LastOK      bool      `json:"lastOk"`
	LastMessage string    `json:"lastMessage"`
}

var (
	ErrUnknownJob = errors.New("unknown job")
	ErrRunning    = errors.New("job is already running")
	ErrNotStarted = errors.New("scheduler not started")
	ErrDuplicate  = errors.New("job already registered")
)

type jobState struct {
	failures int // Fehlschläge in Folge
	job      Job
	status   Status
}

// Scheduler führt registrierte Jobs aus. Ein Job läuft nie zweimal gleichzeitig: fällt ein
// Takt in einen noch laufenden Durchgang, entfällt er.
type Scheduler struct {
	mu    sync.Mutex
	jobs  map[string]*jobState
	order []string
	rec   Recorder
	log   *slog.Logger
	ctx   context.Context
	wg    sync.WaitGroup
	hist  History
	// StartDelay ist die kürzeste Pause nach dem Start vor dem ersten Lauf eines Jobs mit langem
	// Intervall; StartStep staffelt die Jobs, damit nach dem Start nicht alles gleichzeitig
	// läuft; StartMax begrenzt die Staffelung.
	StartDelay time.Duration
	StartStep  time.Duration
	StartMax   time.Duration
	now        func() time.Time
	// onFailure: siehe SetFailureHook.
	onFailure func(job, message string)
}

// Grenze, ab der ein Quiet-Job erfolgreiche Läufe trotzdem festhält: sonst kennt der Scheduler
// nach einem Neustart den letzten Lauf nicht und ein täglicher Job liefe bei häufigen Neustarts
// nie. Unter einer Stunde ist das unnötig (die Startpause reicht).
const recordQuietFrom = time.Hour

func New(rec Recorder, log *slog.Logger) *Scheduler {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Scheduler{jobs: map[string]*jobState{}, rec: rec, log: log,
		StartDelay: time.Minute, StartStep: 20 * time.Second, StartMax: 5 * time.Minute, now: time.Now}
}

// SetHistory setzt die Quelle für den letzten erfolgreichen Lauf. Nur vor Start.
func (s *Scheduler) SetHistory(h History) {
	s.mu.Lock()
	s.hist = h
	s.mu.Unlock()
}

// firstWait ist die Wartezeit vor dem ersten Lauf nach dem Start: das Intervall abzüglich der
// seit dem letzten erfolgreichen Lauf vergangenen Zeit, mindestens die gestaffelte Startpause,
// höchstens das Intervall. Ohne bekannten Lauf gilt die Startpause. So laufen tägliche Jobs
// auch dann, wenn der Server öfter als einmal am Tag neu startet.
func firstWait(interval, stagger, elapsed time.Duration, known bool) time.Duration {
	if interval <= stagger {
		return interval
	}
	if !known {
		return stagger
	}
	d := interval - elapsed
	if d < stagger {
		d = stagger
	}
	if d > interval {
		// Uhr zurückgestellt: nicht länger als ein Intervall warten.
		d = interval
	}
	return d
}

// Add meldet einen Job an. Nur vor Start.
func (s *Scheduler) Add(j Job) error {
	if j.Name == "" || j.Run == nil || j.Interval <= 0 {
		return fmt.Errorf("invalid job %q", j.Name)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx != nil {
		return errors.New("scheduler already started")
	}
	if _, ok := s.jobs[j.Name]; ok {
		return ErrDuplicate
	}
	s.jobs[j.Name] = &jobState{job: j, status: Status{Name: j.Name, IntervalSec: int64(j.Interval / time.Second)}}
	s.order = append(s.order, j.Name)
	return nil
}

// Start startet die Takte aller Jobs. Der erste Lauf kommt nach firstWait (Intervall abzüglich
// der Zeit seit dem letzten erfolgreichen Lauf, mindestens die gestaffelte Startpause); wer
// sofort will, ruft RunNow. Endet ctx, laufen keine neuen Durchgänge mehr an, und die
// laufenden bekommen das Ende über ctx mit.
func (s *Scheduler) Start(ctx context.Context) {
	s.mu.Lock()
	s.ctx = ctx
	states := make([]*jobState, 0, len(s.order))
	for _, name := range s.order {
		states = append(states, s.jobs[name])
	}
	hist := s.hist
	s.mu.Unlock()

	now := s.now()
	slot := 0
	for _, st := range states {
		interval := st.job.currentInterval()
		stagger := s.StartDelay + time.Duration(slot)*s.StartStep
		if stagger > s.StartMax {
			stagger = s.StartMax
		}
		var elapsed time.Duration
		known := false
		if interval > stagger {
			slot++
			if hist != nil {
				hctx, cancel := context.WithTimeout(ctx, 5*time.Second)
				last, found, err := hist.LastSuccess(hctx, st.job.Name)
				cancel()
				if err != nil {
					s.log.Warn("reading last job run failed", "job", st.job.Name, "error", err)
				} else if found {
					known, elapsed = true, now.Sub(last)
				}
			}
		}
		first := firstWait(interval, stagger, elapsed, known)
		s.wg.Add(1)
		go func(st *jobState, first time.Duration) {
			defer s.wg.Done()
			for {
				// Vor jedem Warten neu: so wirkt ein geändertes Intervall ab dem nächsten Takt.
				d := st.job.currentInterval()
				if first > 0 {
					d, first = first, 0
				}
				s.mu.Lock()
				st.status.IntervalSec = int64(d / time.Second)
				s.mu.Unlock()
				t := time.NewTimer(d)
				select {
				case <-ctx.Done():
					t.Stop()
					return
				case <-t.C:
					s.run(ctx, st)
				}
			}
		}(st, first)
	}
}

// RunNow startet einen Job außer der Reihe im Hintergrund.
func (s *Scheduler) RunNow(name string) error {
	s.mu.Lock()
	st, ok := s.jobs[name]
	ctx := s.ctx
	running := ok && st.status.Running
	s.mu.Unlock()
	switch {
	case !ok:
		return ErrUnknownJob
	case ctx == nil:
		return ErrNotStarted
	case running:
		return ErrRunning
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.run(ctx, st)
	}()
	return nil
}

// Wait wartet, bis alle Takte und Läufe beendet sind. Erst nach dem Ende von ctx sinnvoll.
func (s *Scheduler) Wait() { s.wg.Wait() }

// SetFailureHook setzt den Haken für einen ausgefallenen Job. Er kommt je Ausfall einmal, erst nach
// einem gelungenen Lauf wieder: bei Jobs ab einer Stunde Abstand sofort, bei häufigeren erst nach
// drei Fehlschlägen in Folge, denn ein einzelner erledigt sich dort meist von selbst.
func (s *Scheduler) SetFailureHook(f func(job, message string)) { s.onFailure = f }

// failuresBeforeNote ist, nach wie vielen Fehlschlägen in Folge ein Job als ausgefallen gilt.
func failuresBeforeNote(interval time.Duration) int {
	if interval >= time.Hour {
		return 1
	}
	return 3
}

// Status gibt den Stand aller Jobs in der Reihenfolge der Anmeldung zurück.
func (s *Scheduler) Status() []Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Status, 0, len(s.order))
	for _, name := range s.order {
		out = append(out, s.jobs[name].status)
	}
	return out
}

func (s *Scheduler) run(ctx context.Context, st *jobState) {
	s.mu.Lock()
	if st.status.Running {
		s.mu.Unlock()
		return
	}
	st.status.Running = true
	started := time.Now()
	st.status.LastStart = started
	s.mu.Unlock()

	msg, err := safeRun(ctx, st.job.Run)
	finished := time.Now()
	ok := err == nil
	if !ok {
		if msg == "" {
			msg = err.Error()
		} else {
			msg = msg + ": " + err.Error()
		}
		s.log.Warn("job failed", "job", st.job.Name, "error", err)
	}

	s.mu.Lock()
	st.status.Running = false
	st.status.LastOK = ok
	st.status.LastMessage = msg
	note := false
	if ok {
		st.failures = 0
	} else if ctx.Err() == nil {
		st.failures++
		note = st.failures == failuresBeforeNote(st.job.currentInterval())
	}
	s.mu.Unlock()
	if note && s.onFailure != nil {
		s.onFailure(st.job.Name, msg)
	}

	if s.rec != nil && !(st.job.Quiet && ok && msg == "" && st.job.currentInterval() < recordQuietFrom) {
		// Eigener Kontext: auch ein Lauf, der am Programmende abgebrochen wurde, soll im
		// Verlauf stehen.
		recCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := s.rec.Record(recCtx, st.job.Name, started, finished, ok, msg); err != nil {
			s.log.Error("recording job run failed", "job", st.job.Name, "error", err)
		}
	}
}

// safeRun fängt eine Panik im Job ab. Ein fehlerhaftes Modul darf den Server nicht mitreißen.
func safeRun(ctx context.Context, f Func) (msg string, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic: %v", r)
		}
	}()
	return f(ctx)
}

// SQLRecorder schreibt die Läufe in die Tabelle job_runs.
type SQLRecorder struct{ DB *sql.DB }

func (r SQLRecorder) Record(ctx context.Context, job string, started, finished time.Time, ok bool, message string) error {
	_, err := r.DB.ExecContext(ctx, "INSERT INTO job_runs(job, started_at, finished_at, ok, message) VALUES(?, ?, ?, ?, ?)",
		job, started.Unix(), finished.Unix(), ok, message)
	return err
}

// LastSuccess liefert den Beginn des letzten erfolgreichen Laufs aus job_runs.
func (r SQLRecorder) LastSuccess(ctx context.Context, job string) (time.Time, bool, error) {
	var started sql.NullInt64
	err := r.DB.QueryRowContext(ctx, "SELECT max(started_at) FROM job_runs WHERE job = ? AND ok = 1", job).Scan(&started)
	if err != nil || !started.Valid {
		return time.Time{}, false, err
	}
	return time.Unix(started.Int64, 0), true, nil
}
