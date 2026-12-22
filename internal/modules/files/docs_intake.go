package files

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/notify"
)

// Notifier legt Hinweise für Konten an (internal/notify). Über eine Schnittstelle, damit das
// Modul ohne Hinweise lauffähig bleibt und Tests mitlesen können.
type Notifier interface {
	Create(ctx context.Context, userID int64, kind, title, body, link string) error
}

// SetNotifier verbindet das Modul mit den Hinweisen; main.go ruft es beim Start auf.
func (m *Module) SetNotifier(n Notifier) { m.notifier = n }

// Dateien, die aus einem Eingang zu Dokumenten werden, stehen an dieser einen Stelle:
//   - PDF: Texterkennung an Ort und Stelle;
//   - Bilder, die ocrmypdf direkt nimmt (ocrImageExtensions): daraus wird ein PDF daneben;
//   - Bilder, die vorher umgewandelt werden (convertImageExtensions, docs_convert.go): erst in
//     JPEG oder PNG, dann wie die übrigen Bilder;
//   - Formate mit Text (docTextExtensions): ohne Texterkennung, den Text liest der Indexer.
var ocrImageExtensions = map[string]bool{".jpg": true, ".jpeg": true, ".png": true, ".tif": true, ".tiff": true}

var convertImageExtensions = map[string]bool{
	".heic": true, ".heif": true, ".hif": true, ".avif": true, ".webp": true, ".bmp": true, ".gif": true,
}

// docTextExtensions: Office-Dateien, RTF und einfache Textformate. Sie werden im Eingang
// Dokumente ohne Texterkennung (ocr_state skipped); ihren Text liefert Indexer.extract (Office
// und RTF über officetext.go, die übrigen über textExtensions), er dient Datumserkennung,
// Regeln und der Suche der Sicht Dokumente.
var docTextExtensions = map[string]bool{
	".docx": true, ".xlsx": true, ".pptx": true, ".odt": true, ".ods": true, ".odp": true, ".rtf": true,
	".txt": true, ".text": true, ".csv": true, ".tsv": true, ".md": true, ".markdown": true,
	".json": true, ".xml": true, ".log": true,
}

func isDocCandidate(name string) bool {
	ext := strings.ToLower(path.Ext(name))
	return ext == ".pdf" || ocrImageExtensions[ext] || convertImageExtensions[ext] || docTextExtensions[ext]
}

// isImageDoc: Bilder, aus denen die Texterkennung ein PDF daneben macht.
func isImageDoc(name string) bool {
	ext := strings.ToLower(path.Ext(name))
	return ocrImageExtensions[ext] || convertImageExtensions[ext]
}

// isTextDoc: Dokumente, die ihren Text selbst mitbringen und keine Texterkennung brauchen.
func isTextDoc(name string) bool {
	return docTextExtensions[strings.ToLower(path.Ext(name))]
}

// maxDocsPerRun: so viele wartende Dokumente bearbeitet ein Eingangslauf höchstens.
const maxDocsPerRun = 100

// ocrTimeout begrenzt die Texterkennung einer Datei.
var ocrTimeout = 10 * time.Minute

// initDocs richtet die Werkzeuge der Sicht Dokumente ein. ocrmypdf ist optional; ohne gilt die
// Texterkennung als übersprungen, und der Text kommt aus der Textebene (pdftotext).
func (m *Module) initDocs() {
	m.docsKick = make(chan struct{}, 1)
	if p, err := exec.LookPath("ocrmypdf"); err == nil && toolsSupported() {
		m.ocrPath = p
	}
	m.runOCR = m.execOCR
	m.docText = m.index.extract
}

// kickDocs stößt den Eingangslauf an, ohne zu warten.
func (m *Module) kickDocs() {
	select {
	case m.docsKick <- struct{}{}:
	default:
	}
}

// noteInboxOrigin merkt sich, welches Konto eine Datei in einen Eingang gebracht hat; der
// Eingangslauf macht es zum Besitzer des Dokuments (documents.owner_id). Nur wenn der Ordner
// der Datei ein Eingang ist. fileDate ist das eigene Datum der Datei (dayOf), wenn es bekannt ist:
// auf der Platte steht nach dem Hochladen nur dessen Zeitpunkt.
func (m *Module) noteInboxOrigin(ctx context.Context, areaID int64, p string, userID int64, fileDate string) {
	if userID == 0 {
		return
	}
	if _, err := m.inboxContaining(ctx, areaID, parentOf(p)); err != nil {
		return
	}
	if _, err := m.db.ExecContext(ctx, `INSERT INTO doc_origins(area_id, path, sender, created_at, owner_id, file_date) VALUES(?, ?, '', ?, ?, ?)
		ON CONFLICT(area_id, path) DO UPDATE SET owner_id = excluded.owner_id, file_date = excluded.file_date`,
		areaID, p, m.now().Unix(), userID, fileDate); err != nil {
		m.log.Warn("doc origin", "error", err)
	}
}

// kickIfInbox stößt den Eingangslauf an, wenn dir ein Eingang ist oder in einem liegt.
func (m *Module) kickIfInbox(ctx context.Context, areaID int64, dir string) {
	if _, err := m.inboxContaining(ctx, areaID, dir); err == nil {
		m.kickDocs()
	}
}

// inboxContaining liefert den Eingang, in dem der Ordner dir liegt (dir selbst oder ein
// Unterordner davon); bei verschachtelten Eingängen den innersten.
func (m *Module) inboxContaining(ctx context.Context, areaID int64, dir string) (Inbox, error) {
	return scanInbox(m.db.QueryRowContext(ctx, inboxSelect+` WHERE i.area_id = ?
		AND (i.path = '' OR i.path = ? OR substr(?, 1, length(i.path) + 1) = i.path || '/')
		ORDER BY length(i.path) DESC LIMIT 1`, areaID, dir, dir))
}

// runIntake ist der Eingangslauf: neue Dateien in Eingängen werden Dokumente, wartende
// Dokumente durchlaufen Texterkennung, Datumserkennung und Regeln, und wer den Eingang sieht,
// bekommt einen Hinweis. Läufe kommen nie gleichzeitig; damit läuft auch höchstens eine
// Texterkennung zur Zeit.
func (m *Module) runIntake(ctx context.Context) (int, error) {
	m.docsMu.Lock()
	defer m.docsMu.Unlock()

	inboxes, err := m.allInboxes(ctx)
	if err != nil {
		return 0, err
	}
	// Persönliche Eingänge von Konten ohne Dokumente (Bereiche je Konto) ruhen: neue Dateien
	// darin werden erst nach dem Einschalten zu Dokumenten. Gemeinsame Eingänge laufen weiter.
	noDocs, err := auth.UsersWithSectionOff(ctx, m.db, auth.SectionDocs)
	if err != nil {
		return 0, err
	}
	var errs []error
	for _, in := range inboxes {
		if in.ownerID != 0 && noDocs[in.ownerID] {
			continue
		}
		if err := m.collectInbox(ctx, in); err != nil {
			errs = append(errs, fmt.Errorf("inbox %d: %w", in.ID, err))
		}
	}

	rows, err := m.db.QueryContext(ctx, "SELECT "+docColumns+` FROM documents d
		WHERE d.trash_id IS NULL AND d.ocr_state IN ('pending', 'queued') AND (d.status = 'inbox' OR d.status = 'filed')
		ORDER BY d.id`)
	if err != nil {
		return 0, err
	}
	var pending []docRow
	for rows.Next() {
		d, err := scanDoc(rows)
		if err != nil {
			rows.Close()
			return 0, err
		}
		pending = append(pending, d)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}

	perInbox := map[int64]int{}
	done, failed := 0, 0
	for _, d := range pending {
		// Zurückgestellte (errDocLater) zählen nicht, sonst hielten hundert davon alle anderen auf.
		if ctx.Err() != nil || done+failed >= maxDocsPerRun {
			break
		}
		if err := m.processDoc(ctx, d); err != nil {
			if !errors.Is(err, errDocLater) {
				failed++
				errs = append(errs, fmt.Errorf("document %d: %w", d.ID, err))
			}
			continue
		}
		done++
		if cur, err := m.docByID(ctx, d.ID); err == nil && cur.InboxID != 0 && cur.Status == "inbox" {
			perInbox[cur.InboxID]++
		}
	}
	// Prüfsummen älterer Dokumente nach und nach nachtragen (für die Erkennung von Dubletten).
	m.backfillChecksums(ctx, 50)
	// Dokumente, deren Datei außerhalb gelöscht wurde, höchstens alle 15 Minuten abräumen.
	if m.now().Sub(m.orphanCheck) >= 15*time.Minute {
		m.orphanCheck = m.now()
		if err := m.dropMissingDocs(ctx); err != nil {
			errs = append(errs, fmt.Errorf("missing documents: %w", err))
		}
	}
	for id, n := range perInbox {
		in, err := m.inboxByID(ctx, id)
		if err != nil {
			continue
		}
		m.notifyInbox(ctx, in, notify.KindInbox, in.Name, itoa(n))
	}
	return done, errors.Join(errs...)
}

