package files

import (
	"context"
	"database/sql"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// HTTP-Wege der Speicherpfade (docs_storage.go).

type storagePathReq struct {
	Name     string `json:"name"`
	Template string `json:"template"`
	AreaID   int64  `json:"areaId"`
	Private  bool   `json:"private"`
}

func (m *Module) handleStoragePaths(w http.ResponseWriter, r *http.Request) {
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	list, err := m.visibleStoragePaths(r.Context(), v.User.ID)
	if err != nil {
		m.fail(w, err)
		return
	}
	grants := m.grantCounts(r.Context(), grantStoragePath)
	for i := range list {
		list[i].GrantCount = grants[list[i].ID]
	}
	writeJSON(w, http.StatusOK, list)
}

// validateStoragePath prüft Name, Vorlage und Bereich (0 oder ein Bereich, den das Konto sieht).
func (m *Module) validateStoragePath(r *http.Request, v *Viewer, req *storagePathReq) error {
	req.Name = strings.TrimSpace(req.Name)
	req.Template = strings.TrimSpace(req.Template)
	if !validLabel(req.Name) {
		return errInvalidLabel
	}
	if err := validateTemplate(req.Template); err != nil {
		return err
	}
	if req.AreaID != 0 {
		a, err := m.areas.Get(r.Context(), req.AreaID)
		if err != nil || len(v.EntryPoints(a)) == 0 {
			return errInvalidStoragePath
		}
	}
	return nil
}

func (m *Module) handleStoragePathCreate(w http.ResponseWriter, r *http.Request) {
	var req storagePathReq
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, err)
		return
	}
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	if err := m.validateStoragePath(r, v, &req); err != nil {
		m.fail(w, err)
		return
	}
	var owner sql.NullInt64
	if req.Private {
		owner = nullID(v.User.ID)
	}
	res, err := m.db.ExecContext(r.Context(), `INSERT INTO storage_paths(name, owner_id, area_id, template, created_at)
		VALUES(?, ?, ?, ?, ?)`, req.Name, owner, req.AreaID, req.Template, m.now().Unix())
	if err != nil {
		m.fail(w, uniqueErr(err, errStorageNameTaken))
		return
	}
	id, _ := res.LastInsertId()
	sp, err := m.storagePathByID(r.Context(), id)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, sp)
}

// storagePathForChange lädt einen Speicherpfad, den das Konto ändern darf: eigene private immer,
// gemeinsame nur als Administrator. Fremde private gibt es für es nicht.
func (m *Module) storagePathForChange(r *http.Request, v *Viewer) (StoragePath, error) {
	sp, err := m.storagePathByID(r.Context(), pathID(r))
	if err != nil {
		return StoragePath{}, err
	}
	if sp.Private && sp.ownerID != v.User.ID {
		return StoragePath{}, errNotFound
	}
	if !sp.Private && !v.User.IsAdmin {
		return StoragePath{}, errForbidden
	}
	return sp, nil
}

// storagePathUpdateReq: wie beim Anlegen, private aber als Zeiger (fehlt: unverändert).
type storagePathUpdateReq struct {
	storagePathReq
	Private *bool `json:"private"`
}

// storagePathUse zählt, was einen gemeinsamen Speicherpfad außer dem Konto selbst nutzt. Solange
// etwas davon nicht 0 ist, darf er nicht privat werden (409 storage_path_in_use).
type storagePathUse struct {
	Error          string `json:"error"`
	Correspondents int    `json:"correspondents"`
	Tags           int    `json:"tags"`
	DocTypes       int    `json:"docTypes"`
	Rules          int    `json:"rules"`
	Grants         int    `json:"grants"`
	Documents      int    `json:"documents"`
}

func (u storagePathUse) inUse() bool {
	return u.Correspondents+u.Tags+u.DocTypes+u.Rules+u.Grants+u.Documents > 0
}

// storagePathUsedByOthers zählt die Verweise, die nach dem Wechsel zu privat (Besitzer userID)
// auf einen Speicherpfad zeigten, den ihr Besitzer nicht mehr sehen dürfte: alle
// Korrespondenten und Typen (gemeinsam), Schlagworte und Regeln, die nicht dem Konto gehören,
// Rechte, und Dokumente außerhalb seines persönlichen Bereichs (andere könnten sie sehen).
func (m *Module) storagePathUsedByOthers(ctx context.Context, id, userID int64) (storagePathUse, error) {
	u := storagePathUse{Error: "storage_path_in_use"}
	err := m.db.QueryRowContext(ctx, `SELECT
		(SELECT count(*) FROM correspondents WHERE storage_path_id = ?1),
		(SELECT count(*) FROM tags WHERE storage_path_id = ?1 AND ifnull(owner_id, 0) != ?2),
		(SELECT count(*) FROM doc_types WHERE storage_path_id = ?1),
		(SELECT count(*) FROM rules WHERE storage_path_id = ?1 AND ifnull(owner_id, 0) != ?2),
		(SELECT count(*) FROM doc_grants WHERE kind = ?3 AND target_id = ?1),
		(SELECT count(*) FROM documents d WHERE d.storage_path_id = ?1 AND NOT EXISTS
			(SELECT 1 FROM areas a WHERE a.id = d.area_id AND a.kind = 'personal' AND a.owner_id = ?2))`,
		id, userID, grantStoragePath).Scan(&u.Correspondents, &u.Tags, &u.DocTypes, &u.Rules, &u.Grants, &u.Documents)
	return u, err
}

