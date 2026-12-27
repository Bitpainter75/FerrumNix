// Package files ist die Ablage von FerrumNix: Bereiche (persönlich, gemeinsam, eingebunden),
// Rechte für Konten und Gruppen, Ordner und Dateien, Papierkorb und Volltextsuche. Auf ihr
// bauen später die Sichten Wiki und Dokumente auf.
package files

import (
	"context"
	"crypto/tls"
	"database/sql"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/jobs"
	"github.com/Bitpainter75/FerrumNix/internal/modules"
	"github.com/Bitpainter75/FerrumNix/internal/secrets"
	"github.com/Bitpainter75/FerrumNix/internal/settings"
)

// TrashRetention ist die Vorgabe, wie lange Gelöschtes im Papierkorb bleibt; gültig ist die
// Einstellung cfg.files.trashDays (config.go).
const TrashRetention = 30 * 24 * time.Hour

type Module struct {
	db     *sql.DB
	areas  *Areas
	access *Access
	index  *Indexer
	log    *slog.Logger
	now    func() time.Time
	kick   chan struct{}

	// Papierkorb (trashsafe.go): Namen, die gerade entstehen; eine Suche nach Dateien ohne
	// Eintrag zur Zeit; Bereiche, für die das Log sie schon genannt hat.
	trashBusy sync.Map
	trashMu   sync.Mutex
	trashTold sync.Map

	shareZips    zipCounter // laufende ZIP-Dateien über Freigabelinks
	shareUploads zipCounter // laufendes Hochladen über Freigabelinks

	// Vorschaubilder: Zwischenspeicher, Grenze für gleichzeitiges Dekodieren, pdftoppm.
	cacheDir string
	thumbSem chan struct{}
	// warmSem begrenzt das Vorab-Erzeugen im Hintergrund (WarmThumbs) getrennt von thumbSem,
	// damit der Job die Vorschaubilder einer offenen Ordneransicht nicht aufhält.
	warmSem chan struct{}
	// Gleichzeitige Anfragen nach demselben Vorschaubild warten auf eine Erzeugung (thumbOnce).
	flightMu sync.Mutex
	flights  map[string]*thumbFlight
	// photoThumbs: Stand des Jobs photos-thumbs (Vorschaubilder der Sicht Fotos vorab).
	photoThumbs photoThumbState
	pdfToPPM    string
	// Hilfsprogramme für Vorschaubilder von Videos und HEIF (thumbformats.go), mit eigener Grenze.
	toolSem chan struct{}
	// Umpacken von Comics (comic.go), eines zur Zeit.
	comicSem chan struct{}
	// renderPage zeichnet die erste Seite einer Office- oder Textdatei (eurooffice.Render),
	// renderReady sagt, ob das geht; in Tests ersetzbar.
	renderPage  func(ctx context.Context, f *os.File, ext string, edge int) ([]byte, error)
	renderReady func() bool
	ffmpeg      string
	ffprobe     string
	heifThumb   string
	heifDec     string
	pdfInfo     string // pdfinfo für Titel und Autor von PDF in der Bibliothek

	// libRootsChanged meldet geänderte Zuweisungen von Bibliotheksordnern (library_roots.go).
	libRootsChanged func(kind string)

	// Sicht Fotos (photos.go): Bibliotheken im Speicher, Stand des Einlesens, Downloads.
	photos photoState

	// Speichern von Textdateien nacheinander: Konfliktprüfung und Schreiben dürfen sich nicht
	// mit einem zweiten Speichern derselben Datei überholen.
	textMu sync.Mutex

	// Sperre nach falschen Kennwörtern an Freigabelinks: je Absender und Link, und je Link über
	// alle Absender.
	shareLimiter      *auth.Limiter
	shareTokenLimiter *auth.Limiter

	// Sicht Dokumente: Hinweise, Texterkennung (austauschbar für Tests), Textgewinnung, ein
	// Eingangslauf zur Zeit und sein Anstoß.
	notifier Notifier
	ocrPath  string
	runOCR   func(ctx context.Context, in, out *os.File, o ocrOpts) error
	docText  func(ctx context.Context, a Area, p string) (string, bool)
	// ocrText liest den Text aus dem Ergebnis der Texterkennung (nil: pdftotext).
	ocrText func(ctx context.Context, f *os.File) string
	// layerText liest die vorhandene Textebene einer PDF (nil: pdftotext).
	layerText func(ctx context.Context, f *os.File) string
	// emlFailed: Stände von .eml-Dateien im Eingang, deren Umwandlung scheiterte (docs_eml.go).
	emlMu     sync.Mutex
	emlFailed map[string]bool
	docsMu    sync.Mutex
	// placeMu: Umbenennen und Löschen halten sie lesend, solange Platte und Datenbank
	// auseinanderliegen; der Eingangslauf schreibend, wenn er aus beiden zusammen schließt, wo die
	// Datei eines Dokuments liegt. Nie innerhalb einer Transaktion nehmen.
	placeMu sync.RWMutex
	// orphanCheck: wann der Eingangslauf zuletzt Dokumente ohne Datei gesucht hat.
	orphanCheck time.Time
	// docsHeld: Bereiche, in denen gerade auffällig viele Dateien fehlen (missingHeld).
	docsHeld map[int64]time.Time
	// refileMu lässt nur ein Nachziehen im Hintergrund zur Zeit zu (docs_storage.go).
	refileMu sync.Mutex
	// refileWG zählt laufende Nachzieh-Läufe (Tests warten darauf).
	refileWG sync.WaitGroup
	docsKick chan struct{}

	// Mailabruf: Verschlüsselung der Kennwörter, Umwandlung und Verbindung (beide austauschbar
	// für Tests), welche Postfächer gerade abgerufen werden.
	secrets     *secrets.Box
	mailConvert func(ctx context.Context, raw []byte, outDir string, loadRemote bool) (mailOutput, error)
	mailDial    func(ctx context.Context, c mailConn) (*mailClient, error)
	// Versand (mail_smtp.go): in Tests austauschbar, damit ein Testserver auf 127.0.0.1 mit
	// eigenem Zertifikat genügt.
	smtpAllowed func(ip net.IP, port int, admin bool) bool
	smtpTLS     *tls.Config
	mailMu      sync.Mutex
	mailBusy    map[int64]bool
	// Neue Mails sofort über IMAP IDLE (mail_idle.go).
	mailIdle *mailIdle

	// Dateiwächter: Änderungen von außen sofort abgleichen (watcher.go).
	watcher *fileWatcher

	// PDF-Werkzeuge (pdftools.go): qpdf, Aufruf austauschbar für Tests.
	qpdfPath string
	runQPDF  func(ctx context.Context, args []string, inputs []*os.File, out io.Writer) error

	// PDF-Editor (pdfbuild.go): pikepdf über docker/pdfkit.py, Aufrufe austauschbar für Tests.
	pdfkitOK   bool
	runPDFKit  func(ctx context.Context, req []byte, inputs []*os.File, out io.Writer) error
	rasterPage func(ctx context.Context, in *os.File, page, dpi int, format, outFile string) error

	// Bildbearbeitung (imageedit.go): jpegtran für verlustfreies Drehen und Zuschneiden von
	// JPEG, Aufruf austauschbar für Tests; höchstens eine Neukodierung zur Zeit.
	jpegtranPath string
	// djpegPath: djpeg für schnelle Vorschaubilder großer JPEG (leer: Go dekodiert).
	djpegPath   string
	runJpegtran func(ctx context.Context, args []string, in *os.File, out io.Writer) error
	imageSem    chan struct{}

	// Aktionen im Hintergrund (ops.go): Kopieren, Verschieben, Löschen mit Fortschritt.
	opsMu  sync.Mutex
	ops    map[int64]*liveOp
	opSeq  int64
	opsCtx context.Context
	opsWG  sync.WaitGroup
	// opWait: so lange wartet die Anfrage auf das Ende (0 heißt Vorgabe, negativ gar nicht);
	// opStep läuft nach jeder Datei bzw. jedem Eintrag (beides nur für Tests).
	opWait time.Duration
	opStep func()
}