// collectInbox erfasst neue Dateien im Ordner eines Eingangs und in seinen Unterordnern
// (Patrick, 2026-12-10: etwa schon nach Korrespondent und Jahr sortierte Dokumente) als
// Dokumente.
func (m *Module) collectInbox(ctx context.Context, in Inbox) error {
	a, err := m.areas.Get(ctx, in.AreaID)
	if err != nil {
		return err
	}
	root, err := m.areas.Open(a)
	if err != nil {
		return err
	}
	defer root.Close()
	if err := checkNoSymlink(root, in.Path); err != nil {
		return err
	}
	// Verschachtelte Eingänge gehören sich selbst: ihr Ordner wird hier übersprungen.
	nested := map[string]bool{}
	if rows, err := m.db.QueryContext(ctx, "SELECT path FROM inboxes WHERE area_id = ? AND id <> ?", in.AreaID, in.ID); err == nil {
		for rows.Next() {
			var p string
			if rows.Scan(&p) == nil {
				nested[p] = true
			}
		}
		rows.Close()
	}
	files, emls, err := inboxFiles(root, in.Path, nested)
	if err != nil {
		return err
	}
	// .eml-Dateien werden erst zu PDF und Anhängen; die kommen dann gleich mit.
	if len(emls) > 0 && m.convertInboxEMLs(ctx, root, a, in, emls) > 0 {
		if files, _, err = inboxFiles(root, in.Path, nested); err != nil {
			return err
		}
	}
	for _, f := range files {
		p, name := f, lastSegment(f)
		// Besitzer (wer das Dokument hereingebracht hat): beim persönlichen Eingang dessen
		// Besitzer, sonst das Konto, das die Datei gebracht hat (doc_origins), soweit bekannt.
		res, err := m.db.ExecContext(ctx, `INSERT INTO documents(area_id, path, status, inbox_id, ocr_state, added_at, sender,
				original_name, owner_id, file_date)
			SELECT ?, ?, 'inbox', ?, 'pending', ?,
				ifnull((SELECT sender FROM doc_origins WHERE area_id = ? AND path = ?), ''), ?,
				ifnull(?, (SELECT owner_id FROM doc_origins WHERE area_id = ? AND path = ?)),
				ifnull((SELECT file_date FROM doc_origins WHERE area_id = ? AND path = ?), '')
			WHERE NOT EXISTS (SELECT 1 FROM documents WHERE trash_id IS NULL AND area_id = ? AND path = ?)`,
			a.ID, p, in.ID, m.now().Unix(), a.ID, p, name, nullID(in.ownerID), a.ID, p, a.ID, p, a.ID, p)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			if id, err := res.LastInsertId(); err == nil {
				// Datum der Datei: vom Hochladen bzw. aus der Mail gemerkt, sonst ihre Änderungszeit.
				if _, err := m.db.ExecContext(ctx, "UPDATE documents SET file_date = ? WHERE id = ? AND file_date = ''",
					m.fileDateOf(root, p, m.now()), id); err != nil {
					return err
				}
				m.presetFromPath(ctx, id, in.Path, p, in.ownerID)
			}
		}
		// Liegt hier schon ein Dokument (Patrick, 2026-12-10): was in einem Eingangsordner (auch in
		// einem Unterordner) liegt, ist im Eingang, und zwar in diesem. Sonst verschwand ein abgelegtes Dokument, das
		// jemand von Hand zurück in den Eingang schob, aus allen Eingängen (Zustand "abgelegt"),
		// und ein aus einem anderen Eingang herübergeschobenes blieb beim alten. Der Ort gilt
		// danach nicht mehr als von einer Vorlage bestimmt.
		if _, err := m.db.ExecContext(ctx, `UPDATE documents SET status = 'inbox', inbox_id = ?, path_managed = 0
			WHERE trash_id IS NULL AND area_id = ? AND path = ? AND (status <> 'inbox' OR inbox_id IS NULL OR inbox_id <> ?)`,
			in.ID, a.ID, p, in.ID); err != nil {
			return err
		}
	}
	// Einträge im Eingang, deren Datei nicht mehr da ist (außerhalb gelöscht oder verschoben),
	// fallen weg, statt als Karte ohne Datei stehenzubleiben (Issue 15). Nur wenn die Platte
	// sicher sagt, dass es die Datei nicht gibt.
	if err := m.dropOrphanInboxDocs(ctx, root, in); err != nil {
		return err
	}
	if err := m.backfillFileDates(ctx, root, in); err != nil {
		return err
	}
	// Gemerkte Absender sind übernommen; was nach einer Woche nicht Dokument wurde (Anhänge, die
	// keine Dokumente sind), fällt weg.
	if _, err := m.db.ExecContext(ctx, `DELETE FROM doc_origins WHERE (area_id = ? AND path IN
		(SELECT path FROM documents WHERE trash_id IS NULL AND area_id = ?)) OR created_at < ?`,
		a.ID, a.ID, m.now().Add(-7*24*time.Hour).Unix()); err != nil {
		return err
	}
	return nil
}

// errDocLater: das Dokument bleibt wartend für einen späteren Lauf (zählt weder als
// verarbeitet noch als Fehler).
var errDocLater = errors.New("document later")

