package calendar

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
)

// Zwei Geräte ändern gleichzeitig denselben Stand: genau eines gewinnt, das andere bekommt 412 und
// gleicht neu ab. Früher prüfte der Server vor dem Speichern, und eine Änderung ging still verloren.
func TestCalDAVSimultaneousPut(t *testing.T) {
	e := newEnv(t)
	cal := e.defaultCalendar(e.anna)
	_, pw, err := e.apps.Create(context.Background(), e.anna.ID, "Test")
	if err != nil {
		t.Fatal(err)
	}
	url := fmt.Sprintf("%s/dav/calendars/anna/%d/gleich.ics", e.dav.URL, cal)
	put := func(summary, header, value string) (int, string) {
		body := strings.ReplaceAll(strings.ReplaceAll(weeklyBerlin, "weekly-1", "gleich"), "SUMMARY:", "SUMMARY:"+summary+" ")
		req, _ := http.NewRequest("PUT", url, strings.NewReader(body))
		req.SetBasicAuth("anna", pw)
		req.Header.Set("Content-Type", "text/calendar")
		if header != "" {
			req.Header.Set(header, value)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Error(err)
			return 0, ""
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		return resp.StatusCode, resp.Header.Get("ETag")
	}
	code, etag := put("0", "If-None-Match", "*")
	if code != 201 || etag == "" {
		t.Fatalf("create: %d %q", code, etag)
	}
	if code, _ := put("x", "If-None-Match", "*"); code != 412 {
		t.Fatalf("create again: %d", code)
	}
	for round := range 40 {
		const devices = 4
		codes, tags := make([]int, devices), make([]string, devices)
		var wg sync.WaitGroup
		for i := range devices {
			wg.Add(1)
			go func() {
				defer wg.Done()
				codes[i], tags[i] = put(fmt.Sprint(round, "-", i), "If-Match", etag)
			}()
		}
		wg.Wait()
		won := 0
		for i, c := range codes {
			if c >= 200 && c < 300 {
				won, etag = won+1, tags[i]
			} else if c != 412 {
				t.Fatalf("round %d: %v", round, codes)
			}
		}
		if won != 1 {
			t.Fatalf("round %d: %d changes accepted on the same state (%v)", round, won, codes)
		}
	}
}

// "Dieses und folgende" gelingt ganz oder gar nicht: scheitert der neue Termin, bleibt die Reihe.
func TestFollowingIsOneStep(t *testing.T) {
	e := newEnv(t)
	cal := e.defaultCalendar(e.anna)
	id := e.create(e.anna, Item{CalendarID: cal, Summary: "Sport", Start: "2026-12-01T18:00:00+01:00", End: "2026-12-01T19:00:00+01:00",
		Rule: &Rule{Freq: "weekly", Interval: 1}})
	occ := e.events(e.anna, "2026-12-01", "2027-01-01")
	var item Item
	e.do(e.anna, "GET", fmt.Sprintf("/objects/%d?recurrence=%d", id, occ[2].Recurrence), nil).json(t, &item)
	item.Summary, item.Scope = "Sport neu", "following"
	if _, err := e.db.Exec("CREATE TRIGGER full BEFORE INSERT ON cal_objects BEGIN SELECT RAISE(ABORT, 'disk full'); END"); err != nil {
		t.Fatal(err)
	}
	if r := e.do(e.anna, "PUT", fmt.Sprintf("/objects/%d", id), item); r.code != 500 {
		t.Fatalf("save: %d %s", r.code, r.body)
	}
	if left := e.events(e.anna, "2026-12-01", "2027-01-01"); len(left) != len(occ) {
		t.Fatalf("%d of %d occurrences left", len(left), len(occ))
	}
	e.db.Exec("DROP TRIGGER full")
	if r := e.do(e.anna, "PUT", fmt.Sprintf("/objects/%d", id), item); r.code != 200 {
		t.Fatalf("again: %d %s", r.code, r.body)
	}
}
