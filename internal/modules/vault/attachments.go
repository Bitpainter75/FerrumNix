package vault

// Anhänge an Einträgen: verschlüsselt im Browser (eigener Schlüssel je Anhang, verpackt mit dem
// Schlüssel des Eintrags; Name, Typ und Größe verschlüsselt in meta). Der Server sieht nur den
// Geheimtext und seine Länge. Der Inhalt liegt als Datei unter data/vault/<Konto>/<Nummer>, nicht
// in der Datenbank; geschrieben über eine Zwischendatei unter data/tmp/vault und Umbenennen.
// Schreiben und Löschen nur der Besitzer; lesen auch Empfänger nach denselben Regeln wie die
// Einträge. Gelöschte Einträge, Tresore und Konten räumen ihre Dateien ab; was übrig bleibt
// (etwa nach einem Absturz), entfernt der Job vault-attachments-cleanup.

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/jobs"
)

const (
	// MaxAttachmentMB ist die Obergrenze je Datei (Klartext); cfg.files.maxUploadMB gilt, wenn
	// kleiner und nicht 0.
	MaxAttachmentMB = 25
	// MaxAttachmentsPerItem je Eintrag.
	MaxAttachmentsPerItem = 20
	// MaxAttachmentBytesPerUser: Summe des Geheimtexts aller Anhänge eines Kontos.
	MaxAttachmentBytesPerUser = 1 << 30
	// attachmentOverhead: IV (12) und Prüfsumme (16) von AES-GCM.
	attachmentOverhead = 28
	maxMetaBlob        = 4096
)

// Attachment ist ein Anhang, wie ihn der Server kennt.
type Attachment struct {
	ID        string `json:"id"`
	ItemID    string `json:"itemId"`
	OwnerID   int64  `json:"ownerId"`
	Size      int64  `json:"size"`
	KeyWrap   string `json:"keyWrap"`
	Meta      string `json:"meta"`
	CreatedAt int64  `json:"createdAt"`
}

// readableItemSQL: das Konto besitzt den Eintrag oder bekommt ihn geteilt (direkt oder über
// eine Gruppe mit gültigem Schlüssel), wie in /shared. Parameter: Konto viermal.
const readableItemSQL = `(i.owner_id = ? OR EXISTS (SELECT 1 FROM vault_shares s
	JOIN vault_share_keys k ON k.share_id = s.id AND k.user_id = ?
	WHERE ((s.kind = 'item' AND s.target_id = i.id)
		OR (s.kind = 'group' AND i.group_id IS NOT NULL AND s.target_id = i.group_id
			AND k.key_version = (SELECT g.key_version FROM vault_groups g WHERE g.id = i.group_id)))
	AND (s.user_id = ? OR EXISTS (SELECT 1 FROM group_members gm WHERE gm.group_id = s.group_id AND gm.user_id = ?))))`

func (m *Module) attachmentLimit(ctx context.Context) int64 {
	mb := MaxAttachmentMB
	if m.maxUploadMB != nil {
		if v := m.maxUploadMB(ctx); v > 0 && v < mb {
			mb = v
		}
	}
	return int64(mb) << 20
}

func (m *Module) userDir(uid int64) string {
	return filepath.Join(m.dataDir, "vault", strconv.FormatInt(uid, 10))
}

func (m *Module) attachmentPath(uid int64, id string) string {
	return filepath.Join(m.userDir(uid), id)
}

func (m *Module) tmpDir() string { return filepath.Join(m.dataDir, "tmp", "vault") }