// processDoc bringt ein wartendes Dokument durch Texterkennung, Datumserkennung und Regeln.
// Abgelegte Dokumente (erneuter Versuch einer gescheiterten Texterkennung) bekommen nur die
// Texterkennung; ihr Vorschlag und ihre Angaben bleiben unberührt. Der Lauf hält die Datei nicht
// fest: jemand kann das Dokument währenddessen ablegen, umbenennen, ändern oder löschen. Deshalb
// gilt vor jedem Schreiben der Stand der Datenbank, nie der zu Beginn gelesene.
func (m *Module) processDoc(ctx context.Context, d docRow) error {
	// Die Liste des Laufs kann Minuten alt sein.
	d, err := m.waitingDoc(ctx, d.ID, "")
	if err != nil {
		return err
	}
	a, err := m.areas.Get(ctx, d.AreaID)
	if err != nil {
		return err
	}
	root, err := m.areas.Open(a)
	if err != nil {
		return err
	}
	defer root.Close()

	var ownerID int64
	if d.InboxID != 0 {
		if in, err := m.inboxByID(ctx, d.InboxID); err == nil {
			ownerID = in.ownerID
		}
	}
	inInbox := d.Status == "inbox"
	// Fehlt die Datei (außerhalb gelöscht oder verschoben), gibt es nichts zu erkennen (Patrick,
	// 2026-12-10: sonst hagelte es "Texterkennung fehlgeschlagen" für Reste). Im Eingang fällt der
	// Eintrag weg wie bei dropOrphanInboxDocs, auch wenn sein Eingang nicht mehr besteht; ein
	// abgelegtes Dokument bleibt (seine Angaben gehen nicht verloren) und wartet nicht mehr.
	if _, err := root.Lstat(d.Path); errors.Is(err, fs.ErrNotExist) {
		// Fehlt vielleicht nur eine Freigabe: nichts löschen, das Dokument bleibt für später.
		if held, err := m.missingHeld(ctx, root, a.ID); err != nil {
			return err
		} else if held {
			return errDocLater
		}
		if inInbox {
			_, err := m.dropDocWithoutFile(ctx, root, d.ID, a.ID, d.Path)
			return err
		}
		_, err := m.db.ExecContext(ctx, "UPDATE documents SET ocr_state = 'skipped', ocr_error = '', ocr_error_detail = '' WHERE id = ? AND area_id = ? AND path = ?",
			d.ID, a.ID, d.Path)
		return err
	}
	// Dubletten: Prüfsumme der Datei, wie sie gekommen ist (vor der Texterkennung).
	if inInbox {
		m.markDuplicate(ctx, root, &d, ownerID)
	}

	p := d.Path
	state := "skipped"
	var ocrCode, ocrDetail string
	// Bilder im Eingang warten mit cfg.docs.ocrImages imagesManual (Issue 10): sie bleiben Bild
	// (zuschneiden, drehen), der Vorschlag kommt aus Name und Ordnern. "queued" heißt, jemand
	// hat die Erkennung angestoßen oder das Dokument abgelegt.
	hold := inInbox && d.OCR == "pending" && isImageDoc(d.Path) && m.ocrImagesManual(ctx)
	if m.ocrPath != "" && m.ocrEnabled(ctx) && !isTextDoc(d.Path) && hold {
		state = "waiting"
	} else if m.ocrPath != "" && m.ocrEnabled(ctx) && !isTextDoc(d.Path) {
		err := m.ocrDoc(ctx, root, a, d)
		if err != nil && ctx.Err() != nil {
			// Beim Beenden abgebrochen: das Dokument bleibt wartend und kommt beim nächsten Lauf
			// dran, statt als gescheitert zu gelten.
			return ctx.Err()
		}
		if errors.Is(err, errDocLater) {
			return err
		}
		if err != nil {
			state = "failed"
			ocrCode, ocrDetail = classifyOCRError(err, false)
			// Ins Log nur Nummern und Schlüssel, nie der Pfad (er trägt private Dateinamen).
			m.log.Warn("ocr", "area", a.ID, "document", d.ID, "reason", ocrCode, "detail", ocrDetail)
			if d.InboxID != 0 && inInbox {
				if in, ierr := m.inboxByID(ctx, d.InboxID); ierr == nil {
					m.notifyInbox(ctx, in, notify.KindOCRFailed, lastSegment(p), ocrNotifyText(ocrCode, ocrDetail))
				}
			}
		} else {
			state = "done"
		}
	}

	// Ab hier zählt, wo das Dokument jetzt liegt und ob es noch im Eingang ist.
	if d, err = m.waitingDoc(ctx, d.ID, d.OCR); err != nil {
		return err
	}
	if d.AreaID != a.ID {
		if a, err = m.areas.Get(ctx, d.AreaID); err != nil {
			return err
		}
	}
	p = d.Path
	inInbox = d.Status == "inbox"
	if !inInbox {
		if state == "waiting" {
			return errDocLater
		}
		if _, err := m.db.ExecContext(ctx, `UPDATE documents SET ocr_state = ?, ocr_error = ?, ocr_error_detail = ?
			WHERE id = ? AND trash_id IS NULL`, state, ocrCode, ocrDetail, d.ID); err != nil {
			return err
		}
		m.reindex(a, p)
		return nil
	}

	text, _ := m.docText(ctx, a, p)
	// Liegt das Dokument in einem Unterordner des Eingangs, sagen die Ordner etwas: der erste,
	// der keine Jahreszahl ist, nennt den Korrespondenten, eine Jahreszahl das Jahr.
	var hintCorr string
	var year int
	if inboxPath, ok := m.inboxPathOf(ctx, d.InboxID); ok {
		hintCorr, year = folderHints(inboxPath, p, m.now())
	}
	date := pickDocDate(text, baseTitle(lastSegment(p)), year, m.now(), m.dateOptions(ctx, ownerID))
	fromFile := false
	if date == "" {
		date = knownFileDate(d.FileDate)
		fromFile = date != ""
	}
	rules, err := m.rulesFor(ctx, ownerID)
	if err != nil {
		return err
	}
	sug := suggest(rules, text, lastSegment(p), d.Sender, date, time.Unix(d.AddedAt, 0), a.ID,
		func(id int64) string { return m.correspondentName(ctx, id) })
	// Regeln gehen jeder automatischen Zuordnung vor (Patrick, 2026-12-10). Ohne Korrespondenten
	// aus einer Regel gilt der Ordner, danach der Absender.
	if sug.CorrespondentID == 0 && hintCorr != "" {
		if id, err := m.ensureCorrespondent(ctx, hintCorr); err == nil {
			sug.CorrespondentID = id
		} else {
			m.log.Warn("inbox correspondent", "document", d.ID, "error", err)
		}
	}
	// Sonst der Korrespondent, zu dessen Absenderadressen der Absender einer abgeholten Mail
	// passt.
	if sug.CorrespondentID == 0 && d.Sender != "" {
		sug.CorrespondentID = m.correspondentForSender(ctx, d.Sender)
	}
	// Nennt keine Regel einen Zielordner, gilt die Vorlage aus den Einstellungen, im Bereich des
	// Eingangs.
	if sug.TargetPath == "" {
		applyDefaultTarget(&sug, m.defaultTargetTemplate(ctx), date, time.Unix(d.AddedAt, 0), lastSegment(p), a.ID,
			func(id int64) string { return m.correspondentName(ctx, id) })
	}

	// Leere Angaben füllt der Vorschlag gleich am Dokument (Patrick, 2026-12-10), damit Titel,
	// Korrespondent, Datum und Typ überall stehen (Detailleiste, Tabelle), nicht nur auf der
	// Eingangskarte. Angaben, die noch dem bisherigen Vorschlag entsprechen, folgen dem neuen
	// (erneut verarbeiten); was jemand von Hand geändert hat, bleibt. Die Ausdrücke rechts lesen
	// die alten Werte der Zeile.
	// Nur solange es noch dort im Eingang liegt, wo der Text gelesen wurde; sonst später.
	res, err := m.db.ExecContext(ctx, `UPDATE documents SET
		title = CASE WHEN title = '' OR title = sug_title THEN ? ELSE title END,
		correspondent_id = CASE WHEN ifnull(correspondent_id, 0) = 0 OR correspondent_id = sug_correspondent_id
			THEN (SELECT id FROM correspondents WHERE id = ?) ELSE correspondent_id END,
		doc_date = CASE WHEN doc_date = '' OR doc_date = sug_date THEN ? ELSE doc_date END,
		doc_type_id = CASE WHEN ifnull(doc_type_id, 0) = 0 OR doc_type_id = sug_doc_type_id
			THEN (SELECT id FROM doc_types WHERE id = ?) ELSE doc_type_id END,
		ocr_state = ?, ocr_error = ?, ocr_error_detail = ?, sug_title = ?, sug_correspondent_id = ?,
		sug_tag_ids = ?, sug_date = ?, sug_target_area_id = ?, sug_target_path = ?, sug_rule_ids = ?, sug_storage_path_id = ?,
		sug_doc_type_id = ?, sug_date_file = ?
		WHERE id = ? AND trash_id IS NULL AND status = 'inbox' AND area_id = ? AND path = ? AND ocr_state = ?`,
		sug.Title, sug.CorrespondentID, sug.Date, sug.DocTypeID,
		state, ocrCode, ocrDetail, sug.Title, sug.CorrespondentID, joinIDs(sug.TagIDs), sug.Date, sug.TargetAreaID, sug.TargetPath,
		joinIDs(sug.RuleIDs), sug.StoragePathID, nullID(sug.DocTypeID), fromFile, d.ID, a.ID, p, d.OCR)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errDocLater
	}
	m.reindex(a, p)
	return nil
}

