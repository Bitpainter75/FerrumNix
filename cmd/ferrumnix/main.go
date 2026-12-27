// FerrumNix: eine Browser-Anwendung für den eigenen Homeserver.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/alerts"
	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/config"
	"github.com/Bitpainter75/FerrumNix/internal/dav"
	"github.com/Bitpainter75/FerrumNix/internal/diag"
	"github.com/Bitpainter75/FerrumNix/internal/eurooffice"
	"github.com/Bitpainter75/FerrumNix/internal/jobs"
	"github.com/Bitpainter75/FerrumNix/internal/modules"
	"github.com/Bitpainter75/FerrumNix/internal/modules/accounts"
	"github.com/Bitpainter75/FerrumNix/internal/modules/backup"
	"github.com/Bitpainter75/FerrumNix/internal/modules/bookmarks"
	"github.com/Bitpainter75/FerrumNix/internal/modules/calendar"
	"github.com/Bitpainter75/FerrumNix/internal/modules/contacts"
	"github.com/Bitpainter75/FerrumNix/internal/modules/deploy"
	"github.com/Bitpainter75/FerrumNix/internal/modules/files"
	"github.com/Bitpainter75/FerrumNix/internal/modules/lyrion"
	"github.com/Bitpainter75/FerrumNix/internal/modules/mail"
	"github.com/Bitpainter75/FerrumNix/internal/modules/music"
	"github.com/Bitpainter75/FerrumNix/internal/modules/settingspage"
	"github.com/Bitpainter75/FerrumNix/internal/modules/shopping"
	"github.com/Bitpainter75/FerrumNix/internal/modules/system"
	"github.com/Bitpainter75/FerrumNix/internal/modules/vault"
	"github.com/Bitpainter75/FerrumNix/internal/modules/watch"
	"github.com/Bitpainter75/FerrumNix/internal/modules/widgets"
	"github.com/Bitpainter75/FerrumNix/internal/notify"
	"github.com/Bitpainter75/FerrumNix/internal/plugins"
	"github.com/Bitpainter75/FerrumNix/internal/push"
	"github.com/Bitpainter75/FerrumNix/internal/secrets"
	"github.com/Bitpainter75/FerrumNix/internal/server"
	"github.com/Bitpainter75/FerrumNix/internal/settings"
	"github.com/Bitpainter75/FerrumNix/internal/store"
	"github.com/Bitpainter75/FerrumNix/web"
)

// version wird beim Bauen aus der Datei VERSION gesetzt (-ldflags "-X main.version=...").
var version = "dev"

// build ist der Bau der Version wie pkgrel (-X main.build=..., Workflow image.yml), lokal "dev".
var build = "dev"

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "ferrumnix:", err)
		os.Exit(1)
	}
}

