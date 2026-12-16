package auth

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strconv"
)

// Anordnung der Symbolleiste je Konto: Reihenfolge und ausgeblendete Einträge des Hauptmenüs.
// Die Kennungen sind die Bereiche (Sections); "Einstellungen" der Administratoren steht immer
// zuletzt und ist kein Bereich, kommt hier also nicht vor. Gespeichert je Konto ohne Migration
// als JSON in settings unter nav.rail.<Konto>, mit dem Anlagezeitpunkt des Kontos (wie
// nav.seen): eine wiederverwendete Kontonummer erbt nichts. Ausgeblendet heißt nur: nicht in der
// Leiste; der Bereich bleibt an. Was ein Administrator abschaltet, bestimmt allein er.

// NavLayout ist die Anordnung. Leere Listen heißen Vorgabe. Bottom ist die eigene Auswahl für die
// untere Leiste auf dem Handy (Issue 42), in ihrer Reihenfolge und unabhängig vom Hauptmenü; leer
// heißt "wie das Hauptmenü" (die ersten vier sichtbaren). Beim Speichern lässt nil (Feld fehlt, etwa
// von einer älteren, noch offenen Oberfläche) die gespeicherte Auswahl stehen, eine leere Liste
// stellt auf das Hauptmenü zurück. Beim Lesen ist Bottom nie nil. Abgeschaltete Bereiche und
// verschwundene Plugins bleiben darin gespeichert, die Oberfläche lässt sie nur weg.
// Inbox schaltet den Eintrag "Eingang" (NavInbox) im Hauptmenü ein (Issue 36). Er ist in der Vorgabe
// aus, auch für Konten mit älterem Eintrag; beim Speichern lässt nil den gespeicherten Stand, beim
// Lesen ist Inbox nie nil.
type NavLayout struct {
	Order  []string `json:"order"`
	Hidden []string `json:"hidden"`
	Bottom []string `json:"bottom"`
	Inbox  *bool    `json:"inbox"`
}

// NavInbox ist der Eintrag "Eingang": kein eigener Bereich, er gehört zu den Dokumenten (Rechte und
// Durchsetzung dort). Er darf in Order und Bottom stehen; ob er im Hauptmenü erscheint, sagt allein
// Inbox, nicht Hidden.
const NavInbox = "inbox"

// MaxBottomNav: so viele Einträge passen neben "Mehr" in die untere Leiste (bottomMax in
// web/src/lib/appnav.js).
const MaxBottomNav = 4

// ErrInvalidNavLayout: unbekannte oder doppelte Kennung, alles ausgeblendet oder zu viele Einträge
// für die untere Leiste.
var ErrInvalidNavLayout = errors.New("invalid nav layout")

type navLayoutStored struct {
	Owner  int64     `json:"owner"`
	Layout NavLayout `json:"layout"`
}

func navLayoutKey(id int64) string { return "nav.rail." + strconv.FormatInt(id, 10) }

// pluginNavID erkennt Einträge von Plugins in der Symbolleiste ("x:<id>", internal/plugins).
// Sie dürfen in der Anordnung stehen wie Bereiche; ein Plugin, das es nicht mehr gibt, zeigt die
// Oberfläche einfach nicht.
var pluginNavID = regexp.MustCompile(`^x:[a-z][a-z0-9-]{0,31}$`)

// maxPluginNav begrenzt die Zahl der Plugin-Einträge in einer Anordnung.
const maxPluginNav = 64

func knownNavID(id string) bool { return slices.Contains(Sections, id) || pluginNavID.MatchString(id) }

// placedNavID: was in einer Reihenfolge (Hauptmenü, untere Leiste) stehen darf.
func placedNavID(id string) bool { return id == NavInbox || knownNavID(id) }