// waitingDoc liest ein wartendes Dokument neu; errDocLater, wenn es inzwischen gelöscht ist oder
// nicht mehr so wartet (ocr: der erwartete Zustand, leer für jeden wartenden).
func (m *Module) waitingDoc(ctx context.Context, id int64, ocr string) (docRow, error) {
	d, err := m.docByID(ctx, id)
	if errors.Is(err, errNotADocument) || err == nil && d.OCR != ocr && (ocr != "" || d.OCR != "pending" && d.OCR != "queued") {
		return docRow{}, errDocLater
	}
	return d, err
}

// ocrSource sagt, wo die Datei eines Dokuments jetzt liegt, wenn das Ergebnis der Texterkennung
// noch zu ihr gehört: im selben Bereich und seit sig (fileSig) unverändert. Sonst errDocLater, ein
// späterer Lauf erkennt sie neu. Zum Schreiben daneben placeMu halten.
func (m *Module) ocrSource(ctx context.Context, root *os.Root, a Area, id int64, sig string) (string, error) {
	d, err := m.waitingDoc(ctx, id, "")
	if err != nil {
		return "", err
	}
	if d.AreaID != a.ID {
		return "", errDocLater
	}
	if st, err := root.Lstat(d.Path); err != nil || fileSig(st) != sig {
		return "", errDocLater
	}
	return d.Path, checkNoSymlink(root, d.Path)
}

// ocrDoc macht ein Dokument per ocrmypdf durchsuchbar. Eine PDF bleibt in der Vorgabe
// unverändert, ihr erkannter Text kommt nur in die Datenbank (cfg.docs.ocrPdfMode); mit pdfLayer
// wird sie an ihrem Platz ersetzt; aus einem Bild entsteht ein neues PDF mit freiem Namen daneben,
// das Bild geht in den Papierkorb. Hat sich die Datei währenddessen geändert, bleibt alles, wie
// es ist (errDocLater).
func (m *Module) ocrDoc(ctx context.Context, root *os.Root, a Area, d docRow) error {
	st, err := root.Lstat(d.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return errDocLater // gerade verschoben oder gelöscht
	}
	if err != nil {
		return err
	}
	sig := fileSig(st)
	err = m.ocrDocRun(ctx, root, a, d, sig)
	if err == nil || ctx.Err() != nil || errors.Is(err, errDocLater) {
		return err
	}
	// Auch ein Fehlschlag gilt nur für die Datei, wie sie jetzt noch ist.
	p, serr := m.ocrSource(ctx, root, a, d.ID, sig)
	if errors.Is(serr, errDocLater) {
		return serr
	}
	if serr == nil && !isImageDoc(p) && m.hasTextLayer(ctx, root, p) {
		// Die Texterkennung scheiterte (verschlüsselt, kaputte Struktur), die PDF hat aber schon
		// eine Textebene: die reicht für Suche, Datum und Regeln, die Datei bleibt, wie sie ist.
		code, _ := classifyOCRError(err, false)
		m.log.Info("ocr fallback to text layer", "area", a.ID, "document", d.ID, "reason", code)
		return nil
	}
	return err
}

// hasTextLayer sagt, ob die PDF p schon Text trägt (pdftotext).
func (m *Module) hasTextLayer(ctx context.Context, root *os.Root, p string) bool {
	f, err := openForTool(root, p)
	if err != nil {
		return false
	}
	defer f.Close()
	if m.layerText != nil {
		return strings.TrimSpace(m.layerText(ctx, f)) != ""
	}
	return strings.TrimSpace(m.index.pdfText(ctx, f)) != ""
}

func (m *Module) ocrDocRun(ctx context.Context, root *os.Root, a Area, d docRow, sig string) error {
	if !isImageDoc(d.Path) && m.ocrKeepPDF(ctx) {
		return m.ocrKeep(ctx, root, a, d, sig, false)
	}
	// PNG mit Transparenz nimmt ocrmypdf (img2pdf) nicht: wie WebP und Co. erst auf weißen
	// Grund setzen.
	conv := needsConversion(d.Path) || pngHasAlpha(root, d.Path)
	tmpDir := internalDir + "/tmp"
	if err := root.MkdirAll(tmpDir, 0o750); err != nil {
		// Darf der Server im Bereich nicht schreiben (etwa eine Freigabe des NAS mit anderen
		// Rechten), entsteht aus einem Bild keine PDF daneben; dann wenigstens den Text erkennen
		// und das Bild lassen, wie es ist.
		if _, code, ok := fsErrorCode(err); ok && code == "fs_denied" && !conv {
			return m.ocrKeep(ctx, root, a, d, sig, true)
		}
		return err
	}
	var in *os.File
	var err error
	if conv {
		// HEIC, WebP und Co. nimmt ocrmypdf nicht: erst in JPEG oder PNG umwandeln, die
		// Zwischendatei liegt in .ferrumnix/tmp und geht danach weg.
		conv, cerr := m.convertForOCR(ctx, root, d.Path)
		if cerr != nil {
			return cerr
		}
		defer root.Remove(conv)
		in, err = root.Open(conv)
	} else {
		in, err = openForTool(root, d.Path)
	}
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := tmpDir + "/" + randomName()
	out, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o640)
	if err != nil {
		return err
	}
	octx, cancel := context.WithTimeout(ctx, ocrTimeout)
	defer cancel()
	if isImageDoc(d.Path) {
		err = m.runOCR(octx, in, out, ocrOpts{Image: true})
		// Kann ocrmypdf (img2pdf) das Bild nicht lesen (UnsupportedImageFormatError, etwa CMYK
		// oder eine HEIC mit der Endung .jpg), noch einmal über die eigene Umwandlung in JPEG
		// bzw. PNG (2026-12-11, Dokument im NAS-Log).
		var f *ocrFailure
		if err != nil && !conv && octx.Err() == nil && errors.As(err, &f) && f.Exit == 2 {
			err = m.ocrImageConverted(octx, root, d.Path, out)
		}
	} else {
		err = m.runOCRRepair(octx, in, out, ocrOpts{})
	}
	if err != nil && errors.Is(octx.Err(), context.DeadlineExceeded) && ctx.Err() == nil {
		// Die Frist der Texterkennung ist abgelaufen (nicht das Beenden des Programms).
		err = fmt.Errorf("%w: %w", context.DeadlineExceeded, err)
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = checkPDF(root, tmp)
	}
	if err != nil {
		root.Remove(tmp)
		return err
	}

	return m.placeOCR(ctx, root, a, d, tmp, sig)
}