func (m *Module) handleAttachments(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	rows, err := m.db.QueryContext(r.Context(), `SELECT a.id, a.item_id, a.owner_id, a.size, a.key_wrap, a.meta, a.created_at
		FROM vault_attachments a JOIN vault_items i ON i.id = a.item_id
		WHERE `+readableItemSQL+` ORDER BY a.created_at, a.id`, u.ID, u.ID, u.ID, u.ID)
	if err != nil {
		m.internal(w, "attachments", err)
		return
	}
	defer rows.Close()
	out := []Attachment{}
	for rows.Next() {
		var a Attachment
		if err := rows.Scan(&a.ID, &a.ItemID, &a.OwnerID, &a.Size, &a.KeyWrap, &a.Meta, &a.CreatedAt); err != nil {
			m.internal(w, "attachments", err)
			return
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		m.internal(w, "attachments", err)
		return
	}
	var used int64
	if err := m.db.QueryRowContext(r.Context(), "SELECT COALESCE(SUM(size), 0) FROM vault_attachments WHERE owner_id = ?", u.ID).Scan(&used); err != nil {
		m.internal(w, "attachments", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"attachments": out, "used": used, "quota": MaxAttachmentBytesPerUser,
		"maxFile": m.attachmentLimit(r.Context()), "maxPerItem": MaxAttachmentsPerItem})
}

// attachmentCounts: Zahl der Anhänge des Eintrags und belegter Platz des Kontos.
func attachmentCounts(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, uid int64, itemID string) (perItem int, used int64, err error) {
	if err = q.QueryRowContext(ctx, "SELECT COUNT(*) FROM vault_attachments WHERE item_id = ?", itemID).Scan(&perItem); err != nil {
		return
	}
	err = q.QueryRowContext(ctx, "SELECT COALESCE(SUM(size), 0) FROM vault_attachments WHERE owner_id = ?", uid).Scan(&used)
	return
}

func randomName() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// handleAttachmentUpload nimmt den Geheimtext als Körper; Nummer, verpackter Schlüssel und
// verschlüsselte Angaben kommen als Kopfzeilen (nie in der Adresse, die im Log landen kann).
func (m *Module) handleAttachmentUpload(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	ctx := r.Context()
	if m.dataDir == "" {
		writeError(w, http.StatusNotImplemented, "attachments_unavailable")
		return
	}
	itemID := r.PathValue("id")
	attID := r.Header.Get("X-Vault-Attachment-Id")
	keyWrap := r.Header.Get("X-Vault-Key-Wrap")
	meta := r.Header.Get("X-Vault-Meta")
	if !validID(itemID) || !validID(attID) || !validBlob(keyWrap, maxKeyBlob) || !validBlob(meta, maxMetaBlob) {
		writeError(w, http.StatusBadRequest, "invalid_attachment")
		return
	}
	if _, err := m.ownItem(ctx, u.ID, itemID); errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "not_found")
		return
	} else if err != nil {
		m.internal(w, "attachment item", err)
		return
	}
	limit := m.attachmentLimit(ctx)
	maxCipher := limit + attachmentOverhead
	if r.ContentLength > maxCipher {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "attachment_too_large", "limit": limit})
		return
	}
	perItem, used, err := attachmentCounts(ctx, m.db, u.ID, itemID)
	if err != nil {
		m.internal(w, "attachment counts", err)
		return
	}
	if perItem >= MaxAttachmentsPerItem {
		writeError(w, http.StatusConflict, "too_many_attachments")
		return
	}
	if r.ContentLength > 0 && used+r.ContentLength > MaxAttachmentBytesPerUser {
		writeError(w, http.StatusConflict, "attachment_quota")
		return
	}
	if err := os.MkdirAll(m.tmpDir(), 0o700); err != nil {
		m.internal(w, "attachment tmp", err)
		return
	}
	tmp := filepath.Join(m.tmpDir(), randomName()+".part")
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		m.internal(w, "attachment tmp", err)
		return
	}
	defer os.Remove(tmp)
	n, err := io.Copy(f, http.MaxBytesReader(w, r.Body, maxCipher))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "attachment_too_large", "limit": limit})
			return
		}
		writeError(w, http.StatusBadRequest, "upload_failed")
		return
	}
	if n <= attachmentOverhead {
		writeError(w, http.StatusBadRequest, "invalid_attachment")
		return
	}
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		m.internal(w, "attachment", err)
		return
	}
	defer tx.Rollback()
	perItem, used, err = attachmentCounts(ctx, tx, u.ID, itemID)
	if err != nil {
		m.internal(w, "attachment counts", err)
		return
	}
	if perItem >= MaxAttachmentsPerItem {
		writeError(w, http.StatusConflict, "too_many_attachments")
		return
	}
	if used+n > MaxAttachmentBytesPerUser {
		writeError(w, http.StatusConflict, "attachment_quota")
		return
	}
	now := m.now().Unix()
	if _, err := tx.ExecContext(ctx, `INSERT INTO vault_attachments(id, item_id, owner_id, size, key_wrap, meta, created_at)
		SELECT ?, id, owner_id, ?, ?, ?, ? FROM vault_items WHERE id = ? AND owner_id = ?`,
		attID, n, keyWrap, meta, now, itemID, u.ID); err != nil {
		if strings.Contains(err.Error(), "UNIQUE") || strings.Contains(err.Error(), "PRIMARY KEY") {
			writeError(w, http.StatusConflict, "attachment_exists")
			return
		}
		m.internal(w, "attachment", err)
		return
	}
	if err := os.MkdirAll(m.userDir(u.ID), 0o700); err != nil {
		m.internal(w, "attachment dir", err)
		return
	}
	final := m.attachmentPath(u.ID, attID)
	if err := os.Rename(tmp, final); err != nil {
		m.internal(w, "attachment rename", err)
		return
	}
	if err := tx.Commit(); err != nil {
		os.Remove(final)
		m.internal(w, "attachment", err)
		return
	}
	writeJSON(w, http.StatusOK, Attachment{ID: attID, ItemID: itemID, OwnerID: u.ID, Size: n, KeyWrap: keyWrap, Meta: meta, CreatedAt: now})
}