func run() error {
	// Frühere Namen der Umgebungsvariablen (FERRUMCLOUD_*) gelten weiter, der neue Name geht vor.
	legacyEnv := config.ApplyLegacyEnv()
	if len(os.Args) > 1 && os.Args[1] == recoverCommand {
		return runRecover(os.Args[2:], os.Getenv, os.Stdout)
	}
	if len(os.Args) > 1 && os.Args[1] == reset2FACommand {
		return runReset2FA(os.Args[2:], os.Getenv, os.Stdout)
	}
	if len(os.Args) > 1 && os.Args[1] == resetNetworksCommand {
		return runResetPluginNetworks(os.Args[2:], os.Getenv, os.Stdout)
	}
	cfg, err := config.Load(os.Args[1:], os.Getenv)
	if err != nil {
		return err
	}
	baseHandler := slog.NewTextHandler(os.Stderr, nil)
	log := slog.New(baseHandler)
	if len(legacyEnv) > 0 {
		log.Warn("old environment variable names in use, please rename them to FERRUMNIX_*", "names", strings.Join(legacyEnv, ","))
	}

	if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
		return err
	}
	dbPath := filepath.Join(cfg.DataDir, "ferrumnix.db")
	db, err := store.Open(dbPath)
	if err != nil {
		// Häufigster Grund im Container: der Datenordner ist für den Benutzer (PUID, PGID) nicht
		// beschreibbar, etwa wegen der ACL eines Synology-Ordners. Ordner und Benutzer nennen.
		return fmt.Errorf("open database %s as uid %d gid %d: %w (the data folder must be writable for this user)", dbPath, os.Getuid(), os.Getgid(), err)
	}
	defer db.Close()

	// Diagnose (internal/diag): ab hier geht jede Meldung zusätzlich ins Log unter data/logs,
	// sobald ein Administrator es einschaltet; der Hänger-Wächter läuft immer.
	diagnostics := diag.New(cfg.DataDir, db, baseHandler)
	diagnostics.CaptureCrashes()
	log = slog.New(diagnostics.Handler())

	users := auth.NewUsers(db)
	sessions := auth.NewSessions(db, auth.DefaultSessionTTL)

	sched := jobs.New(diagnostics.Recorder(jobs.SQLRecorder{DB: db}), log)
	// Der letzte erfolgreiche Lauf aus job_runs bestimmt die erste Wartezeit nach dem Start.
	sched.SetHistory(jobs.SQLRecorder{DB: db})
	diagnostics.SetJobs(sched.Status)
	if err := sched.Add(jobs.Job{
		Name:     "session-cleanup",
		Interval: time.Hour,
		Run: func(ctx context.Context) (string, error) {
			n, err := sessions.DeleteExpired(ctx)
			return fmt.Sprintf("%d expired sessions removed", n), err
		},
	}); err != nil {
		return err
	}

	// Reihenfolge der Anmeldung ist die Reihenfolge in der Navigation: die Ablage zuerst.
	notifications := notify.New(db)
	// Hänger meldet die Diagnose allen Administratoren (Glocke und Push).
	diagnostics.SetNotifier(func(ctx context.Context, kind, title, body string) error {
		return notifications.CreateForAdmins(ctx, kind, title, body, "/m/system")
	})
	filesModule := files.New(db, cfg.DataDir, log)
	// Office-Editor (Euro-Office): eigene Schriften aus <data>/fonts im Hintergrund einlesen.
	eurooffice.Init(cfg.DataDir, log)
	filesModule.SetNotifier(notifications)
	// Schlüssel für gespeicherte Geheimnisse (Kennwörter der Postfächer): aus der Umgebung oder
	// aus data/secret.key, nie aus der Datenbank. Muss mitgesichert werden.
	secretBox, err := secrets.Load(cfg.DataDir, os.Getenv)
	if err != nil {
		return fmt.Errorf("secret key: %w", err)
	}
	filesModule.SetSecrets(secretBox)
	// TOTP-Geheimnisse verschlüsselt; ältere Klartextwerte werden hier einmal umgeschlüsselt.
	users.SetSecrets(secretBox)
	if n, err := users.SealPlainTOTP(context.Background()); err != nil {
		return fmt.Errorf("seal totp secrets: %w", err)
	} else if n > 0 {
		log.Info("totp secrets encrypted", "accounts", n)
	}
	// Web-Push: jeder neue Hinweis geht zusätzlich an die Geräte des Kontos, die Push erlaubt
	// haben. Der private VAPID-Schlüssel liegt mit derselben Box verschlüsselt in der Datenbank.
	pushService := push.New(db, log)
	pushService.SetSecrets(secretBox)
	for _, j := range filesModule.Jobs() {
		if err := sched.Add(j); err != nil {
			return err
		}
	}
	// Sicht Fotos: neue Fotoordner lesen ihre Angaben sofort ein.
	filesModule.SetPhotoMetaKicker(func() {
		_ = sched.RunNow("photos-meta")
		_ = sched.RunNow("photos-thumbs")
	})
	// Sicherung mit Borg (nur Administratoren): Passphrasen und SSH-Schlüssel mit derselben Box,
	// Wiederherstellung in die Ablage über deren eigene Prüfungen.
	backupModule := backup.New(db, cfg.DataDir, log)
	backupModule.SetSecrets(secretBox)
	backupModule.SetNotifier(notifications)
	backupModule.SetRestorer(filesModule, files.ErrorStatus)
	// Ordnerwahl auf dem Server: die Serverordner der Ablage als Einstiege.
	backupModule.SetFolderRoots(func(ctx context.Context) []backup.FolderRoot {
		vols, _ := filesModule.Volumes(ctx)
		var out []backup.FolderRoot
		for _, v := range vols {
			if v.AreaID > 0 {
				out = append(out, backup.FolderRoot{Kind: "area", Name: v.Name, Path: v.Dir})
			}
		}
		return out
	})
	for _, j := range backupModule.Jobs() {
		if err := sched.Add(j); err != nil {
			return err
		}
	}
	// Auf Server übertragen (nur Administratoren): Ordner der Ablage per SFTP auf einen
	// Webserver, mit den SSH-Schlüsseln des Backups; den Ordner löst die Ablage mit den Rechten
	// des Administrators auf, der das Ziel gespeichert hat.
	deployModule := deploy.New(db, cfg.DataDir, log)
	deployModule.SetNotifier(notifications)
	deployModule.SetKeys(backupModule)
	deployModule.SetFolders(filesModule, files.ErrorStatus)
	deployModule.SetLocal(filesModule)
	deployModule.SetSecrets(secretBox)
	for _, j := range deployModule.Jobs() {
		if err := sched.Add(j); err != nil {
			return err
		}
	}

	// Beobachten (jedes Konto für sich): Hinweise über dieselben Wege, Release-Dateien über die
	// Prüfungen der Ablage.
	watchModule := watch.New(db, log)
	watchModule.SetNotifier(notifications)
	watchModule.SetFiles(filesModule)
	for _, j := range watchModule.Jobs() {
		if err := sched.Add(j); err != nil {
			return err
		}
	}

	reg := modules.NewRegistry()
	if err := reg.Add(filesModule); err != nil {
		return err
	}
	bookmarksModule := bookmarks.New(db, log)
	if err := reg.Add(bookmarksModule); err != nil {
		return err
	}
	// Musik: Alben aus den Ordnern der Ablage, Dateien und Rechte über deren Prüfungen.
	// Abgespielt wird im Browser; der Server liefert Dateien und wandelt bei Bedarf um.
	musicModule := music.New(db, cfg.DataDir, log)
	musicModule.SetLibrary(filesModule)
	musicModule.SetNotifier(notifications)
	musicModule.SetVersion(version)
	musicModule.SetMetaKicker(func() { _ = sched.RunNow("music-meta") })
	// Zentral zugewiesene Musikordner (Verwaltung in der Ablage): Bibliotheken neu aufbauen.
	filesModule.SetLibraryRootsChanged(func(kind string) {
		if kind == files.LibraryMusic {
			musicModule.LibraryRootsChanged()
		}
	})
	for _, j := range musicModule.Jobs() {
		if err := sched.Add(j); err != nil {
			return err
		}
	}
	if err := reg.Add(musicModule); err != nil {
		return err
	}
	// Lyrion Media Server (jedes Konto für sich): Bibliothek durchsuchen, im Browser abspielen,
	// Geräte fernsteuern, Favoriten in die Ablage spiegeln. Kennwörter mit derselben Box.
	lyrionModule := lyrion.New(db, log)
	lyrionModule.SetSecrets(secretBox)
	lyrionModule.SetNotifier(notifications)
	lyrionModule.SetFiles(filesModule)
	lyrionModule.SetCacheDir(filepath.Join(cfg.DataDir, "cache", "lyrion"))
	if err := reg.Add(lyrionModule); err != nil {
		return err
	}
	// Helfer-Kacheln der Übersicht: Einstellungen je Konto und Wetter (nur der Server fragt an).
	widgetsModule := widgets.New(db, log)
	widgetsModule.SetVersion(version)
	if err := reg.Add(widgetsModule); err != nil {
		return err
	}
	// Mail-Client: liest direkt vom IMAP-Server und sendet über SMTP; die Postfächer und ihre
	// Zugangsdaten bleiben im Modul files, gemeinsam mit dem Abruf in den Eingang.
	mailModule := mail.New(db, log)
	mailModule.SetAccounts(filesModule)
	// Neue Mails sofort: IDLE-Verbindungen hält die Ablage (Kennwörter bleiben dort), Änderungen
	// im Posteingang gehen an den Mail-Client.
	mailModule.SetIdle(filesModule)
	// Zahl am Symbol der installierten App: jede Push-Nachricht bringt die ungelesenen Mails aus
	// dem Zwischenspeicher mit (nie über IMAP, das würde den Versand verzögern).
	pushService.SetBadge(func(ctx context.Context, userID int64) (int, bool) {
		return users.AppBadgeCount(ctx, userID, mailModule.CachedUnread)
	})
	filesModule.SetMailChangeHook(mailModule.MailChanged)
	// Schreiben (Etappe 2): Anhänge aus der Ablage über deren Rechte, hochgeladene Anhänge in
	// einem eigenen Zwischenordner, den ein Job nach 24 Stunden leert.
	mailModule.SetLibrary(filesModule)
	mailModule.SetUploadDir(filepath.Join(cfg.DataDir, "tmp", "mail"))
	for _, j := range mailModule.Jobs() {
		if err := sched.Add(j); err != nil {
			return err
		}
	}
	if err := reg.Add(mailModule); err != nil {
		return err
	}
	if err := reg.Add(watchModule); err != nil {
		return err
	}
	if err := reg.Add(backupModule); err != nil {
		return err
	}
	if err := reg.Add(deployModule); err != nil {
		return err
	}
	systemModule := system.New(sched, version)
	// Systemkachel der Übersicht: Platz der Datenablage und der eingebundenen Bereiche.
	systemModule.SetHealth(db, func(ctx context.Context) ([]system.Volume, error) {
		vols, err := filesModule.Volumes(ctx)
		out := make([]system.Volume, len(vols))
		for i, v := range vols {
			out[i] = system.Volume{AreaID: v.AreaID, Name: v.Name, Dir: v.Dir}
		}
		return out, err
	})
	systemModule.SetNotifier(notifications.CreateForAdmins)
	for _, j := range systemModule.Jobs() {
		if err := sched.Add(j); err != nil {
			return err
		}
	}
	if err := reg.Add(systemModule); err != nil {
		return err
	}
	// Einstellungen der Installation (internal/settings): Mindestlänge der Kennwörter für die
	// Kontenverwaltung, die Wege des Dialogs im Server, die Seite als Modul "settings".
	installSettings := settings.New(db)
	accountsModule := accounts.New(users, auth.NewGroups(db), log)
	accountsModule.SetUserFiles(filesModule)
	accountsModule.SetNotifier(notifications.CreateForAdmins)
	accountsModule.SetPasswordPolicy(func(ctx context.Context) int {
		return installSettings.IntValue(ctx, settings.MinPasswordLength)
	})
	accountsModule.SetDefaultSections(installSettings.NewAccountDisabledSections)
	if err := reg.Add(accountsModule); err != nil {
		return err
	}
	if err := reg.Add(settingspage.New()); err != nil {
		return err
	}

	// CardDAV und CalDAV (internal/dav): Anmeldung nur mit App-Kennwort, Sperre nach
	// Fehlversuchen über denselben Limiter wie die Anmeldung (eigener Schlüssel "dav:").
	// Kontakte und Kalender melden ihre Backends hier an (docs/dav-api.md).
	limiter := auth.NewLimiter(10, 15*time.Minute)
	appPasswords := auth.NewAppPasswords(db)
	davServer := dav.New(dav.Options{
		Users:        users,
		AppPasswords: appPasswords,
		Limiter:      limiter,
		TOTPRequired: func(ctx context.Context, u auth.User) bool {
			return u.TOTPRequired() || (!u.TOTPEnabled && installSettings.BoolValue(ctx, settings.TOTPForAll))
		},
		Log: log,
	})
	contactsModule := contacts.New(db, log)
	davServer.SetCardDAV(contacts.NewCardDAV(contactsModule))
	if err := reg.Add(contactsModule); err != nil {
		return err
	}
	// Kalender: CalDAV über dieselbe Grundlage, Erinnerungen über Glocke und Push, Verweise auf
	// Dokumente über die Prüfungen der Ablage, Geburtstage aus den Kontakten.
	calendarModule := calendar.New(db, log)
	calendarModule.SetNotifier(notifications)
	calendarModule.SetSecrets(secretBox)
	calendarModule.SetDocuments(filesModule)
	calendarModule.SetBirthdays(func(ctx context.Context, userID int64, from, to time.Time) ([]calendar.Birthday, error) {
		list, err := contactsModule.Birthdays(ctx, userID, from, to)
		out := make([]calendar.Birthday, 0, len(list))
		for _, b := range list {
			out = append(out, calendar.Birthday{ContactID: strconv.FormatInt(b.ContactID, 10), Name: b.Name, Kind: b.Kind, Month: b.Month, Day: b.Day, Year: b.Year})
		}
		return out, err
	})
	davServer.SetCalDAV(calendar.NewCalDAV(calendarModule))
	// Querverbindungen des Mail-Clients (Etappe 3): Anhänge und Mails in die Ablage, Kontakte
	// als Adressbuch, Einladungen zu Terminen in beide Richtungen.
	mailModule.SetFiling(filesModule)
	mailModule.SetContacts(contactsModule)
	mailModule.SetCalendar(calendarModule)
	calendarModule.SetInviter(mailModule)
	for _, j := range calendarModule.Jobs() {
		if err := sched.Add(j); err != nil {
			return err
		}
	}
	if err := reg.Add(calendarModule); err != nil {
		return err
	}

	// Einkaufsliste: Haushalte, Listen und Artikel, Bilder unter data/shopping. Barcodes schlägt nur
	// der Server nach, abschaltbar für die Installation und je Haushalt.
	shoppingModule := shopping.New(db, cfg.DataDir, log)
	shoppingModule.SetNotifier(notifications)
	shoppingModule.SetVersion(version)
	shoppingModule.SetLookup(func(ctx context.Context) bool { return installSettings.BoolValue(ctx, settings.ShoppingLookup) })
	for _, j := range shoppingModule.Jobs() {
		if err := sched.Add(j); err != nil {
			return err
		}
	}
	if err := reg.Add(shoppingModule); err != nil {
		return err
	}

	// Passwort-Tresor (jedes Konto für sich, Teilen nur lesend): verschlüsselt wird nur im
	// Browser, der Server prüft Kennwort und zweiten Faktor mit derselben Sperre wie die
	// Anmeldung. Hängt nicht an secret.key.
	vaultModule := vault.New(db, log)
	vaultModule.SetAuth(users, limiter)
	vaultModule.SetStorage(cfg.DataDir, func(ctx context.Context) int {
		return installSettings.IntValue(ctx, settings.MaxUploadMB)
	})
	for _, j := range vaultModule.Jobs() {
		if err := sched.Add(j); err != nil {
			return err
		}
	}
	accountsModule.SetVaultUsers(vaultModule.VaultUsers)
	accountsModule.SetVaultReset(vaultModule.ResetVault)
	vaultModule.SetNotify(notifications)
	if err := reg.Add(vaultModule); err != nil {
		return err
	}

	// Plugins (internal/plugins): gekoppelte Plugins laufen als eigene Container; ohne sie ist
	// die Liste leer und der Job tut nichts. Kein Plugin darf die ID eines Moduls tragen.
	var reserved []string
	for _, m := range reg.All() {
		reserved = append(reserved, m.Info().ID)
	}
	pluginManager := plugins.New(plugins.Options{
		DB: db, Secrets: secretBox, Notify: notifications, Users: users, Log: log,
		CoreVersion: version, Reserved: reserved,
		Busy: func() string {
			if backupModule.Running() {
				return "backup"
			}
			return ""
		},
	})
	if err := pluginManager.Load(context.Background()); err != nil {
		return fmt.Errorf("plugins: %w", err)
	}
	// Jeder Hinweis geht als Mitteilung der App und an die Dienste, die sich das Konto eingerichtet
	// hat (ntfy, Telegram usw.), je Ziel mit eigener Auswahl der Ereignisse.
	loadAccount := func(ctx context.Context, id int64) (alerts.Account, error) {
		u, err := users.ByID(ctx, id)
		return alertAccount(u), err
	}
	alertService := alerts.New(alerts.Options{
		DB: db, Secrets: secretBox, Log: log, Sender: alerts.NewApprise(os.Getenv),
		Account: loadAccount,
		Push:    pushService.OnNotification,
		Text: func(ctx context.Context, lang, kind, title, body, link string) alerts.Message {
			if lang == "" {
				lang = installSettings.Value(ctx, settings.DefaultLanguage)
			}
			m := push.MessageFor(lang, kind, title, body, link)
			return alerts.Message{Title: m.Title, Body: m.Body, Link: m.Link}
		},
		PublicURL:     func(ctx context.Context) string { return installSettings.Value(ctx, settings.PublicURL) },
		Name:          func(ctx context.Context) string { return installSettings.Value(ctx, settings.InstanceName) },
		PrivateForAll: func(ctx context.Context) bool { return installSettings.BoolValue(ctx, settings.AlertsPrivate) },
		PluginEvents: func() []alerts.Event {
			var out []alerts.Event
			for _, e := range pluginManager.NoteEvents() {
				out = append(out, alerts.Event{Key: e.Key, Group: "plugin:" + e.Plugin, Name: e.Name, Label: e.Label, Level: e.Level, Admin: e.Admin})
			}
			return out
		},
	})
	defer alertService.Close()
	notifications.SetHook(alertService.OnNotification)
	// Gescheiterte Hintergrund-Jobs, je Ausfall einmal.
	sched.SetFailureHook(func(job, message string) {
		if err := notifications.CreateForAdmins(context.Background(), "job_failed", job, shorten(message, 300), "/m/system"); err != nil {
			log.Warn("notify failed job", "job", job, "error", err)
		}
	})
	if err := sched.Add(jobs.Job{
		Name:     "plugins",
		Interval: time.Minute,
		Quiet:    true,
		Run: func(ctx context.Context) (string, error) {
			pluginManager.PruneAudit(ctx)
			return pluginManager.Tick(ctx)
		},
	}); err != nil {
		return err
	}

	static, err := web.Dist()
	if err != nil {
		return err
	}

	srv := server.New(server.Options{
		Users:         users,
		Sessions:      sessions,
		Limiter:       limiter,
		Modules:       reg,
		Notify:        notifications,
		Push:          pushService,
		Settings:      installSettings,
		Static:        static,
		Version:       version,
		Build:         build,
		SecureCookies: cfg.SecureCookies,
		TrustProxy:    cfg.TrustProxy,
		Log:           log,
		Diag:          diagnostics,
		DAV:           davServer.Handler(),
		AppPasswords:  appPasswords,
		// Lesezeichen-Abgleich mit Floccus über die Linkwarden-Schnittstelle unter /linkwarden/.
		Linkwarden: bookmarksModule.LinkwardenRoutes(),
		Vault:      vaultModule,
		Plugins:    pluginManager,
		Alerts: alertService.Handler(func(r *http.Request) (alerts.Account, bool) {
			u, ok := auth.UserFrom(r.Context())
			return alertAccount(u), ok
		}),
	})

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	diagnostics.Start(ctx)
	diagnostics.WatchSignal(ctx)
	sched.Start(ctx)
	filesModule.Start(ctx)
	mailModule.Start(ctx)
	backupModule.Start(ctx)
	deployModule.Start(ctx)
	watchModule.Start(ctx)
	musicModule.Start(ctx)

	httpSrv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() { errCh <- httpSrv.ListenAndServe() }()
	// Datenverzeichnis absolut, damit die Meldung nicht nur "./data" sagt.
	dataAbs := cfg.DataDir
	if a, err := filepath.Abs(dataAbs); err == nil {
		dataAbs = a
	}
	log.Info("FerrumNix started", "version", version, "listen", cfg.Listen, "data", dataAbs)

	select {
	case err := <-errCh:
		if !errors.Is(err, http.ErrServerClosed) {
			stop()
			sched.Wait()
			filesModule.WaitOps()
			filesModule.WaitMailIdle()
			mailModule.Wait()
			backupModule.Wait()
			deployModule.Wait()
			watchModule.Wait()
			musicModule.Wait()
			lyrionModule.Wait()
			return err
		}
	case <-ctx.Done():
	}

	log.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err = httpSrv.Shutdown(shutdownCtx)
	stop()
	sched.Wait()
	// Kopieren, Verschieben und Löschen im Hintergrund brechen ab; ein halb kopierter Eintrag
	// wird zurückgenommen.
	filesModule.WaitOps()
	// IDLE-Verbindungen zu den Postfächern schließen, angestoßene Abrufe brechen ab.
	filesModule.WaitMailIdle()
	// Vorausladungen neuer Mails brechen ab.
	mailModule.Wait()
	// Laufende Sicherungen haben mit stop() ein SIGINT bekommen; warten, bis Borg beendet ist
	// (höchstens 30 Sekunden je Aufruf, dann hart).
	backupModule.Wait()
	// Laufende Übertragungen auf Server bekommen ebenso ein SIGINT.
	deployModule.Wait()
	// Laufende Prüfungen und Downloads brechen mit stop() ab; halbe Dateien bleiben nur im
	// internen Ordner und werden dort entfernt.
	watchModule.Wait()
	// Spiegelungen von Lyrion-Favoriten brechen ab; geschriebene Dateien bleiben gemerkt.
	lyrionModule.Wait()
	// Laufende Umwandlungen der Musik brechen ab; Zwischendateien bleiben nur im internen Ordner.
	musicModule.Wait()
	// Hinweise der letzten Jobs noch als Push hinausschicken (jeder Versand hat ein Zeitlimit).
	pushService.Wait()
	return err
}

// alertAccount ist ein Konto, wie internal/alerts es braucht.
func alertAccount(u auth.User) alerts.Account {
	return alerts.Account{ID: u.ID, Created: u.CreatedAt.Unix(), IsAdmin: u.IsAdmin, SectionOn: u.SectionOn, Language: u.Language}
}

// shorten kürzt auf höchstens n Zeichen.
func shorten(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "..."
	}
	return s
}