// placeOCR setzt das Ergebnis tmp an die Stelle der PDF bzw. neben das Bild, und zwar dort, wo die
// Datei jetzt liegt. tmp ist danach weg.
func (m *Module) placeOCR(ctx context.Context, root *os.Root, a Area, d docRow, tmp, sig string) error {
	defer root.Remove(tmp)
	src, err := func() (string, error) {
		m.placeMu.Lock()
		defer m.placeMu.Unlock()
		src, err := m.ocrSource(ctx, root, a, d.ID, sig)
		if err != nil {
			return "", err
		}
		if !isImageDoc(src) {
			if err := root.Rename(tmp, src); err != nil {
				m.logRenameFailure(root, d, tmp, src)
				return "", err
			}
			return src, nil
		}
		parent := parentOf(src)
		name := uniqueName(baseTitle(lastSegment(src))+".pdf", func(n string) bool { return exists(root, join(parent, n)) })
		dst := join(parent, name)
		if err := putBack(root, tmp, dst); err != nil {
			m.logRenameFailure(root, d, tmp, dst)
			return "", err
		}
		// Das Dokument zeigt ab jetzt auf das PDF; erst danach geht das Bild in den Papierkorb,
		// sonst nähme es den Dokumenteintrag mit.
		if _, err := m.db.ExecContext(ctx, "UPDATE documents SET path = ? WHERE id = ?", dst, d.ID); err != nil {
			root.Remove(dst)
			return "", err
		}
		return src, nil
	}()
	if err != nil || !isImageDoc(src) {
		return err
	}
	if err := m.moveToTrash(ctx, root, a, src, 0); err != nil {
		m.log.Warn("ocr: image to trash", "error", err)
	}
	return nil
}

// ocrImageConverted wandelt ein Bild über convertForOCR um und erkennt es noch einmal; out wird
// vorher geleert.
func (m *Module) ocrImageConverted(ctx context.Context, root *os.Root, p string, out *os.File) error {
	conv, err := m.convertForOCR(ctx, root, p)
	if err != nil {
		return err
	}
	defer root.Remove(conv)
	in, err := root.Open(conv)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := out.Truncate(0); err != nil {
		return err
	}
	if _, err := out.Seek(0, io.SeekStart); err != nil {
		return err
	}
	return m.runOCR(ctx, in, out, ocrOpts{Image: true})
}

// ocrOpts steuert einen Aufruf der Texterkennung.
type ocrOpts struct {
	// Image: die Eingabe ist ein Bild (JPEG, PNG, TIFF).
	Image bool
	// Discard: nur der Text wird gebraucht, das Ergebnis verworfen (pdfKeep). Dann darf
	// ocrmypdf auch signierte PDF bearbeiten.
	Discard bool
}

// runOCRRepair ruft die Texterkennung für eine PDF auf. Scheitert sie an der Datei selbst
// (kaputte Struktur, Verschlüsselung nur mit Besitzerkennwort), schreibt qpdf eine reparierte,
// entschlüsselte Kopie in den Zwischenspeicher und die Texterkennung läuft damit noch einmal.
// Das Original bleibt unberührt.
func (m *Module) runOCRRepair(ctx context.Context, in, out *os.File, o ocrOpts) error {
	err := m.runOCR(ctx, in, out, o)
	var f *ocrFailure
	if err == nil || m.qpdfPath == "" || ctx.Err() != nil || !errors.As(err, &f) {
		return err
	}
	dir := filepath.Join(m.dataDir(), "cache", "ocr")
	if mkErr := os.MkdirAll(dir, 0o700); mkErr != nil {
		return err
	}
	fixed, cErr := os.CreateTemp(dir, "repair-*.pdf")
	if cErr != nil {
		return err
	}
	defer os.Remove(fixed.Name())
	defer fixed.Close()
	if _, sErr := in.Seek(0, io.SeekStart); sErr != nil {
		return err
	}
	if qErr := m.execQPDF(ctx, []string{"--decrypt", fdPath(0), "-"}, []*os.File{in}, fixed); qErr != nil {
		return err
	}
	if _, sErr := fixed.Seek(0, io.SeekStart); sErr != nil {
		return err
	}
	if tErr := out.Truncate(0); tErr != nil {
		return err
	}
	if _, sErr := out.Seek(0, io.SeekStart); sErr != nil {
		return err
	}
	if rErr := m.runOCR(ctx, fixed, out, o); rErr != nil {
		return rErr
	}
	return nil
}

// pngHasAlpha sagt, ob p eine PNG mit Transparenz ist (Farbtyp mit Alpha oder tRNS vor den
// Bilddaten).
func pngHasAlpha(root *os.Root, p string) bool {
	if strings.ToLower(path.Ext(p)) != ".png" {
		return false
	}
	f, err := openForTool(root, p)
	if err != nil {
		return false
	}
	defer f.Close()
	head := make([]byte, 33)
	if _, err := io.ReadFull(f, head); err != nil || string(head[1:4]) != "PNG" {
		return false
	}
	if ct := head[25]; ct == 4 || ct == 6 {
		return true
	}
	// Weitere Abschnitte bis zu den Bilddaten nach tRNS absuchen.
	hdr := make([]byte, 8)
	for i := 0; i < 64; i++ {
		if _, err := io.ReadFull(f, hdr); err != nil {
			return false
		}
		n := int64(binary.BigEndian.Uint32(hdr[:4]))
		switch string(hdr[4:8]) {
		case "tRNS":
			return true
		case "IDAT", "IEND":
			return false
		}
		if _, err := f.Seek(n+4, io.SeekCurrent); err != nil {
			return false
		}
	}
	return false
}

// logRenameFailure hält fest, welche Seite beim Umbenennen des Ergebnisses fehlte (2026-12-10:
// "renameat: no such file or directory" auf dem NAS ohne erkennbaren Grund). Nur Ja/Nein, nie
// Pfade.
func (m *Module) logRenameFailure(root *os.Root, d docRow, tmp, dst string) {
	has := func(p string) bool {
		if p == "" {
			p = "."
		}
		_, err := root.Lstat(p)
		return err == nil
	}
	m.log.Warn("ocr rename", "document", d.ID, "image", isImageDoc(d.Path),
		"tmp", has(tmp), "tmpDir", has(parentOf(tmp)), "source", has(d.Path),
		"targetDir", has(parentOf(dst)), "target", has(dst))
}

// checkPDF prüft, ob das Ergebnis der Texterkennung ein PDF ist.
func checkPDF(root *os.Root, p string) error {
	f, err := root.Open(p)
	if err != nil {
		return err
	}
	defer f.Close()
	head := make([]byte, 5)
	if _, err := io.ReadFull(f, head); err != nil || !bytes.Equal(head, []byte("%PDF-")) {
		return errOCRNotPDF
	}
	return nil
}

