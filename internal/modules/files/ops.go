package files

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"sort"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

// Lange Dateiaktionen im Hintergrund: Kopieren, Verschieben, Löschen in den Papierkorb und
// endgültiges Löschen aus dem Papierkorb. Mit "background": true in der Anfrage startet der
// Server die Aktion und wartet höchstens opWait auf ihr Ende; ist sie dann fertig, antwortet er
// wie bisher mit dem Ergebnis (200), sonst mit 202 und dem Stand ({"op": ...}). Den Stand fragt
// die Oberfläche über GET /ops/{id} ab, POST /ops/{id}/cancel bricht ab. Aktionen liegen nur im
// Speicher, je Konto; fremde ergeben 404.
//
// Abbrechen: zwischen zwei Einträgen hört die Aktion auf. Ein Eintrag, der gerade kopiert wird
// (auch ein großer Ordner oder eine große Datei), bricht ab und wird zurückgenommen: die halbe
// Kopie am Ziel wird entfernt, beim Verschieben zwischen Bereichen bleibt die Quelle unberührt.
// Was vorher fertig war, bleibt samt Rechten, Versionen und Dokumenten am neuen Ort. Die
// Schritte in der Datenbank laufen immer zu Ende (context.WithoutCancel), damit Platte und
// Datenbank nicht auseinanderlaufen.

const (
	opWaitDefault  = 400 * time.Millisecond
	maxOpsPerUser  = 3
	keepOps        = 15 * time.Minute
	maxOpErrors    = 500
	maxOpTrashIDs  = 10000
	opStatusCount  = "counting"
	opStatusRun    = "running"
	opStatusDone   = "done"
	opStatusCancel = "cancelled"
	opUnitFiles    = "files"
	opUnitItems    = "items"
)

var errTooManyOps = apiError{http.StatusTooManyRequests, "too_many_operations"}

// Op ist der Stand einer Aktion im Hintergrund. Unit sagt, was Done und Total zählen: Dateien
// (Kopieren, Verschieben zwischen Bereichen, dann auch Bytes) oder Einträge (alles, was nur
// umbenennt).
type Op struct {
	ID         int64     `json:"id"`
	Kind       string    `json:"kind"`
	Status     string    `json:"status"`
	Unit       string    `json:"unit"`
	Done       int64     `json:"done"`
	Total      int64     `json:"total"`
	Bytes      int64     `json:"bytes"`
	TotalBytes int64     `json:"totalBytes"`
	Current    string    `json:"current"`
	Area       int64     `json:"area"`
	ToArea     int64     `json:"toArea,omitempty"`
	ToPath     string    `json:"toPath,omitempty"`
	Result     *opResult `json:"result,omitempty"`
	StartedAt  int64     `json:"startedAt"`
	FinishedAt int64     `json:"finishedAt,omitempty"`
}

// opResult hat die Form der bisherigen Antworten von /move und /delete.
type opResult struct {
	Done    int         `json:"done"`
	Skipped int         `json:"skipped"`
	Errors  []itemError `json:"errors"`
}

func (r *opResult) addError(p string, err error) {
	if len(r.Errors) < maxOpErrors {
		r.Errors = append(r.Errors, itemError{Path: p, Error: errorCode(err)})
	}
}

// liveOp ist eine laufende oder beendete Aktion. Alle Methoden vertragen nil (Aufruf ohne
// Hintergrund), dann zählen sie nichts.
type liveOp struct {
	mu     sync.Mutex
	op     Op
	userID int64
	cancel context.CancelFunc
	done   chan struct{}
	files  atomic.Int64
	items  atomic.Int64
	bytes  atomic.Int64
	step   func() // nur Tests: nach jeder Datei bzw. jedem Eintrag
}

func (o *liveOp) snapshot() Op {
	o.mu.Lock()
	defer o.mu.Unlock()
	op := o.op
	op.Bytes = o.bytes.Load()
	if op.Unit == opUnitFiles {
		op.Done = o.files.Load()
	} else {
		op.Done = o.items.Load()
	}
	if op.Result != nil {
		res := *op.Result
		res.Errors = append([]itemError{}, op.Result.Errors...)
		op.Result = &res
	}
	return op
}

func (o *liveOp) set(fn func(op *Op)) {
	if o == nil {
		return
	}
	o.mu.Lock()
	fn(&o.op)
	o.mu.Unlock()
}

func (o *liveOp) setCurrent(p string) {
	o.set(func(op *Op) { op.Current = p })
}

func (o *liveOp) addBytes(n int64) {
	if o != nil && n > 0 {
		o.bytes.Add(n)
	}
}

func (o *liveOp) fileDone() {
	if o == nil {
		return
	}
	o.files.Add(1)
	if o.step != nil {
		o.step()
	}
}

func (o *liveOp) itemDone() {
	if o == nil {
		return
	}
	o.items.Add(1)
	if o.step != nil {
		o.step()
	}
}

type opKey struct{}

// opFrom liefert die laufende Aktion aus dem Kontext (nil ohne Hintergrund).
func opFrom(ctx context.Context) *liveOp {
	o, _ := ctx.Value(opKey{}).(*liveOp)
	return o
}

// opReader zählt kopierte Bytes und bricht mit dem Kontext ab, auch mitten in einer großen Datei.
type opReader struct {
	ctx context.Context
	r   io.Reader
	op  *liveOp
}

func (p *opReader) Read(b []byte) (int, error) {
	if err := p.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := p.r.Read(b)
	p.op.addBytes(int64(n))
	return n, err
}