// New baut das Modul. Persönliche und gemeinsame Bereiche liegen unter dataDir/files.
func New(db *sql.DB, dataDir string, log *slog.Logger) *Module {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	areas := &Areas{db: db, filesDir: filepath.Join(dataDir, "files"), now: time.Now}
	m := &Module{
		db:       db,
		areas:    areas,
		access:   &Access{db: db},
		index:    NewIndexer(db, areas, log),
		log:      log,
		now:      time.Now,
		kick:     make(chan struct{}, 1),
		cacheDir: filepath.Join(dataDir, "cache", "thumbs"),
		thumbSem: make(chan struct{}, 2),
		warmSem:  make(chan struct{}, 2),
		flights:  map[string]*thumbFlight{},
		comicSem: make(chan struct{}, 1),

		shareLimiter:      auth.NewLimiter(10, 15*time.Minute),
		shareTokenLimiter: auth.NewLimiter(50, 15*time.Minute),
	}
	if p, err := exec.LookPath("pdftoppm"); err == nil {
		m.pdfToPPM = p
	}
	if p, err := exec.LookPath("pdfinfo"); err == nil {
		m.pdfInfo = p
	}
	m.initThumbTools()
	m.initDocs()
	m.initPDF()
	m.initImage()
	m.initDjpeg()
	m.watcher = newFileWatcher(m)
	m.mailIdle = newMailIdle(m)
	return m
}