// execOCR ruft ocrmypdf auf: Eingabe auf stdin (die schon geöffnete Datei, nie ein Pfad),
// Ausgabe auf stdout. Nicht als Dateideskriptor 3: ocrmypdf legt für die Eingabe nur einen
// Symlink auf /proc/self/fd/3 an, und Ghostscript als eigener Prozess findet ihn dann nicht
// (Fehler /undefinedfilename bei Seiten ohne Text). --skip-text lässt Seiten mit Textebene
// unangetastet; --output-type pdf erspart Ghostscript für PDF/A.
func (m *Module) execOCR(ctx context.Context, in, out *os.File, o ocrOpts) error {
	args := []string{"--skip-text", "-l", m.ocrLanguages(ctx), "--output-type", "pdf", "--quiet"}
	if o.Image {
		args = append(args, "--image-dpi", "300")
	}
	if o.Discard {
		args = append(args, "--invalidate-digital-signatures")
	}
	args = append(args, "-", "-")
	cmd := exec.CommandContext(ctx, m.ocrPath, args...)
	cmd.Stdin = in
	cmd.Stdout = out
	var stderr limitedBuffer
	stderr.max = 4096
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			// ExitCode ist -1, wenn ein Signal den Prozess beendet hat.
			return &ocrFailure{Exit: ee.ExitCode(), Line: ocrErrorLine(stderr.String())}
		}
		return fmt.Errorf("ocrmypdf: %w", err)
	}
	return nil
}

// ocrErrorLine sucht in der Ausgabe von ocrmypdf die eigentliche Fehlerzeile. Die letzte Zeile
// ist oft nur ein Hinweis (bei fehlender Sprache etwa der Satz über chi_sim und chi_tra), die
// Ursache steht davor ("does not have language data for", "ERROR", "error").
func ocrErrorLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	for _, l := range lines {
		low := strings.ToLower(l)
		if strings.Contains(low, "language data") || strings.Contains(low, "error") {
			return strings.TrimSpace(l)
		}
	}
	return lastLine(s)
}

func lastLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		s = s[i+1:]
	}
	return s
}

// shortError kürzt eine Fehlermeldung für einen Hinweis.
func shortError(err error) string {
	s := err.Error()
	if len([]rune(s)) > 200 {
		s = string([]rune(s)[:200])
	}
	return s
}

// notifyInbox schickt einen Hinweis an alle Konten, die den Eingang lesen dürfen.
func (m *Module) notifyInbox(ctx context.Context, in Inbox, kind, title, body string) {
	if m.notifier == nil {
		return
	}
	a, err := m.areas.Get(ctx, in.AreaID)
	if err != nil {
		return
	}
	users, err := m.allUsers(ctx)
	if err != nil {
		m.log.Warn("notify: users", "error", err)
		return
	}
	link := "/m/files/docs?inbox=" + itoa(int(in.ID))
	for _, u := range users {
		v, err := m.access.ViewerFor(ctx, u)
		if err != nil || v.Level(a, in.Path) < Read {
			continue
		}
		if err := m.notifier.Create(ctx, u.ID, kind, title, body, link); err != nil {
			m.log.Warn("notify", "user", u.ID, "error", err)
		}
	}
}