func (m *Module) handleStoragePathUpdate(w http.ResponseWriter, r *http.Request) {
	var req storagePathUpdateReq
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, err)
		return
	}
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	sp, err := m.storagePathForChange(r, v)
	if err != nil {
		m.fail(w, err)
		return
	}
	// Gemeinsam und privat umschalten nur Administratoren; storagePathForChange hat schon
	// sichergestellt, dass ein privater ihnen selbst gehört. Privat wird er für das Konto selbst.
	private := sp.Private
	if req.Private != nil && *req.Private != sp.Private {
		if !v.User.IsAdmin {
			m.fail(w, errForbidden)
			return
		}
		private = *req.Private
		if private {
			use, err := m.storagePathUsedByOthers(r.Context(), sp.ID, v.User.ID)
			if err != nil {
				m.fail(w, err)
				return
			}
			if use.inUse() {
				writeJSON(w, http.StatusConflict, use)
				return
			}
		}
	}
	req.storagePathReq.Private = private
	if err := m.validateStoragePath(r, v, &req.storagePathReq); err != nil {
		m.fail(w, err)
		return
	}
	var owner sql.NullInt64
	if private {
		owner = nullID(v.User.ID)
		if sp.Private {
			owner = nullID(sp.ownerID)
		}
	}
	if _, err := m.db.ExecContext(r.Context(), "UPDATE storage_paths SET name = ?, template = ?, area_id = ?, owner_id = ? WHERE id = ?",
		req.Name, req.Template, req.AreaID, owner, sp.ID); err != nil {
		m.fail(w, uniqueErr(err, errStorageNameTaken))
		return
	}
	if req.Template != sp.Template || req.AreaID != sp.AreaID {
		m.refileAll(v)
	}
	sp, err = m.storagePathByID(r.Context(), sp.ID)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, sp)
}

func (m *Module) handleStoragePathDelete(w http.ResponseWriter, r *http.Request) {
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	sp, err := m.storagePathForChange(r, v)
	if err != nil {
		m.fail(w, err)
		return
	}
	// Die Verweise an Dokumenten, Korrespondenten, Schlagworten und Regeln fallen über
	// ON DELETE SET NULL weg; die Dateien bleiben, wo sie sind.
	if _, err := m.db.ExecContext(r.Context(), "DELETE FROM storage_paths WHERE id = ?", sp.ID); err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

type storagePreviewReq struct {
	Template string `json:"template"`
	DocID    int64  `json:"docId"`
	// Area und Path nennen das Dokument, wenn DocID fehlt.
	Area int64  `json:"area"`
	Path string `json:"path"`
	// Überschreibungen für die Vorschau vor dem Ablegen (Eingangskarte): ungespeicherte Angaben
	// der Karte. StoragePathID statt Template; fehlt sie, gilt die Folge wie beim Ablegen
	// (Dokument, Vorschlag, Korrespondent, Dokumententyp, Schlagwort, einziger Speicherpfad).
	StoragePathID   *int64   `json:"storagePathId"`
	Title           *string  `json:"title"`
	CorrespondentID *int64   `json:"correspondentId"`
	DocTypeID       *int64   `json:"docTypeId"`
	TagIDs          *[]int64 `json:"tagIds"`
	Date            *string  `json:"date"`
}

// storagePreviewResp: path ist der Pfad im Zielbereich (bei taken schon mit freiem Namen),
// area und areaId nennen den Zielbereich (nur bei einem Dokument mit Speicherpfad).
type storagePreviewResp struct {
	Path            string `json:"path"`
	Error           string `json:"error,omitempty"`
	Area            string `json:"area,omitempty"`
	AreaID          int64  `json:"areaId,omitempty"`
	Taken           bool   `json:"taken,omitempty"`
	StoragePathID   int64  `json:"storagePathId,omitempty"`
	StoragePathName string `json:"storagePathName,omitempty"`
}

// handleStoragePathPreview füllt eine Vorlage mit den Angaben eines Dokuments (das das Konto
// lesen darf) oder mit Beispielwerten und zeigt den Pfad, der entstünde. Mit Überschreibungen
// (storagePathId, title, ...) rechnet sie das Ziel des Ablegens wie fileDoc, ohne etwas zu ändern.
func (m *Module) handleStoragePathPreview(w http.ResponseWriter, r *http.Request) {
	var req storagePreviewReq
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, err)
		return
	}
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	if req.isTarget() {
		res, err := m.previewTarget(r.Context(), v, req)
		if err != nil {
			m.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, res)
		return
	}
	if err := validateTemplate(req.Template); err != nil {
		writeJSON(w, http.StatusOK, storagePreviewResp{Error: "invalid_storage_template"})
		return
	}
	vals := docValues{Correspondent: "Stadtwerke", Title: "Rechnung 2026-11", Created: "2026-11-30",
		Added: time.Date(2026, 11, 30, 9, 0, 0, 0, time.Local), Tags: []string{"Rechnung", "Strom"},
		Owner: v.User.Username, OriginalName: "scan_0042", Filename: "scan_0042"}
	ext := ".pdf"
	if req.DocID != 0 {
		if d, err := m.docByID(r.Context(), req.DocID); err == nil && m.docAccess(r.Context(), v, d) >= Read {
			if info, err := m.loadDocInfo(r.Context(), d, nil); err == nil {
				vals = info.values()
				ext = fileExt(lastSegment(d.Path))
			}
		}
	}
	dir, base := renderStoragePath(req.Template, vals)
	if base == "" {
		writeJSON(w, http.StatusOK, storagePreviewResp{Error: "invalid_storage_template"})
		return
	}
	writeJSON(w, http.StatusOK, storagePreviewResp{Path: join(dir, base+ext)})
}