func (m *Module) Info() modules.Info {
	return modules.Info{ID: "files", Name: "Files", Icon: "folder"}
}

// Jobs sind die wiederkehrenden Aufgaben des Moduls; main.go meldet sie am Scheduler an.
func (m *Module) Jobs() []jobs.Job {
	return append([]jobs.Job{
		{
			// Hinweis an den Besitzer eines Freigabelinks, über den Dateien ankamen (shares_upload.go).
			Name:     "share-uploads",
			Interval: time.Minute,
			Quiet:    true,
			Run:      m.noteShareUploads,
		},
		{
			// Stimmige Kopie der Datenbank für die Sicherung des Servers (dbsnapshot.go).
			Name:     "db-snapshot",
			Interval: 24 * time.Hour,
			Run:      m.snapshotDB,
		},
		{
			// Änderungen von außen (Dateimanager, SMB, NAS) holt dieser Abgleich herein.
			Name:         "files-scan",
			Interval:     15 * time.Minute,
			IntervalFunc: m.cfg().Minutes(settings.ScanMinutes),
			Run: func(ctx context.Context) (string, error) {
				if err := m.recoverTrash(ctx); err != nil && ctx.Err() == nil {
					m.log.Warn("trash recovery", "error", err)
				}
				n, err := m.index.ScanAll(ctx)
				return fmt.Sprintf("%d changes indexed", n), err
			},
		},
		{
			Name:     "files-trash-purge",
			Interval: 24 * time.Hour,
			Run: func(ctx context.Context) (string, error) {
				n, err := m.purgeTrash(ctx, m.now().Add(-m.trashRetention(ctx)))
				return fmt.Sprintf("%d items removed from trash", n), err
			},
		},
		{
			// Neue Dateien in Eingängen, Texterkennung, Datum und Regeln. Zusätzlich angestoßen,
			// wenn etwas in einen Eingang hochgeladen oder verschoben wird.
			Name:         "docs-intake",
			Interval:     2 * time.Minute,
			IntervalFunc: m.cfg().Minutes(settings.IntakeMinutes),
			Run: func(ctx context.Context) (string, error) {
				n, err := m.runIntake(ctx)
				return fmt.Sprintf("%d documents processed", n), err
			},
		},
		{
			// Postfächer abrufen: PDF der Mail und Anhänge in den Eingang (mail_fetch.go).
			Name:         "mail-fetch",
			Interval:     10 * time.Minute,
			IntervalFunc: m.cfg().Minutes(settings.MailFetchMinutes),
			Run:          m.fetchAllMail,
		},
		{
			Name:     "files-thumb-cleanup",
			Interval: 24 * time.Hour,
			Run: func(ctx context.Context) (string, error) {
				n, err := m.cleanThumbs(m.now().Add(-ThumbRetention))
				n += m.cleanComics(m.now().Add(-comicRetention), maxComicCache, "")
				return fmt.Sprintf("%d thumbnails and comics removed", n), err
			},
		},
	}, append(m.photoJobs(), m.photoThumbJob())...)
}