func (m *Module) handleAttachmentDownload(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	id := r.PathValue("id")
	var owner int64
	err := m.db.QueryRowContext(r.Context(), `SELECT a.owner_id FROM vault_attachments a JOIN vault_items i ON i.id = a.item_id
		WHERE a.id = ? AND `+readableItemSQL, id, u.ID, u.ID, u.ID, u.ID).Scan(&owner)
	if errors.Is(err, sql.ErrNoRows) || !validID(id) || m.dataDir == "" {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	if err != nil {
		m.internal(w, "attachment", err)
		return
	}
	f, err := os.Open(m.attachmentPath(owner, id))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeError(w, http.StatusNotFound, "attachment_missing")
			return
		}
		m.internal(w, "attachment open", err)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		writeError(w, http.StatusNotFound, "attachment_missing")
		return
	}
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Cache-Control", "private, no-store")
	h.Set("Content-Length", strconv.FormatInt(st.Size(), 10))
	io.Copy(w, f)
}

func (m *Module) handleAttachmentDelete(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	id := r.PathValue("id")
	res, err := m.db.ExecContext(r.Context(), "DELETE FROM vault_attachments WHERE id = ? AND owner_id = ?", id, u.ID)
	if err != nil {
		m.internal(w, "attachment delete", err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	if validID(id) && m.dataDir != "" {
		os.Remove(m.attachmentPath(u.ID, id))
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// itemAttachmentIDs nennt die Anhänge eines eigenen Eintrags (vor dem Löschen).
func (m *Module) itemAttachmentIDs(ctx context.Context, uid int64, itemID string) []string {
	rows, err := m.db.QueryContext(ctx, "SELECT id FROM vault_attachments WHERE item_id = ? AND owner_id = ?", itemID, uid)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			out = append(out, id)
		}
	}
	return out
}

func (m *Module) removeAttachmentFiles(uid int64, ids []string) {
	if m.dataDir == "" {
		return
	}
	for _, id := range ids {
		if validID(id) {
			os.Remove(m.attachmentPath(uid, id))
		}
	}
}

// removeUserAttachments löscht alle Dateien eines Kontos (Tresor löschen).
func (m *Module) removeUserAttachments(uid int64) {
	if m.dataDir != "" {
		os.RemoveAll(m.userDir(uid))
	}
}

// CleanupAttachments entfernt Dateien ohne Eintrag in der Datenbank (gelöschte Konten, Abbrüche)
// und alte Zwischendateien. Junge Dateien bleiben, damit ein laufendes Hochladen nicht stört.
func (m *Module) CleanupAttachments(ctx context.Context) (int, error) {
	if m.dataDir == "" {
		return 0, nil
	}
	cutoff := m.now().Add(-time.Hour)
	removed := 0
	if ents, err := os.ReadDir(m.tmpDir()); err == nil {
		for _, e := range ents {
			if info, err := e.Info(); err == nil && info.ModTime().Before(cutoff) {
				if os.Remove(filepath.Join(m.tmpDir(), e.Name())) == nil {
					removed++
				}
			}
		}
	}
	root := filepath.Join(m.dataDir, "vault")
	users, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return removed, nil
	}
	if err != nil {
		return removed, err
	}
	for _, ud := range users {
		uid, err := strconv.ParseInt(ud.Name(), 10, 64)
		if err != nil || !ud.IsDir() {
			continue
		}
		known := map[string]bool{}
		rows, err := m.db.QueryContext(ctx, "SELECT id FROM vault_attachments WHERE owner_id = ?", uid)
		if err != nil {
			return removed, err
		}
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return removed, err
			}
			known[id] = true
		}
		rows.Close()
		// Nur eine vollständige Liste sagt, was verwaist ist; sonst gingen gültige Anhänge verloren.
		if err := rows.Err(); err != nil {
			return removed, err
		}
		dir := filepath.Join(root, ud.Name())
		files, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		left := 0
		for _, f := range files {
			if known[f.Name()] {
				left++
				continue
			}
			info, err := f.Info()
			if err != nil || !info.ModTime().Before(cutoff) {
				left++
				continue
			}
			if os.RemoveAll(filepath.Join(dir, f.Name())) == nil {
				removed++
			} else {
				left++
			}
		}
		if left == 0 {
			os.Remove(dir)
		}
	}
	return removed, nil
}

// Jobs des Moduls.
func (m *Module) Jobs() []jobs.Job {
	return []jobs.Job{{
		Name:     "vault-attachments-cleanup",
		Interval: 6 * time.Hour,
		Quiet:    true,
		Run: func(ctx context.Context) (string, error) {
			n, err := m.CleanupAttachments(ctx)
			if n == 0 {
				return "", err
			}
			return strconv.Itoa(n) + " orphaned vault attachment files removed", err
		},
	}}
}