// countTree zählt Dateien und Bytes so, wie copyTree sie kopiert (nur gewöhnliche Dateien).
func countTree(ctx context.Context, root *os.Root, p string) (files, bytes int64) {
	st, err := root.Lstat(p)
	if err != nil || !st.IsDir() && !st.Mode().IsRegular() {
		return 0, 0
	}
	if !st.IsDir() {
		return 1, st.Size()
	}
	fs.WalkDir(root.FS(), p, func(_ string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil || !d.Type().IsRegular() {
			return nil
		}
		if info, err := d.Info(); err == nil {
			files++
			bytes += info.Size()
		}
		return nil
	})
	return files, bytes
}

// opsContext ist der Kontext für Aktionen im Hintergrund: der von Start, sonst Background.
func (m *Module) opsContext() context.Context {
	if m.opsCtx == nil {
		return context.Background()
	}
	return m.opsCtx
}

// WaitOps wartet, bis alle Aktionen im Hintergrund beendet sind (nach dem Ende des Kontexts von
// Start brechen sie ab).
func (m *Module) WaitOps() { m.opsWG.Wait() }

// startOp legt eine Aktion an. Je Konto laufen höchstens maxOpsPerUser zugleich.
func (m *Module) startOp(userID int64, op Op) (*liveOp, context.Context, error) {
	m.opsMu.Lock()
	defer m.opsMu.Unlock()
	if m.ops == nil {
		m.ops = map[int64]*liveOp{}
	}
	cut := m.now().Add(-keepOps).Unix()
	running := 0
	for id, o := range m.ops {
		s := o.snapshot()
		if s.FinishedAt > 0 && s.FinishedAt < cut {
			delete(m.ops, id)
			continue
		}
		if o.userID == userID && s.FinishedAt == 0 {
			running++
		}
	}
	if running >= maxOpsPerUser {
		return nil, nil, errTooManyOps
	}
	m.opSeq++
	op.ID = m.opSeq
	op.Status = opStatusRun
	op.StartedAt = m.now().Unix()
	ctx, cancel := context.WithCancel(m.opsContext())
	o := &liveOp{op: op, userID: userID, cancel: cancel, done: make(chan struct{}), step: m.opStep}
	ctx = context.WithValue(ctx, opKey{}, o)
	m.ops[op.ID] = o
	m.opsWG.Add(1)
	return o, ctx, nil
}

func (m *Module) opFor(r *http.Request, userID int64) (*liveOp, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return nil, errNotFound
	}
	m.opsMu.Lock()
	o := m.ops[id]
	m.opsMu.Unlock()
	if o == nil || o.userID != userID {
		return nil, errNotFound
	}
	return o, nil
}

// runOp führt eine Aktion aus: ohne background in der Anfrage wie bisher, sonst im Hintergrund
// (siehe oben). count zählt vorab (darf nil sein), work erledigt die Einträge, cleanup schließt,
// was der Aufrufer für die Aktion geöffnet hat.
func (m *Module) runOp(w http.ResponseWriter, r *http.Request, userID int64, background bool, op Op,
	count func(ctx context.Context, o *liveOp), work func(ctx context.Context, o *liveOp) opResult, cleanup func()) {
	if !background {
		defer cleanup()
		writeJSON(w, http.StatusOK, work(r.Context(), nil))
		return
	}
	if count != nil {
		op.Status = opStatusCount
	}
	o, ctx, err := m.startOp(userID, op)
	if err != nil {
		cleanup()
		m.fail(w, err)
		return
	}
	if count != nil {
		o.set(func(op *Op) { op.Status = opStatusCount })
	}
	go func() {
		defer m.opsWG.Done()
		defer close(o.done)
		defer o.cancel()
		defer cleanup()
		if count != nil {
			count(ctx, o)
		}
		o.set(func(op *Op) {
			if op.Status == opStatusCount {
				op.Status = opStatusRun
			}
		})
		res := work(ctx, o)
		cancelled := ctx.Err() != nil
		o.set(func(op *Op) {
			op.Result = &res
			op.Current = ""
			op.FinishedAt = m.now().Unix()
			if op.FinishedAt == 0 {
				op.FinishedAt = 1
			}
			op.Status = opStatusDone
			if cancelled {
				op.Status = opStatusCancel
			}
		})
	}()
	wait := m.opWait
	if wait == 0 {
		wait = opWaitDefault
	}
	if wait < 0 {
		wait = 0
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-o.done:
		s := o.snapshot()
		if s.Status == opStatusDone {
			writeJSON(w, http.StatusOK, s.Result)
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]any{"op": s})
	case <-timer.C:
		writeJSON(w, http.StatusAccepted, map[string]any{"op": o.snapshot()})
	case <-r.Context().Done():
	}
}

// handleOps nennt die Aktionen des Kontos, neueste zuerst.
func (m *Module) handleOps(w http.ResponseWriter, r *http.Request) {
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	m.opsMu.Lock()
	out := []Op{}
	for _, o := range m.ops {
		if o.userID == v.User.ID {
			out = append(out, o.snapshot())
		}
	}
	m.opsMu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].ID > out[j].ID })
	writeJSON(w, http.StatusOK, out)
}

func (m *Module) handleOpGet(w http.ResponseWriter, r *http.Request) {
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	o, err := m.opFor(r, v.User.ID)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, o.snapshot())
}

func (m *Module) handleOpCancel(w http.ResponseWriter, r *http.Request) {
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	o, err := m.opFor(r, v.User.ID)
	if err != nil {
		m.fail(w, err)
		return
	}
	o.cancel()
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// cancelledBy sagt, ob err nur vom Abbrechen der Aktion kommt (dann kein Fehler des Eintrags).
func cancelledBy(ctx context.Context, err error) bool {
	return ctx.Err() != nil && (errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded))
}