// isTarget: die Anfrage fragt nach dem Ziel eines Dokuments statt nach einer Vorlage.
func (req storagePreviewReq) isTarget() bool {
	return req.StoragePathID != nil || req.Title != nil || req.CorrespondentID != nil || req.DocTypeID != nil ||
		req.TagIDs != nil || req.Date != nil || (req.Template == "" && (req.DocID != 0 || req.Path != ""))
}

// previewTarget rechnet, wohin fileDoc ein Dokument mit diesen Angaben legen würde. Leserecht
// (Stufe Lesen der Sicht Dokumente) genügt; ein Speicherpfad, den das Konto nicht verwenden
// darf, ergibt 404. Ohne Speicherpfad bleibt path leer.
func (m *Module) previewTarget(ctx context.Context, v *Viewer, req storagePreviewReq) (storagePreviewResp, error) {
	var d docRow
	var err error
	if req.DocID != 0 {
		d, err = m.docByID(ctx, req.DocID)
	} else if p, cerr := cleanRel(req.Path); cerr == nil {
		d, err = m.docAt(ctx, req.Area, p)
	} else {
		err = cerr
	}
	if err != nil || m.docAccess(ctx, v, d) < Read {
		return storagePreviewResp{}, errNotFound
	}
	if req.Title != nil {
		d.Title = strings.TrimSpace(*req.Title)
	}
	if req.CorrespondentID != nil {
		d.CorrespondentID = *req.CorrespondentID
	}
	if req.DocTypeID != nil {
		d.DocTypeID = *req.DocTypeID
	}
	if req.Date != nil {
		d.Date = strings.TrimSpace(*req.Date)
		if d.Date != "" {
			if _, err := time.Parse("2006-01-02", d.Date); err != nil {
				d.Date = ""
			}
		}
	}
	var ov *overrides
	if req.TagIDs != nil {
		// Nur Schlagworte, die das Konto sieht, wie beim Setzen (applyMeta).
		visible, err := m.visibleTagSet(ctx, v.User.ID)
		if err != nil {
			return storagePreviewResp{}, err
		}
		ov = &overrides{tagsSet: true, tags: []int64{}}
		for _, id := range *req.TagIDs {
			if visible[id] {
				ov.tags = append(ov.tags, id)
			}
		}
	}
	if req.StoragePathID != nil {
		id := *req.StoragePathID
		if id == 0 {
			return storagePreviewResp{}, nil
		}
		if _, err := m.storagePathByID(ctx, id); err != nil || !m.storagePathVisible(ctx, v.User.ID, id) {
			return storagePreviewResp{}, errNotFound
		}
	}
	info, dst, want, err := m.planTarget(ctx, v, d, ov, req.StoragePathID)
	if err != nil {
		return storagePreviewResp{}, err
	}
	if !info.hasStorage {
		return storagePreviewResp{}, nil
	}
	res := storagePreviewResp{StoragePathID: info.storage.ID, StoragePathName: info.storage.Name}
	if want == "" {
		res.Error = "invalid_storage_template"
		return res, nil
	}
	res.Area, res.AreaID = dst.Name, dst.ID
	res.Path, res.Taken = m.freeTarget(v, d, dst, want)
	return res, nil
}