// cleanNavList behält nur Kennungen, die known kennt, jede einmal, in der gegebenen Reihenfolge.
func cleanNavList(list []string, known func(string) bool) []string {
	out := []string{}
	for _, id := range list {
		if known(id) && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

// pinOverview setzt die Übersicht an die erste Stelle der Reihenfolge (Patrick, 2026-12-04: sie
// steht immer oben und lässt sich nicht verschieben). Eine andere Stelle wird still korrigiert,
// damit ältere Stände gültig bleiben; fehlt sie in einer eigenen Reihenfolge, kommt sie davor.
// Eine leere Reihenfolge (Vorgabe) bleibt leer.
func pinOverview(order []string) []string {
	if len(order) == 0 {
		return order
	}
	out := []string{SectionOverview}
	for _, id := range order {
		if id != SectionOverview {
			out = append(out, id)
		}
	}
	return out
}

// ValidateNavLayout prüft eine neue Anordnung: nur bekannte Bereiche, keiner doppelt, höchstens
// MaxBottomNav in der unteren Leiste, und mindestens ein eingeschalteter Bereich des Kontos bleibt
// im Hauptmenü sichtbar.
func ValidateNavLayout(u User, l NavLayout) error {
	if len(l.Bottom) > MaxBottomNav {
		return ErrInvalidNavLayout
	}
	for _, c := range []struct {
		list  []string
		known func(string) bool
	}{{l.Order, placedNavID}, {l.Hidden, knownNavID}, {l.Bottom, placedNavID}} {
		if len(c.list) > len(Sections)+1+maxPluginNav {
			return ErrInvalidNavLayout
		}
		seen := map[string]bool{}
		for _, id := range c.list {
			if !c.known(id) || seen[id] {
				return ErrInvalidNavLayout
			}
			seen[id] = true
		}
	}
	if len(l.Hidden) == 0 {
		return nil
	}
	for _, s := range u.EnabledSections() {
		if !slices.Contains(l.Hidden, s) || s == SectionDocs && l.Inbox != nil && *l.Inbox {
			return nil
		}
	}
	return ErrInvalidNavLayout
}

// NavLayout liefert die gespeicherte Anordnung; Kennungen, die es nicht mehr gibt, fallen weg.
// Ohne Eintrag (oder mit dem eines früheren Kontos derselben Nummer) leere Listen.
func (s *Users) NavLayout(ctx context.Context, u User) (NavLayout, error) {
	return readNavLayout(ctx, s.db, u)
}

func readNavLayout(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, u User) (NavLayout, error) {
	out := NavLayout{Order: []string{}, Hidden: []string{}, Bottom: []string{}, Inbox: new(bool)}
	var raw string
	err := q.QueryRowContext(ctx, "SELECT value FROM settings WHERE key = ?", navLayoutKey(u.ID)).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	var st navLayoutStored
	if json.Unmarshal([]byte(raw), &st) != nil || st.Owner != u.CreatedAt.Unix() {
		return out, nil
	}
	out.Order = pinOverview(cleanNavList(st.Layout.Order, placedNavID))
	out.Hidden = cleanNavList(st.Layout.Hidden, knownNavID)
	out.Bottom = cleanNavList(st.Layout.Bottom, placedNavID)
	if st.Layout.Inbox != nil {
		out.Inbox = st.Layout.Inbox
	}
	return out, nil
}

// SetNavLayout prüft und speichert die Anordnung; ohne l.Bottom und l.Inbox bleibt, was dazu
// gespeichert ist. Entspricht danach alles der Vorgabe, fällt der Eintrag weg.
func (s *Users) SetNavLayout(ctx context.Context, u User, l NavLayout) (NavLayout, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return NavLayout{}, err
	}
	defer tx.Rollback()
	old, err := readNavLayout(ctx, tx, u)
	if err != nil {
		return NavLayout{}, err
	}
	if l.Bottom == nil {
		l.Bottom = old.Bottom
	}
	if l.Inbox == nil {
		l.Inbox = old.Inbox
	}
	if err := ValidateNavLayout(u, l); err != nil {
		return NavLayout{}, err
	}
	l.Order = pinOverview(cleanNavList(l.Order, placedNavID))
	l.Hidden = cleanNavList(l.Hidden, knownNavID)
	l.Bottom = cleanNavList(l.Bottom, placedNavID)
	if len(l.Order) == 0 && len(l.Hidden) == 0 && len(l.Bottom) == 0 && !*l.Inbox {
		if _, err := tx.ExecContext(ctx, "DELETE FROM settings WHERE key = ?", navLayoutKey(u.ID)); err != nil {
			return NavLayout{}, err
		}
		return l, tx.Commit()
	}
	b, err := json.Marshal(navLayoutStored{Owner: u.CreatedAt.Unix(), Layout: l})
	if err != nil {
		return NavLayout{}, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO settings(key, value) VALUES(?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, navLayoutKey(u.ID), string(b)); err != nil {
		return NavLayout{}, err
	}
	return l, tx.Commit()
}
