package calendar

import (
	"errors"
	"testing"
	"time"
)

// Wiederholungen, deren Ausdehnen den Server lahmlegte, nimmt kein Weg an (alle speichern über
// derive); ohne die Prüfung liefe der Test bei "INTERVAL=2;BYHOUR=1" endlos.
func TestRuleLimits(t *testing.T) {
	object := func(start, rule string) error {
		cal, err := parseCalendar([]byte("BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:x\r\nBEGIN:VEVENT\r\nUID:a\r\nDTSTAMP:20260101T000000Z\r\nDTSTART:" + start +
			"\r\nDURATION:PT5M\r\nRRULE:" + rule + "\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := derive(cal, time.UTC); err != nil {
			return err
		}
		begin := time.Now()
		from := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
		occ, err := expand(cal, from, from.AddDate(0, 2, 0), time.UTC)
		if d := time.Since(begin); d > 5*time.Second {
			t.Errorf("%s from %s took %v", rule, start, d)
		}
		if len(occ) > maxOccurrences {
			t.Errorf("%s: %d occurrences", rule, len(occ))
		}
		return err
	}
	for _, rule := range []string{"FREQ=SECONDLY", "FREQ=MINUTELY;INTERVAL=5", "freq=secondly", "FREQ=HOURLY;INTERVAL=2;BYHOUR=1",
		"FREQ=HOURLY;INTERVAL=24;BYHOUR=5;COUNT=3", "FREQ=DAILY;BYHOUR=1,2,3,4,5;BYMINUTE=0,1,2,3,4;BYSECOND=0,1,2,3,4", "FREQ=HOURLY;BYMINUTE=0,10,20,30,40",
		"FREQ=DAILY;INTERVAL=-1", "FREQ=DAILY;INTERVAL=99999999"} {
		if err := object("20261201T000000Z", rule); !errors.Is(err, errBadICal) {
			t.Errorf("%s: %v", rule, err)
		}
	}
	if err := object("00010101T000000Z", "FREQ=DAILY"); !errors.Is(err, errBadICal) {
		t.Errorf("year 1: %v", err)
	}
	for _, start := range []string{"20261201T000000Z", "19000101T000000Z", "16040101T000000Z"} {
		for _, rule := range []string{"FREQ=DAILY", "FREQ=HOURLY", "FREQ=HOURLY;BYMINUTE=0,15,30,45", "FREQ=HOURLY;INTERVAL=2;BYHOUR=8,10,12", "FREQ=HOURLY;INTERVAL=5;BYHOUR=1",
			"FREQ=WEEKLY;BYDAY=MO,WE", "FREQ=MONTHLY;BYDAY=-1FR", "FREQ=YEARLY;BYMONTH=2;BYMONTHDAY=30", "FREQ=DAILY;BYHOUR=8,20;COUNT=10"} {
			if err := object(start, rule); err != nil {
				t.Errorf("%s from %s: %v", rule, start, err)
			}
		}
	}
}