// allUsers lädt alle Konten mit den Angaben, die für Rechte zählen.
func (m *Module) allUsers(ctx context.Context) ([]auth.User, error) {
	rows, err := m.db.QueryContext(ctx, "SELECT id, username, is_admin FROM users")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []auth.User
	for rows.Next() {
		var u auth.User
		if err := rows.Scan(&u.ID, &u.Username, &u.IsAdmin); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// nullID macht aus 0 ein SQL-NULL, etwa für "gelöscht vom System".
func nullID(id int64) sql.NullInt64 {
	return sql.NullInt64{Int64: id, Valid: id != 0}
}

// inboxFiles sammelt die Dateien, die Dokumente werden können, und die .eml-Dateien im Ordner
// dir und seinen Unterordnern. Ordner mit Punkt am Anfang und verschachtelte Eingänge (skip) bleiben außen
// vor, Symlinks und Systemordner ohnehin (listDir).
// maxEMLPerRun begrenzt die .eml je Eingangslauf: ihre Umwandlung dauert, und die übrigen
// Dokumente sollen nicht dahinter warten (der nächste Lauf nimmt die nächsten).
const maxEMLPerRun = 20

func inboxFiles(root *os.Root, dir string, skip map[string]bool) ([]string, []string, error) {
	const maxDepth, maxFiles = 32, 50_000
	var out, emls []string
	var walk func(d string, depth int) error
	walk = func(d string, depth int) error {
		entries, err := listDir(root, d)
		if err != nil {
			return err
		}
		for _, e := range entries {
			p := join(d, e.Name)
			if e.IsDir {
				if depth >= maxDepth || strings.HasPrefix(e.Name, ".") || isInternalName(e.Name) || skip[p] {
					continue
				}
				// Ein Unterordner, der nicht lesbar ist, hält den Rest nicht auf.
				_ = walk(p, depth+1)
				continue
			}
			if isDocCandidate(e.Name) && len(out) < maxFiles {
				out = append(out, p)
			}
			if isEML(e.Name) && len(emls) < maxEMLPerRun {
				emls = append(emls, p)
			}
		}
		return nil
	}
	err := walk(dir, 0)
	return out, emls, err
}

// inboxPathOf liefert den Ordner eines Eingangs.
func (m *Module) inboxPathOf(ctx context.Context, id int64) (string, bool) {
	if id == 0 {
		return "", false
	}
	in, err := m.inboxByID(ctx, id)
	if err != nil {
		return "", false
	}
	return in.Path, true
}

// folderHints liest aus den Ordnern zwischen Eingang und Datei Korrespondent und Jahr:
// "Stadtwerke/2021/Rechnung.pdf" ergibt "Stadtwerke" und 2021. Jahreszahlen zählen von 1900
// bis zum nächsten Jahr; der erste Ordner, der keine ist, nennt den Korrespondenten.
func folderHints(inboxPath, p string, now time.Time) (corr string, year int) {
	rel := p
	if inboxPath != "" {
		if !strings.HasPrefix(p, inboxPath+"/") {
			return "", 0
		}
		rel = p[len(inboxPath)+1:]
	}
	parts := strings.Split(rel, "/")
	for _, seg := range parts[:len(parts)-1] {
		seg = strings.TrimSpace(seg)
		if y, ok := yearFolder(seg, now); ok {
			if year == 0 {
				year = y
			}
			continue
		}
		if corr == "" && validLabel(seg) {
			corr = seg
		}
	}
	return corr, year
}

func yearFolder(s string, now time.Time) (int, bool) {
	if len(s) != 4 {
		return 0, false
	}
	y, err := strconv.Atoi(s)
	if err != nil || y < 1900 || y > now.Year()+1 {
		return 0, false
	}
	return y, true
}

// pickDocDate bestimmt das Dokumentdatum (Patrick, 2026-12-10): zuerst aus dem Text des
// Dokuments, dann aus dem Dateinamen. Ein Jahresordner sichert ab: dann zählen nur Daten in
// diesem Jahr (ein Geburtsdatum oder ein altes Vertragsdatum im Text fällt so weg), und findet
// sich keins, gilt der 1. Januar des Ordnerjahrs. Liefert auch das nichts, nehmen die Aufrufer das
// eigene Datum der Datei (documents.file_date, Issue 35).
func pickDocDate(text, name string, year int, now time.Time, opt dateOptions) string {
	opt.Year = year
	if d := detectDate(text, now, opt); d != "" {
		return d
	}
	if d := detectDate(name, now, opt); d != "" {
		return d
	}
	if year != 0 {
		return fmt.Sprintf("%04d-01-01", year)
	}
	return ""
}

// dayOf ist der Kalendertag eines Zeitpunkts in der Zeitzone des Servers, wenn er als Datum einer
// Datei taugt (ab 1990 wie detectDate, nicht nach heute), sonst "".
func dayOf(t, now time.Time) string {
	day := t.In(time.Local).Format("2006-01-02")
	if t.Unix() <= 0 || day < "1990-01-01" || day > now.In(time.Local).Format("2006-01-02") {
		return ""
	}
	return day
}

// knownFileDate macht aus documents.file_date ein Datum ("" wenn unbekannt).
func knownFileDate(s string) string {
	if s == "-" {
		return ""
	}
	return s
}

// fileDateOf ist das Datum der Datei p nach ihrer Änderungszeit, "-" ohne brauchbares. notAfter:
// wurde sie später noch geändert (etwa durch die Texterkennung), ist die Zeit nicht mehr ihre eigene.
func (m *Module) fileDateOf(root *os.Root, p string, notAfter time.Time) string {
	st, err := root.Lstat(p)
	if err != nil || st.ModTime().Truncate(time.Second).After(notAfter) {
		return "-"
	}
	if day := dayOf(st.ModTime(), m.now()); day != "" {
		return day
	}
	return "-"
}

// backfillFileDates bestimmt das Datum der Datei für Dokumente, die schon vor Migration 56 in
// diesem Eingang lagen. Ihr Dokumentdatum ändert sich dadurch nicht, erst beim erneuten
// Verarbeiten oder in der Vorlage beim Ablegen.
func (m *Module) backfillFileDates(ctx context.Context, root *os.Root, in Inbox) error {
	rows, err := m.db.QueryContext(ctx, `SELECT id, path, added_at FROM documents
		WHERE trash_id IS NULL AND status = 'inbox' AND inbox_id = ? AND area_id = ? AND file_date = ''`, in.ID, in.AreaID)
	if err != nil {
		return err
	}
	type entry struct {
		id, added int64
		path      string
	}
	var list []entry
	for rows.Next() {
		var e entry
		if err := rows.Scan(&e.id, &e.path, &e.added); err != nil {
			rows.Close()
			return err
		}
		list = append(list, e)
	}
	rows.Close()
	for _, e := range list {
		if _, err := m.db.ExecContext(ctx, "UPDATE documents SET file_date = ? WHERE id = ?",
			m.fileDateOf(root, e.path, time.Unix(e.added, 0)), e.id); err != nil {
			return err
		}
	}
	return nil
}

// ensureCorrespondent liefert den gemeinsamen Korrespondenten dieses Namens (ohne Groß/Klein)
// und legt ihn an, wenn es ihn noch nicht gibt.
func (m *Module) ensureCorrespondent(ctx context.Context, name string) (int64, error) {
	var id int64
	err := m.db.QueryRowContext(ctx, "SELECT id FROM correspondents WHERE name = ? COLLATE NOCASE ORDER BY id LIMIT 1", name).Scan(&id)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	res, err := m.db.ExecContext(ctx, "INSERT INTO correspondents(name, created_at) VALUES(?, ?)", name, m.now().Unix())
	if err != nil {
		// Gleichzeitig angelegt: dann gibt es ihn jetzt.
		if m.db.QueryRowContext(ctx, "SELECT id FROM correspondents WHERE name = ? COLLATE NOCASE ORDER BY id LIMIT 1", name).Scan(&id) == nil {
			return id, nil
		}
		return 0, err
	}
	return res.LastInsertId()
}

// dropOrphanInboxDocs entfernt Dokumente dieses Eingangs, deren Datei fehlt.
func (m *Module) dropOrphanInboxDocs(ctx context.Context, root *os.Root, in Inbox) error {
	missing, _, err := m.docsWithoutFile(ctx, root, `area_id = ? AND status = 'inbox' AND inbox_id = ?`, in.AreaID, in.ID)
	if err != nil || len(missing) == 0 {
		return err
	}
	if held, err := m.missingHeld(ctx, root, in.AreaID); err != nil || held {
		return err
	}
	for _, it := range missing {
		if _, err := m.dropDocWithoutFile(ctx, root, it.id, in.AreaID, it.path); err != nil {
			return err
		}
	}
	return nil
}

type docPlace struct {
	id   int64
	path string
}

// docsWithoutFile liefert die Dokumente eines Bereichs, deren Datei sicher fehlt, und wie viele
// geprüft wurden. where nennt den Bereich.
func (m *Module) docsWithoutFile(ctx context.Context, root *os.Root, where string, args ...any) (missing []docPlace, total int, err error) {
	rows, err := m.db.QueryContext(ctx, "SELECT id, path FROM documents WHERE trash_id IS NULL AND "+where, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var all []docPlace
	for rows.Next() {
		var it docPlace
		if err := rows.Scan(&it.id, &it.path); err != nil {
			return nil, 0, err
		}
		all = append(all, it)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	rows.Close()
	for _, it := range all {
		if err := ctx.Err(); err != nil {
			return nil, 0, err
		}
		if _, err := root.Lstat(it.path); errors.Is(err, fs.ErrNotExist) {
			missing = append(missing, it)
		}
	}
	return missing, len(all), nil
}

// Ab diesen Zahlen gelten fehlende Dateien nicht mehr als gelöscht, sondern als gerade nicht
// erreichbar. Gesucht wird alle 15 Minuten: dass in dieser Zeit die Hälfte der Dokumente eines
// Bereichs verschwindet, ist eher eine nicht eingehängte Freigabe als Aufräumen. Unter fünf wäre das
// auch bei kleinen Ablagen alltäglich und der Verlust klein; hundert auf einmal sind auch in einem
// großen Bereich auffällig (etwa ein Unterordner, der selbst eine Freigabe ist).
const (
	holdMissingFrom  = 5
	holdMissingAlone = 100
)

func tooManyMissing(missing, total int) bool {
	return missing >= holdMissingFrom && (missing*2 >= total || missing >= holdMissingAlone)
}

// missingHeld sagt, ob Einträge ohne Datei in diesem Bereich stehenbleiben: er ist nicht erreichbar,
// oder es fehlen auffällig viele auf einmal. Ein Ja gilt eine Minute, damit ein Lauf mit vielen
// wartenden Dokumenten nicht für jedes neu zählt. Nur unter docsMu.
func (m *Module) missingHeld(ctx context.Context, root *os.Root, areaID int64) (bool, error) {
	if !areaAvailable(root) {
		return true, nil
	}
	if at, ok := m.docsHeld[areaID]; ok && m.now().Sub(at) < time.Minute {
		return true, nil
	}
	missing, total, err := m.docsWithoutFile(ctx, root, "area_id = ?", areaID)
	if err != nil {
		return false, err
	}
	if !tooManyMissing(len(missing), total) {
		delete(m.docsHeld, areaID)
		return false, nil
	}
	if m.docsHeld == nil {
		m.docsHeld = map[int64]time.Time{}
	}
	m.docsHeld[areaID] = m.now()
	return true, nil
}

// dropDocWithoutFile entfernt ein Dokument, dessen Datei fehlt. Geprüft wird noch einmal unter
// placeMu, sonst verlöre ein Dokument seinen Eintrag, das gerade umbenannt oder abgelegt wird.
func (m *Module) dropDocWithoutFile(ctx context.Context, root *os.Root, id, areaID int64, p string) (bool, error) {
	m.placeMu.Lock()
	defer m.placeMu.Unlock()
	if _, err := root.Lstat(p); !errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	res, err := m.db.ExecContext(ctx, "DELETE FROM documents WHERE id = ? AND trash_id IS NULL AND area_id = ? AND path = ?", id, areaID, p)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// ocrTextOf liest den Text aus dem Ergebnis der Texterkennung (Feld, damit Tests ohne
// pdftotext auskommen).
func (m *Module) ocrTextOf(ctx context.Context, f *os.File) string {
	if m.ocrText != nil {
		return m.ocrText(ctx, f)
	}
	return m.index.pdfText(ctx, f)
}

// presetFromPath belegt ein neues Dokument gleich beim Erfassen aus seinem Pfad vor (Patrick,
// 2026-12-10): Titel aus dem Dateinamen, Datum aus dem Dateinamen, Korrespondent aus dem ersten
// Unterordner des Eingangs, Jahr aus einem Jahresordner (ohne passendes Datum der 1. Januar). So stehen die Angaben sofort in der
// Detailleiste, auch solange die Texterkennung noch wartet; der Eingangslauf verfeinert sie
// danach (Datum aus dem Text, Regeln) und überschreibt nur, was noch dem Vorschlag entspricht.
func (m *Module) presetFromPath(ctx context.Context, id int64, inboxPath, p string, ownerID int64) {
	title := baseTitle(lastSegment(p))
	corrName, year := folderHints(inboxPath, p, m.now())
	// Text gibt es noch nicht: Datum aus dem Dateinamen, sonst aus dem Jahresordner; der
	// Eingangslauf nimmt danach zuerst das Datum aus dem Text.
	date := pickDocDate("", title, year, m.now(), m.dateOptions(ctx, ownerID))
	// Ohne beides das Datum der Datei.
	fromFile := false
	if date == "" {
		var s string
		if m.db.QueryRowContext(ctx, "SELECT file_date FROM documents WHERE id = ?", id).Scan(&s) == nil {
			date = knownFileDate(s)
			fromFile = date != ""
		}
	}
	var corrID int64
	if corrName != "" {
		if c, err := m.ensureCorrespondent(ctx, corrName); err == nil {
			corrID = c
		}
	}
	if _, err := m.db.ExecContext(ctx, `UPDATE documents SET title = ?, sug_title = ?, correspondent_id = ?,
		sug_correspondent_id = ?, doc_date = ?, sug_date = ?, sug_date_file = ? WHERE id = ?`,
		title, title, nullID(corrID), corrID, date, date, fromFile, id); err != nil {
		m.log.Warn("inbox preset", "document", id, "error", err)
	}
}

// ocrKeep erkennt den Text einer PDF, ohne sie zu ändern (cfg.docs.ocrPdfMode pdfKeep): das
// Ergebnis von ocrmypdf geht in eine Zwischendatei unter data/cache, nicht in den Bereich, damit
// die Texterkennung auch in Ordnern ohne Schreibrecht des Servers klappt (etwa Freigaben des NAS).
// Nur der Text kommt in die Datenbank.
func (m *Module) ocrKeep(ctx context.Context, root *os.Root, a Area, d docRow, sig string, image bool) error {
	in, err := openForTool(root, d.Path)
	if err != nil {
		return err
	}
	defer in.Close()
	dir := filepath.Join(m.dataDir(), "cache", "ocr")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	out, err := os.CreateTemp(dir, "ocr-*.pdf")
	if err != nil {
		return err
	}
	tmp := out.Name()
	defer os.Remove(tmp)
	octx, cancel := context.WithTimeout(ctx, ocrTimeout)
	defer cancel()
	// Das Ergebnis wird verworfen: eine Signatur darf die Texterkennung deshalb ungültig
	// machen, die Datei selbst bleibt signiert.
	if image {
		err = m.runOCR(octx, in, out, ocrOpts{Image: true, Discard: true})
	} else {
		err = m.runOCRRepair(octx, in, out, ocrOpts{Discard: true})
	}
	if err != nil && errors.Is(octx.Err(), context.DeadlineExceeded) && ctx.Err() == nil {
		err = fmt.Errorf("%w: %w", context.DeadlineExceeded, err)
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	res, err := os.Open(tmp)
	if err != nil {
		return err
	}
	defer res.Close()
	head := make([]byte, 5)
	if _, err := io.ReadFull(res, head); err != nil || !bytes.Equal(head, []byte("%PDF-")) {
		return errOCRNotPDF
	}
	if _, err := res.Seek(0, io.SeekStart); err != nil {
		return err
	}
	text := m.ocrTextOf(ctx, res)
	p, err := m.ocrSource(ctx, root, a, d.ID, sig)
	if err != nil {
		return err
	}
	if _, err := m.db.ExecContext(ctx, "UPDATE documents SET ocr_text = ?, ocr_sig = ? WHERE id = ?", text, sig, d.ID); err != nil {
		return err
	}
	// Die Datei ist dieselbe; damit die Suche den neuen Text bekommt, liest der Index ihn neu.
	if _, err := m.db.ExecContext(ctx, "UPDATE files SET text_state = ? WHERE area_id = ? AND path = ?", textPending, a.ID, p); err != nil {
		return err
	}
	return nil
}

// areaAvailable sagt, ob ein Bereich wirklich da ist: seine Wurzel hat mindestens einen Eintrag,
// der nicht FerrumNix selbst oder dem NAS gehört. Eine nicht eingehängte Freigabe zeigt nur einen
// leeren Einhängepunkt, in dem FerrumNix trotzdem seinen internen Ordner anlegt; dann gilt keine
// Datei darin als gelöscht.
func areaAvailable(root *os.Root) bool {
	f, err := root.Open(".")
	if err != nil {
		return false
	}
	defer f.Close()
	for {
		names, err := f.Readdirnames(100)
		for _, n := range names {
			if !isInternalName(n) && !isNASSystemName(n) {
				return true
			}
		}
		if err != nil || len(names) == 0 {
			return false
		}
	}
}

// dropMissingDocs entfernt Dokumente (im Eingang und abgelegt), deren Datei nicht mehr existiert
// (Patrick, 2026-12-10: Reste nach Löschen auf dem NAS erschienen als "Ohne Text" und ließen sich
// nicht öffnen). Nur in erreichbaren Bereichen, nur, wenn die Platte sicher sagt, dass es die
// Datei nicht gibt, und nicht, wenn auffällig viele fehlen (tooManyMissing).
func (m *Module) dropMissingDocs(ctx context.Context) error {
	areas, err := m.docAreas(ctx)
	if err != nil {
		return err
	}
	removed := 0
	for _, id := range areas {
		if ctx.Err() != nil {
			break
		}
		n, err := m.dropMissingIn(ctx, id)
		removed += n
		if err != nil {
			return err
		}
	}
	if removed > 0 {
		m.log.Info("documents without file removed", "count", removed)
	}
	return nil
}

// docAreas nennt die Bereiche, in denen Dokumente liegen.
func (m *Module) docAreas(ctx context.Context) ([]int64, error) {
	rows, err := m.db.QueryContext(ctx, "SELECT DISTINCT area_id FROM documents WHERE trash_id IS NULL")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func (m *Module) dropMissingIn(ctx context.Context, areaID int64) (int, error) {
	a, err := m.areas.Get(ctx, areaID)
	if err != nil {
		return 0, nil
	}
	root, err := m.areas.Open(a)
	if err != nil {
		return 0, nil
	}
	defer root.Close()
	if !areaAvailable(root) {
		return 0, nil
	}
	missing, total, err := m.docsWithoutFile(ctx, root, "area_id = ?", areaID)
	if err != nil {
		return 0, err
	}
	if tooManyMissing(len(missing), total) {
		m.log.Warn("many documents without file, nothing removed", "area", areaID, "missing", len(missing), "documents", total)
		return 0, nil
	}
	removed := 0
	for _, it := range missing {
		gone, err := m.dropDocWithoutFile(ctx, root, it.id, areaID, it.path)
		if err != nil {
			return removed, err
		}
		if gone {
			removed++
		}
	}
	return removed, nil
}
