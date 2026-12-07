package auth

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
)

// Musikleiste immer anzeigen: je Konto einschaltbar, Vorgabe aus (die Leiste erscheint dann
// außerhalb der Musik-Seite nur, solange Musik läuft oder kurz danach). Gespeichert ohne
// Migration als JSON in settings unter player.bar.<Konto>, mit dem Anlagezeitpunkt des Kontos
// (wie app.badge): eine wiederverwendete Kontonummer erbt nichts. Nur der eingeschaltete Zustand
// steht in der Tabelle, ausgeschaltet entfernt den Eintrag.

type playerBarStored struct {
	Owner  int64 `json:"owner"`
	Always bool  `json:"always"`
}

func playerBarKey(id int64) string { return "player.bar." + strconv.FormatInt(id, 10) }

// PlayerBarAlways sagt, ob das Konto die Musikleiste auf allen Seiten sehen will. Fehler gelten
// als Vorgabe (aus).
func (s *Users) PlayerBarAlways(ctx context.Context, u User) (bool, error) {
	var raw string
	err := s.db.QueryRowContext(ctx, "SELECT value FROM settings WHERE key = ?", playerBarKey(u.ID)).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var st playerBarStored
	if json.Unmarshal([]byte(raw), &st) != nil || st.Owner != u.CreatedAt.Unix() {
		return false, nil
	}
	return st.Always, nil
}

// SetPlayerBarAlways schaltet "Musikleiste immer anzeigen" für das Konto ein oder aus.
func (s *Users) SetPlayerBarAlways(ctx context.Context, u User, always bool) error {
	if !always {
		_, err := s.db.ExecContext(ctx, "DELETE FROM settings WHERE key = ?", playerBarKey(u.ID))
		return err
	}
	b, err := json.Marshal(playerBarStored{Owner: u.CreatedAt.Unix(), Always: true})
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO settings(key, value) VALUES(?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, playerBarKey(u.ID), string(b))
	return err
}