// planTarget rechnet, wohin ein Dokument mit den Angaben in d (Schlagworte wahlweise aus ov)
// abgelegt würde. Speicherpfad wie in fileDoc: gewählt (chosen, schon geprüft), am Dokument, aus
// dem Vorschlag, dann über loadDocInfo die Vorgaben, zuletzt der einzige des Kontos. Ohne
// Speicherpfad ist info.hasStorage false, ohne brauchbare Vorlage want leer.
func (m *Module) planTarget(ctx context.Context, v *Viewer, d docRow, ov *overrides, chosen *int64) (docInfo, Area, string, error) {
	if chosen != nil {
		d.StoragePathID = *chosen
	} else if d.StoragePathID == 0 && m.storagePathVisible(ctx, v.User.ID, d.Sug.StoragePathID) {
		d.StoragePathID = d.Sug.StoragePathID
	}
	info, err := m.loadDocInfo(ctx, d, ov)
	if err != nil {
		return info, Area{}, "", err
	}
	if !info.hasStorage && chosen == nil {
		if id := m.soleStoragePath(ctx, v.User.ID); id != 0 {
			d.StoragePathID = id
			if info, err = m.loadDocInfo(ctx, d, ov); err != nil {
				return info, Area{}, "", err
			}
		}
	}
	dst, want, ok := m.storageTarget(ctx, info)
	if !ok {
		return info, Area{}, "", nil
	}
	return info, dst, want, nil
}

// freeTarget: belegter Name wie bei placeDoc "Name (2)", der eigene Pfad zählt als frei. Nur, wenn
// das Konto den Zielordner lesen darf; sonst verriete die Vorschau, welche Dateien dort liegen.
func (m *Module) freeTarget(v *Viewer, d docRow, dst Area, want string) (string, bool) {
	dir := parentOf(want)
	if v.Level(dst, dir) < Read {
		return want, false
	}
	root, err := m.areas.Open(dst)
	if err != nil {
		return want, false
	}
	defer root.Close()
	final := join(dir, uniqueName(lastSegment(want), func(n string) bool {
		p := join(dir, n)
		if dst.ID == d.AreaID && p == d.Path {
			return false
		}
		return exists(root, p)
	}))
	return final, final != want
}

// handleStoragePathAffected zählt, welche Dokumente eine geänderte Vorlage (template, areaId)
// verschieben würde, bevor sie gespeichert ist.
func (m *Module) handleStoragePathAffected(w http.ResponseWriter, r *http.Request) {
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	sp, err := m.storagePathForChange(r, v)
	if err != nil {
		m.fail(w, err)
		return
	}
	ov := &overrides{templates: map[int64]string{}, areas: map[int64]int64{}}
	if t := strings.TrimSpace(r.URL.Query().Get("template")); t != "" {
		if err := validateTemplate(t); err != nil {
			m.fail(w, err)
			return
		}
		ov.templates[sp.ID] = t
	}
	if s := r.URL.Query().Get("areaId"); s != "" {
		id, _ := strconv.ParseInt(s, 10, 64)
		ov.areas[sp.ID] = id
	}
	m.writeAffected(w, r, v, ov)
}

// handleCorrespondentAffected: Vorschau für einen neuen Namen oder Speicherpfad.
func (m *Module) handleCorrespondentAffected(w http.ResponseWriter, r *http.Request) {
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	id := pathID(r)
	ov := &overrides{corrNames: map[int64]string{}, corrSP: map[int64]int64{}}
	if n := strings.TrimSpace(r.URL.Query().Get("name")); n != "" {
		ov.corrNames[id] = n
	}
	if s := r.URL.Query().Get("storagePathId"); s != "" {
		sp, _ := strconv.ParseInt(s, 10, 64)
		ov.corrSP[id] = sp
	}
	m.writeAffected(w, r, v, ov)
}

// handleTagAffected: Vorschau für einen neuen Namen oder Speicherpfad eines Schlagworts.
func (m *Module) handleTagAffected(w http.ResponseWriter, r *http.Request) {
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	t, err := m.tagForChange(r, v)
	if err != nil {
		m.fail(w, err)
		return
	}
	ov := &overrides{tagNames: map[int64]string{}, tagSP: map[int64]int64{}}
	if n := strings.TrimSpace(r.URL.Query().Get("name")); n != "" {
		ov.tagNames[t.ID] = n
	}
	if s := r.URL.Query().Get("storagePathId"); s != "" {
		sp, _ := strconv.ParseInt(s, 10, 64)
		ov.tagSP[t.ID] = sp
	}
	m.writeAffected(w, r, v, ov)
}

func (m *Module) writeAffected(w http.ResponseWriter, r *http.Request, v *Viewer, ov *overrides) {
	aff, _, err := m.affectedBy(r.Context(), v, ov)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, aff)
}
