package mail

import (
	"context"
	"strings"

	"github.com/emersion/go-imap/v2"
)

// Verweise aus dem Schreibfenster auf eine Mail: der Entwurf, den der neue Stand ersetzt, und die
// Mail, auf die geantwortet bzw. die weitergeleitet wird. Beide gehören zu dem Postfach, in dem
// sie liegen, nicht zu dem, über das gerade gespeichert oder gesendet wird: im Schreibfenster
// lässt sich der Absender wechseln, und dieselbe UID ist im anderen Postfach eine fremde Mail.
// Deshalb trägt der Verweis sein Postfach, und vor jeder Änderung wird geprüft, dass unter der UID
// noch dieselbe Mail liegt. Fehlt etwas davon, geschieht nichts (schlimmstenfalls bleibt ein alter
// Entwurf liegen, nie verschwindet eine fremde Mail).

// located sagt, ob der Verweis vollständig genug ist, um etwas zu ändern.
func (r *messageRef) located() bool {
	return r != nil && r.Account > 0 && r.UID > 0 && validFolderPath(r.Folder) && (r.UIDValidity != 0 || r.MessageID != "")
}

// samePlace sagt, ob zwei Verweise dieselbe Stelle meinen.
func (r *messageRef) samePlace(o messageRef) bool {
	return r.Account == o.Account && r.Folder == o.Folder && r.UID == o.UID
}

func bareMessageID(s string) string { return strings.Trim(strings.TrimSpace(s), "<>") }

// newRef beschreibt die Mail unter dieser UID so, wie der Server sie später wieder nennt.
func newRef(pc *pconn, account int64, folder string, uid imap.UID) (messageRef, error) {
	ref := messageRef{Account: account, Folder: folder, UID: uint32(uid)}
	if uid == 0 {
		// Die 0 hieße auf dem Server "die letzte Mail des Ordners".
		return ref, errNotFound
	}
	sel, err := selectFolder(pc, folder, false)
	if err != nil {
		return ref, err
	}
	ref.UIDValidity = sel.UIDValidity
	msgs, err := pc.client.Fetch(imap.UIDSetNum(uid), &imap.FetchOptions{UID: true, Envelope: true}).Collect()
	if err != nil {
		return ref, err
	}
	if len(msgs) == 0 {
		return ref, errNotFound
	}
	if msgs[0].Envelope != nil {
		ref.MessageID = bareMessageID(msgs[0].Envelope.MessageID)
	}
	return ref, nil
}

// checkRef prüft, dass unter der UID des Verweises noch dieselbe Mail liegt, sonst errNotFound.
func checkRef(pc *pconn, ref *messageRef) error {
	cur, err := newRef(pc, ref.Account, ref.Folder, imap.UID(ref.UID))
	if err != nil {
		return err
	}
	if (ref.UIDValidity != 0 && ref.UIDValidity != cur.UIDValidity) || (ref.MessageID != "" && bareMessageID(ref.MessageID) != cur.MessageID) {
		return errNotFound
	}
	return nil
}

// withRef führt fn auf einer Verbindung zum Postfach des Verweises aus, wenn es dem Konto gehört
// und dort noch dieselbe Mail liegt.
func (m *Module) withRef(ctx context.Context, key poolKey, ref *messageRef, fn func(pc *pconn) error) error {
	if !ref.located() {
		return errNotFound
	}
	if ref.Account != key.account {
		// Nur eigene Postfächer mit eingeschaltetem Mail-Client.
		if _, err := m.accounts.MailAccount(ctx, key.user, ref.Account); err != nil {
			return err
		}
		key.account = ref.Account
	}
	return m.withConn(ctx, key, func(pc *pconn) error {
		if err := checkRef(pc, ref); err != nil {
			return err
		}
		return fn(pc)
	})
}

// removeDraft löscht einen Entwurf endgültig in seinem eigenen Postfach.
func (m *Module) removeDraft(ctx context.Context, key poolKey, ref *messageRef) error {
	uid := imap.UID(0)
	if ref != nil {
		uid = imap.UID(ref.UID)
	}
	err := m.withRef(ctx, key, ref, func(pc *pconn) error { return expungeUID(pc, ref.Folder, uid) })
	if err != nil {
		return err
	}
	m.dropCached(ctx, ref.Account, ref.Folder, []imap.UID{uid})
	m.forgetSync(ref.Account) // Liste neu abgleichen (sync.go)
	return nil
}

// markReferenced markiert die beantwortete bzw. weitergeleitete Mail in ihrem eigenen Postfach.
func (m *Module) markReferenced(ctx context.Context, key poolKey, ref *messageRef) error {
	return m.withRef(ctx, key, ref, func(pc *pconn) error {
		flag := imap.FlagAnswered
		if ref.Kind == "forward" {
			flag = imap.Flag("$Forwarded")
		}
		uid := imap.UID(ref.UID)
		if err := pc.client.Store(imap.UIDSetNum(uid), &imap.StoreFlags{Op: imap.StoreFlagsAdd, Silent: true,
			Flags: []imap.Flag{flag}}, nil).Close(); err != nil {
			return err
		}
		if flag == imap.FlagAnswered {
			m.updateCachedFlags(ctx, ref.Account, ref.Folder, []imap.UID{uid}, "answered", true)
		}
		m.forgetSync(ref.Account)
		return nil
	})
}