// Start lässt den Textleser im Hintergrund laufen und gleicht beim Start einmal alles ab.
// Endet mit ctx.
func (m *Module) Start(ctx context.Context) {
	m.opsMu.Lock()
	m.opsCtx = ctx
	m.opsMu.Unlock()
	go func() {
		if err := m.recoverTrash(ctx); err != nil && ctx.Err() == nil {
			m.log.Warn("trash recovery", "error", err)
		}
		if _, err := m.index.ScanAll(ctx); err != nil && ctx.Err() == nil {
			m.log.Warn("initial file scan", "error", err)
		}
		for {
			select {
			case <-ctx.Done():
				return
			case <-m.kick:
				if _, err := m.index.ExtractPending(ctx, 0); err != nil && ctx.Err() == nil {
					m.log.Warn("text extraction", "error", err)
				}
			}
		}
	}()
	// Dateiwächter: endet mit ctx und schließt dann alle Anmeldungen.
	go m.watcher.run(ctx)
	// IMAP IDLE für Abruf und Mail-Client: endet mit ctx, WaitMailIdle wartet darauf.
	m.mailIdle.start(ctx)
	// Eingangslauf auf Anstoß, getrennt vom Textleser: eine lange Texterkennung soll das
	// Einlesen neuer Dateien nicht aufhalten.
	go func() {
		m.kickDocs()
		for {
			select {
			case <-ctx.Done():
				return
			case <-m.docsKick:
				if _, err := m.runIntake(ctx); err != nil && ctx.Err() == nil {
					m.log.Warn("docs intake", "error", err)
				}
			}
		}
	}()
}

// wake stößt den Textleser an, ohne zu warten.
func (m *Module) wake() {
	select {
	case m.kick <- struct{}{}:
	default:
	}
}

