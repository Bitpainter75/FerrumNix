package system

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/jobs"
)

// Hinweis disk_low: die Datenablage oder ein eingebundener Serverordner ist fast voll. Knapp heißt
// wenig im Verhältnis und wenig in Zahlen: zehn Prozent einer großen Platte sind noch viel Platz.
const (
	lowPercent   = 10
	lowBytes     = 100 << 30
	clearPercent = 12 // darüber gilt die Platte wieder als frei, damit es an der Grenze nicht pendelt
	clearBytes   = 120 << 30

	diskLowKey = "system.diskLow"
)

func isLow(d Disk) bool {
	return d.Total > 0 && d.Free*100 < d.Total*lowPercent && d.Free < lowBytes
}

func isClear(d Disk) bool {
	return d.Total > 0 && (d.Free*100 >= d.Total*clearPercent || d.Free >= clearBytes)
}

// SetNotifier setzt die Hinweise an die Administratoren (disk_low).
func (m *Module) SetNotifier(f func(ctx context.Context, kind, title, body, link string) error) {
	m.notifyAdmins = f
}

// Jobs prüft den freien Platz.
func (m *Module) Jobs() []jobs.Job {
	return []jobs.Job{{Name: "disk-space", Interval: 15 * time.Minute, Quiet: true, Run: func(ctx context.Context) (string, error) {
		if m.volumes == nil || m.db == nil {
			return "", nil
		}
		vols, err := m.volumes(ctx)
		if err != nil {
			return "", err
		}
		return m.checkDisks(ctx, groupDisks(vols, statDisk))
	}}}
}

// diskKey erkennt eine Platte wieder: die Datenablage oder der erste Bereich darauf.
func diskKey(d Disk) string { return strconv.FormatInt(d.AreaID, 10) }

// checkDisks meldet jede knappe Platte einmal und erst wieder, nachdem sie Platz hatte. Gemerkt in
// settings, damit ein Neustart nicht alles wiederholt.
func (m *Module) checkDisks(ctx context.Context, disks []Disk) (string, error) {
	var raw string
	var known []string
	if err := m.db.QueryRowContext(ctx, "SELECT value FROM settings WHERE key = ?", diskLowKey).Scan(&raw); err == nil {
		json.Unmarshal([]byte(raw), &known)
	} else if !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	next := slices.Clone(known)
	reported := 0
	for _, d := range disks {
		key := diskKey(d)
		was := slices.Contains(next, key)
		switch {
		case !was && isLow(d):
			if m.notifyAdmins != nil {
				if err := m.notifyAdmins(ctx, "disk_low", d.Label, fmt.Sprintf("%d|%d", d.Free, d.Total), "/m/system"); err != nil {
					return "", err
				}
			}
			next = append(next, key)
			reported++
		case was && isClear(d):
			next = slices.DeleteFunc(next, func(k string) bool { return k == key })
		}
	}
	if slices.Equal(next, known) {
		return "", nil
	}
	b, _ := json.Marshal(next)
	_, err := m.db.ExecContext(ctx, `INSERT INTO settings(key, value) VALUES(?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, diskLowKey, string(b))
	if reported == 0 {
		return "", err
	}
	return fmt.Sprintf("%d low", reported), err
}