func (m *Module) Routes() http.Handler {
	mux := http.NewServeMux()
	m.routesPDF(mux)
	m.routesImage(mux)
	m.routesOffice(mux)
	m.routesBooks(mux)
	m.routesPhotos(mux)
	m.routesWiki(mux)
	mux.HandleFunc("GET /areas", m.handleAreas)
	mux.HandleFunc("GET /list", m.handleList)
	mux.HandleFunc("GET /file", m.handleFile)
	mux.HandleFunc("GET /zip", m.handleZip)
	mux.HandleFunc("GET /zipmulti", m.handleZipMulti)
	mux.HandleFunc("PUT /upload", m.handleUpload)
	mux.HandleFunc("POST /mkdir", m.handleMkdir)
	mux.HandleFunc("POST /rename", m.handleRename)
	mux.HandleFunc("POST /move", m.handleMove)
	mux.HandleFunc("POST /conflicts", m.handleConflicts)
	mux.HandleFunc("POST /compare/hash", m.handleCompareHash)
	mux.HandleFunc("POST /compare/dirs", m.handleCompareDirs)
	mux.HandleFunc("POST /delete", m.handleDelete)
	mux.HandleFunc("GET /ops", m.handleOps)
	mux.HandleFunc("GET /ops/{id}", m.handleOpGet)
	mux.HandleFunc("POST /ops/{id}/cancel", m.handleOpCancel)
	mux.HandleFunc("POST /trash/delete", m.handleTrashDeleteMany)
	mux.HandleFunc("GET /trash", m.handleTrashList)
	mux.HandleFunc("POST /trash/{id}/restore", m.handleTrashRestore)
	mux.HandleFunc("DELETE /trash/{id}", m.handleTrashDelete)
	mux.HandleFunc("GET /search", m.handleSearch)
	mux.HandleFunc("GET /thumb", m.handleThumb)
	mux.HandleFunc("GET /preview", m.handlePreview)
	mux.HandleFunc("GET /mail", m.handleMailList)
	mux.HandleFunc("POST /mail", m.handleMailCreate)
	mux.HandleFunc("POST /mail/test", m.handleMailTest)
	mux.HandleFunc("PUT /mail/{id}", m.handleMailUpdate)
	mux.HandleFunc("DELETE /mail/{id}", m.handleMailDelete)
	mux.HandleFunc("POST /mail/{id}/fetch", m.handleMailFetch)
	mux.HandleFunc("GET /info", m.handleInfo)
	mux.HandleFunc("GET /bykind", m.handleByKind)
	mux.HandleFunc("GET /usage", m.handleUsage)
	mux.HandleFunc("GET /recent", m.handleRecent)
	mux.HandleFunc("GET /viewprefs", m.handleViewPrefs)
	mux.HandleFunc("PUT /viewpref", m.handleViewPrefSet)
	mux.HandleFunc("DELETE /viewpref", m.handleViewPrefDelete)
	mux.HandleFunc("GET /text", m.handleTextGet)
	mux.HandleFunc("PUT /text", m.handleTextPut)
	mux.HandleFunc("GET /versions", m.handleVersions)
	mux.HandleFunc("GET /versions/{id}", m.handleVersionGet)
	mux.HandleFunc("POST /versions/{id}/restore", m.handleVersionRestore)
	mux.HandleFunc("GET /versions/{id}/text", m.handleVersionText)
	mux.HandleFunc("GET /versions/{id}/file", m.handleVersionFile)
	mux.HandleFunc("GET /textof", m.handleTextOf)
	mux.HandleFunc("GET /backlinks", m.handleBacklinks)
	mux.HandleFunc("POST /shares", m.handleShareCreate)
	mux.HandleFunc("GET /shares", m.handleShareList)
	mux.HandleFunc("POST /shares/{id}", m.handleShareUpdate)
	mux.HandleFunc("DELETE /shares/{id}", m.handleShareDelete)
	mux.HandleFunc("GET /sites", m.handleSiteList)
	mux.HandleFunc("GET /sites/check", m.handleSiteCheck)
	mux.HandleFunc("POST /sites", m.handleSiteCreate)
	mux.HandleFunc("PUT /sites/{id}", m.handleSiteUpdate)
	mux.HandleFunc("DELETE /sites/{id}", m.handleSiteDelete)
	mux.HandleFunc("GET /docs/inboxes", m.handleInboxes)
	mux.HandleFunc("GET /docs/fresh", m.handleDocsFresh)
	mux.HandleFunc("POST /docs/inboxes", m.handleInboxCreate)
	mux.HandleFunc("DELETE /docs/inboxes/{id}", m.handleInboxDelete)
	mux.HandleFunc("GET /docs", m.handleDocs)
	mux.HandleFunc("GET /docs/facets", m.handleDocFacets)
	mux.HandleFunc("POST /docs/bulk", m.handleDocBulk)
	mux.HandleFunc("POST /docs/bulk/preview", m.handleDocBulkPreview)
	mux.HandleFunc("GET /docs/item", m.handleDocGet)
	mux.HandleFunc("POST /docs/item", m.handleDocSet)
	mux.HandleFunc("POST /docs/file", m.handleDocFile)
	mux.HandleFunc("POST /docs/reprocess", m.handleDocReprocess)
	mux.HandleFunc("GET /docs/views", m.handleViewList)
	mux.HandleFunc("POST /docs/views", m.handleViewCreate)
	mux.HandleFunc("PUT /docs/views/order", m.handleViewOrder)
	mux.HandleFunc("PUT /docs/views/{id}", m.handleViewUpdate)
	mux.HandleFunc("DELETE /docs/views/{id}", m.handleViewDelete)
	mux.HandleFunc("GET /archive/list", m.handleArchiveList)
	mux.HandleFunc("GET /archive/file", m.handleArchiveFile)
	mux.HandleFunc("POST /archive/extract", m.handleArchiveExtract)
	mux.HandleFunc("POST /archive/create", m.handleArchiveCreate)
	mux.HandleFunc("GET /docs/tags", m.handleTags)
	mux.HandleFunc("POST /docs/tags", m.handleTagCreate)
	mux.HandleFunc("POST /docs/tags/{id}", m.handleTagUpdate)
	mux.HandleFunc("DELETE /docs/tags/{id}", m.handleTagDelete)
	mux.HandleFunc("GET /docs/correspondents", m.handleCorrespondents)
	mux.HandleFunc("POST /docs/correspondents", m.handleCorrespondentCreate)
	mux.HandleFunc("POST /docs/correspondents/{id}", m.handleCorrespondentUpdate)
	mux.HandleFunc("DELETE /docs/correspondents/{id}", m.handleCorrespondentDelete)
	mux.HandleFunc("GET /docs/correspondents/{id}/affected", m.handleCorrespondentAffected)
	mux.HandleFunc("GET /docs/tags/{id}/affected", m.handleTagAffected)
	mux.HandleFunc("GET /docs/storagepaths", m.handleStoragePaths)
	mux.HandleFunc("POST /docs/storagepaths", m.handleStoragePathCreate)
	mux.HandleFunc("POST /docs/storagepaths/preview", m.handleStoragePathPreview)
	mux.HandleFunc("PUT /docs/storagepaths/{id}", m.handleStoragePathUpdate)
	mux.HandleFunc("DELETE /docs/storagepaths/{id}", m.handleStoragePathDelete)
	mux.HandleFunc("GET /docs/storagepaths/{id}/affected", m.handleStoragePathAffected)
	mux.HandleFunc("GET /docs/rules", m.handleRules)
	mux.HandleFunc("POST /docs/rules", m.handleRuleCreate)
	mux.HandleFunc("PUT /docs/rules/{id}", m.handleRuleUpdate)
	mux.HandleFunc("DELETE /docs/rules/{id}", m.handleRuleDelete)
	mux.HandleFunc("POST /docs/rules/test", m.handleRuleTest)
	mux.HandleFunc("GET /docs/types", m.handleDocTypes)
	mux.HandleFunc("POST /docs/types", m.handleDocTypeCreate)
	mux.HandleFunc("PUT /docs/types/{id}", m.handleDocTypeUpdate)
	mux.HandleFunc("DELETE /docs/types/{id}", m.handleDocTypeDelete)
	mux.HandleFunc("GET /docs/types/{id}/affected", m.handleDocTypeAffected)
	mux.HandleFunc("GET /docs/grants", m.handleGrantsGet)
	mux.HandleFunc("PUT /docs/grants", m.handleGrantsSet)
	mux.HandleFunc("GET /docs/{id}/file", m.handleDocFileGet)
	mux.HandleFunc("GET /docs/{id}/thumb", m.handleDocThumb)
	mux.HandleFunc("GET /docs/{id}/preview", m.handleDocPreview)
	mux.HandleFunc("GET /docs/{id}/pdfpage", m.handleDocPDFPage)
	mux.HandleFunc("GET /docs/{id}/info", m.handleDocInfo)
	mux.HandleFunc("GET /acl", m.handleACLGet)
	mux.HandleFunc("POST /acl", m.handleACLSet)
	mux.HandleFunc("GET /principals", m.handlePrincipals)
	mux.HandleFunc("GET /admin/areas", m.handleAdminAreas)
	mux.HandleFunc("GET /admin/orphans", m.handleOrphans)
	mux.HandleFunc("POST /admin/orphans/adopt", m.handleOrphanAdopt)
	mux.HandleFunc("POST /admin/orphans/delete", m.handleOrphanDelete)
	mux.HandleFunc("POST /admin/areas", m.handleAdminCreateArea)
	mux.HandleFunc("POST /admin/areas/{id}/rename", m.handleAdminRenameArea)
	mux.HandleFunc("DELETE /admin/areas/{id}", m.handleAdminDeleteArea)
	mux.HandleFunc("POST /admin/rescan", m.handleAdminRescan)
	mux.HandleFunc("GET /admin/libroots", m.handleLibRoots)
	mux.HandleFunc("POST /admin/libroots", m.handleLibRootCreate)
	mux.HandleFunc("PUT /admin/libroots/{id}", m.handleLibRootUpdate)
	mux.HandleFunc("DELETE /admin/libroots/{id}", m.handleLibRootDelete)
	return mux
}
