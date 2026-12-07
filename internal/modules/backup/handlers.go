package backup

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
)

func (m *Module) routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /overview", m.handleOverview)

	mux.HandleFunc("GET /keys", m.handleKeys)
	mux.HandleFunc("POST /keys", m.handleKeyCreate)
	mux.HandleFunc("POST /keys/import", m.handleKeyImport)
	mux.HandleFunc("DELETE /keys/{id}", m.handleKeyDelete)

	mux.HandleFunc("GET /repositories", m.handleRepos)
	mux.HandleFunc("POST /repositories", m.handleRepoCreate)
	mux.HandleFunc("POST /repositories/test", m.handleRepoTest)
	mux.HandleFunc("PUT /repositories/{id}", m.handleRepoUpdate)
	mux.HandleFunc("DELETE /repositories/{id}", m.handleRepoDelete)
	mux.HandleFunc("POST /repositories/{id}/check", m.handleRepoCheck)
	mux.HandleFunc("POST /repositories/{id}/verify", m.handleRepoVerify)
	mux.HandleFunc("GET /repositories/{id}/keyexport", m.handleKeyExport)
	mux.HandleFunc("GET /repositories/{id}/archives", m.handleArchives)
	mux.HandleFunc("GET /repositories/{id}/archives/{name}/list", m.handleArchiveList)
	mux.HandleFunc("DELETE /repositories/{id}/archives/{name}", m.handleArchiveDelete)
	mux.HandleFunc("POST /repositories/{id}/archives/{name}/restore", m.handleRestore)
	mux.HandleFunc("POST /repositories/{id}/diff", m.handleDiffStart)
	mux.HandleFunc("GET /diffs/{id}", m.handleDiff)
	mux.HandleFunc("POST /diffs/{id}/cancel", m.handleDiffCancel)
	mux.HandleFunc("GET /diffs/{id}/entries", m.handleDiffEntries)
	mux.HandleFunc("GET /diffs/{id}/tree", m.handleDiffTree)

	mux.HandleFunc("GET /plans", m.handlePlans)
	mux.HandleFunc("POST /plans", m.handlePlanCreate)
	mux.HandleFunc("POST /plans/preview", m.handlePlanPreviewBody)
	mux.HandleFunc("GET /source-path", m.handleSourcePath)
	mux.HandleFunc("GET /fs/list", m.handleFSList)
	mux.HandleFunc("PUT /plans/{id}", m.handlePlanUpdate)
	mux.HandleFunc("DELETE /plans/{id}", m.handlePlanDelete)
	mux.HandleFunc("POST /plans/{id}/preview", m.handlePlanPreview)
	mux.HandleFunc("POST /plans/{id}/run", m.handlePlanRun)
	mux.HandleFunc("POST /plans/{id}/check", m.handlePlanCheck)
	mux.HandleFunc("POST /plans/{id}/testrestore", m.handlePlanTestRestore)

	mux.HandleFunc("GET /runs", m.handleRuns)
	mux.HandleFunc("GET /runs/{id}", m.handleRun)
	mux.HandleFunc("POST /runs/{id}/cancel", m.handleRunCancel)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

// fail schreibt einen Fehler. Unbekannte Fehler werden protokolliert und als "internal"
// gemeldet; Fehler der Ablage (Wiederherstellung) übersetzt deren eigene Abbildung.
func (m *Module) fail(w http.ResponseWriter, err error) {
	var ae apiError
	if errors.As(err, &ae) {
		body := map[string]string{"error": ae.code}
		if ae.message != "" {
			body["message"] = ae.message
		}
		writeJSON(w, ae.status, body)
		return
	}
	if m.restoreError != nil {
		if status, code, ok := m.restoreError(err); ok {
			writeJSON(w, status, map[string]string{"error": code})
			return
		}
	}
	m.log.Error("backup", "error", err)
	writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal"})
}

// readBody liest JSON. Unbekannte Felder sind erlaubt: die Oberfläche darf ein gelesenes
// Objekt samt Nur-Lese-Feldern zurückschicken.
func readBody(w http.ResponseWriter, r *http.Request, v any) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	if err := dec.Decode(v); err != nil {
		return badRequest("bad_request")
	}
	return nil
}

func pathID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, errNotFound
	}
	return id, nil
}

// --- Übersicht ---

func (m *Module) handleOverview(w http.ResponseWriter, r *http.Request) {
	plans, err := m.listPlans(r.Context())
	if err != nil {
		m.fail(w, err)
		return
	}
	repos, err := m.listRepos(r.Context())
	if err != nil {
		m.fail(w, err)
		return
	}
	runs, err := m.listRuns(r.Context(), 0, 20)
	if err != nil {
		m.fail(w, err)
		return
	}
	version, found := m.borgVersion(r.Context())
	// selfProtected: ein eingeschalteter Plan sichert FerrumNix selbst (samt secret.key);
	// secretKeyFile: der Schlüssel liegt als Datei im Datenverzeichnis und kommt damit in die
	// Sicherung; dataDir: das Datenverzeichnis, wie es Borg sieht.
	writeJSON(w, http.StatusOK, map[string]any{
		"plans": plans, "repositories": repos, "recentRuns": runs, "borgVersion": version, "borgFound": found,
		"selfProtected": m.selfProtected(plans), "secretKeyFile": m.secretKeyFile(), "dataDir": m.dataDir(),
	})
}

// --- SSH-Schlüssel ---

func (m *Module) handleKeys(w http.ResponseWriter, r *http.Request) {
	keys, err := m.listKeys(r.Context())
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, keys)
}

func (m *Module) handleKeyCreate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, err)
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if !validText(req.Name, 200) {
		m.fail(w, badRequest("invalid_name"))
		return
	}
	priv, pub, fp, err := generateKey("ferrumnix-" + req.Name)
	if err != nil {
		m.fail(w, err)
		return
	}
	k, err := m.insertKey(r.Context(), req.Name, priv, pub, fp)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, k)
}

func (m *Module) handleKeyImport(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name       string `json:"name"`
		PrivateKey string `json:"privateKey"`
	}
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, err)
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if !validText(req.Name, 200) {
		m.fail(w, badRequest("invalid_name"))
		return
	}
	priv, pub, fp, err := importKey(req.PrivateKey, "ferrumnix-"+req.Name)
	if err != nil {
		m.fail(w, err)
		return
	}
	k, err := m.insertKey(r.Context(), req.Name, priv, pub, fp)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, k)
}

func (m *Module) handleKeyDelete(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err == nil {
		err = m.deleteKey(r.Context(), id)
	}
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// --- Repositorys ---

func (m *Module) handleRepos(w http.ResponseWriter, r *http.Request) {
	repos, err := m.listRepos(r.Context())
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, repos)
}

// handleRepoCreate bindet ein vorhandenes Repository ein (borg info) oder legt eines an
// (borg init). Eingetragen wird nur, was Borg bestätigt hat.
func (m *Module) handleRepoCreate(w http.ResponseWriter, r *http.Request) {
	var in repoInput
	if err := readBody(w, r, &in); err != nil {
		m.fail(w, err)
		return
	}
	if err := m.normalizeRepoInput(r.Context(), &in); err != nil {
		m.fail(w, err)
		return
	}
	if in.Init {
		if in.Encryption == "" {
			in.Encryption = defaultEncryption
		}
		if !encryptions[in.Encryption] {
			m.fail(w, badRequest("invalid_encryption"))
			return
		}
		if in.Encryption != "none" && in.Passphrase == "" {
			m.fail(w, badRequest("invalid_passphrase"))
			return
		}
	} else {
		in.Encryption = ""
	}
	if _, ok, err := m.repoByURL(r.Context(), in.URL); err != nil || ok {
		if err == nil {
			err = errExists
		}
		m.fail(w, err)
		return
	}
	sealed, err := m.seal(purposePassphrase, in.Passphrase)
	if err != nil {
		m.fail(w, err)
		return
	}
	kh, cleanup, err := m.tempKnownHosts()
	if err != nil {
		m.fail(w, err)
		return
	}
	defer cleanup()
	acc, err := m.buildAccess(r.Context(), in.Kind, in.URL, sealed, in.SSHKeyID, kh)
	if err != nil {
		m.fail(w, err)
		return
	}
	unlock, ok := m.tryLockRepo(in.URL)
	if !ok {
		m.fail(w, errBusy)
		return
	}
	defer unlock()
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	var res borgResult
	if in.Init {
		res, err = m.borg(ctx, acc, borgOpts{}, "init", "--log-json", "--encryption="+in.Encryption, "--make-parent-dirs", in.URL)
	} else {
		res, err = m.borg(ctx, acc, borgOpts{}, "info", "--log-json", "--json", in.URL)
	}
	if err != nil {
		m.fail(w, apiError{status: 502, code: "borg_failed", message: errText(err)})
		return
	}
	if res.rc >= 2 {
		code := "borg_failed"
		if !in.Init && res.hasMsgID("Repository.DoesNotExist") {
			code = "repository_missing"
		}
		// "Neu anlegen" auf ein vorhandenes Repository: dann ist "Vorhandenes einbinden" gemeint.
		if in.Init && res.hasMsgID("Repository.AlreadyExists") {
			code = "repository_exists"
		}
		m.fail(w, apiError{status: 400, code: code, message: res.message()})
		return
	}
	id, err := m.insertRepo(r.Context(), in, 0, sealed)
	if err != nil {
		m.fail(w, err)
		return
	}
	// Den beim ersten Verbinden gemerkten Host-Schlüssel dem Repository zuordnen.
	if in.Kind == "ssh" {
		final := m.knownHostsFor(id)
		os.MkdirAll(dirOf(final), 0o700)
		if err := os.Rename(kh, final); err != nil {
			m.log.Warn("backup: keep known_hosts", "error", err)
		}
		acc.knownHosts = final
	}
	m.refreshRepo(ctx, id, acc)
	repo, err := m.getRepo(r.Context(), id)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, repo)
}

func dirOf(p string) string {
	if i := strings.LastIndexByte(p, '/'); i > 0 {
		return p[:i]
	}
	return "."
}

func (m *Module) handleRepoUpdate(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	old, err := m.getRepo(r.Context(), id)
	if err != nil {
		m.fail(w, err)
		return
	}
	var in repoInput
	if err := readBody(w, r, &in); err != nil {
		m.fail(w, err)
		return
	}
	if err := m.normalizeRepoInput(r.Context(), &in); err != nil {
		m.fail(w, err)
		return
	}
	if in.URL != old.URL {
		if _, ok, err := m.repoByURL(r.Context(), in.URL); err != nil || ok {
			if err == nil {
				err = errExists
			}
			m.fail(w, err)
			return
		}
	}
	sealed, err := m.seal(purposePassphrase, in.Passphrase)
	if err != nil {
		m.fail(w, err)
		return
	}
	defaults, err := defaultsJSON(in.Defaults)
	if err != nil {
		m.fail(w, err)
		return
	}
	if _, err := m.db.ExecContext(r.Context(), `UPDATE backup_repositories SET name = ?, kind = ?, url = ?, ssh_key_id = ?,
		passphrase = CASE WHEN ? != '' THEN ? ELSE passphrase END,
		plan_defaults = CASE WHEN ? THEN ? ELSE plan_defaults END WHERE id = ?`,
		in.Name, in.Kind, in.URL, nullID(in.SSHKeyID), sealed, sealed, in.Defaults != nil, defaults, id); err != nil {
		m.fail(w, err)
		return
	}
	// Andere Adresse: der Zwischenspeicher gehört zur alten.
	if in.URL != old.URL {
		m.dropRepoCache(old.URL)
	}
	// Anderer Rechner oder Port: der gemerkte Host-Schlüssel gilt nicht mehr.
	if hostOf(old.Kind, old.URL) != hostOf(in.Kind, in.URL) {
		os.Remove(m.knownHostsFor(id))
		m.db.ExecContext(r.Context(), "UPDATE backup_repositories SET host_key_fingerprint = '' WHERE id = ?", id)
	}
	repo, err := m.getRepo(r.Context(), id)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, repo)
}

func (m *Module) handleRepoDelete(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	repo, err := m.getRepo(r.Context(), id)
	if err != nil {
		m.fail(w, err)
		return
	}
	var n int
	if err := m.db.QueryRowContext(r.Context(), "SELECT COUNT(*) FROM backup_plans WHERE repository_id = ?", id).Scan(&n); err != nil {
		m.fail(w, err)
		return
	}
	if n > 0 {
		m.fail(w, errInUse)
		return
	}
	unlock, ok := m.tryLockRepo(repo.URL)
	if !ok {
		m.fail(w, errBusy)
		return
	}
	defer unlock()
	if _, err := m.db.ExecContext(r.Context(), "DELETE FROM backup_repositories WHERE id = ?", id); err != nil {
		m.fail(w, err)
		return
	}
	os.Remove(m.knownHostsFor(id))
	m.dropRepoDiffs(id)
	m.dropRepoCache(repo.URL)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// withRepo holt Zugang und Sperre eines Repositorys für einen kurzen Aufruf aus einem Weg.
// Läuft gerade etwas darauf, kommt 409 repository_busy.
func (m *Module) withRepo(w http.ResponseWriter, r *http.Request, fn func(repo Repository, acc access)) {
	id, err := pathID(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	repo, err := m.getRepo(r.Context(), id)
	if err != nil {
		m.fail(w, err)
		return
	}
	acc, err := m.repoAccess(r.Context(), id)
	if err != nil {
		m.fail(w, err)
		return
	}
	unlock, ok := m.tryLockRepo(repo.URL)
	if !ok {
		m.fail(w, errBusy)
		return
	}
	defer unlock()
	fn(repo, acc)
}

func (m *Module) handleRepoCheck(w http.ResponseWriter, r *http.Request) {
	m.withRepo(w, r, func(repo Repository, acc access) {
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Minute)
		defer cancel()
		m.refreshRepo(ctx, repo.ID, acc)
		repo, err := m.getRepo(r.Context(), repo.ID)
		if err != nil {
			m.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, repo)
	})
}

// handleRepoVerify startet borg check für ein Repository; {"full": true} prüft zusätzlich alle
// Daten (--verify-data).
func (m *Module) handleRepoVerify(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	var req struct {
		Full bool `json:"full"`
	}
	if r.ContentLength != 0 {
		if err := readBody(w, r, &req); err != nil {
			m.fail(w, err)
			return
		}
	}
	runID, err := m.startRepoCheck(id, req.Full)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]int64{"runId": runID})
}

// handleRepoTest prüft einen Zugang, ohne etwas zu speichern.
func (m *Module) handleRepoTest(w http.ResponseWriter, r *http.Request) {
	var in repoInput
	if err := readBody(w, r, &in); err != nil {
		m.fail(w, err)
		return
	}
	if in.Name == "" {
		in.Name = "test"
	}
	if err := m.normalizeRepoInput(r.Context(), &in); err != nil {
		m.fail(w, err)
		return
	}
	sealed, err := m.seal(purposePassphrase, in.Passphrase)
	if err != nil {
		m.fail(w, err)
		return
	}
	kh, cleanup, err := m.tempKnownHosts()
	if err != nil {
		m.fail(w, err)
		return
	}
	defer cleanup()
	acc, err := m.buildAccess(r.Context(), in.Kind, in.URL, sealed, in.SSHKeyID, kh)
	if err != nil {
		m.fail(w, err)
		return
	}
	unlock, ok := m.tryLockRepo(in.URL)
	if !ok {
		m.fail(w, errBusy)
		return
	}
	defer unlock()
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	res, err := m.borg(ctx, acc, borgOpts{}, "list", "--log-json", "--json", in.URL)
	out := map[string]any{"ok": false, "message": "", "archives": 0, "hostKeyFingerprint": ""}
	if in.Kind == "ssh" {
		out["hostKeyFingerprint"] = hostFingerprint(kh)
	}
	switch {
	case err != nil:
		out["message"] = errText(err)
	case res.rc >= 2:
		out["message"] = res.message()
		if res.hasMsgID("Repository.DoesNotExist") {
			out["message"] = "repository missing"
		}
	default:
		out["ok"] = true
		out["archives"] = len(parseArchiveList(res.stdout))
	}
	writeJSON(w, http.StatusOK, out)
}

func (m *Module) handleKeyExport(w http.ResponseWriter, r *http.Request) {
	m.withRepo(w, r, func(repo Repository, acc access) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
		defer cancel()
		res, err := m.borg(ctx, acc, borgOpts{}, "key", "export", "--log-json", acc.url)
		if err != nil {
			m.fail(w, apiError{status: 502, code: "borg_failed", message: errText(err)})
			return
		}
		if res.rc >= 2 || len(res.stdout) == 0 {
			m.fail(w, apiError{status: 502, code: "borg_failed", message: res.message()})
			return
		}
		name := strings.Map(func(r rune) rune {
			if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
				return r
			}
			return '_'
		}, repo.Name)
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`-borg-key.txt"`)
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Write(res.stdout)
	})
}

// repoForRequest liest Repository und Zugang eines Wegs ohne Sperre.
func (m *Module) repoForRequest(r *http.Request) (Repository, access, error) {
	id, err := pathID(r)
	if err != nil {
		return Repository{}, access{}, err
	}
	repo, err := m.getRepo(r.Context(), id)
	if err != nil {
		return Repository{}, access{}, err
	}
	acc, err := m.repoAccess(r.Context(), id)
	return repo, acc, err
}

// handleArchives liefert die Archive eines Repositorys, neueste zuerst. Ohne fresh=1 aus dem
// Zwischenspeicher, solange er gilt (listcache.go); läuft gerade ein Aufruf am Repository,
// kommt ein vorhandener Stand mit busy, sonst 409 wie bisher.
func (m *Module) handleArchives(w http.ResponseWriter, r *http.Request) {
	repo, acc, err := m.repoForRequest(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	fresh := r.URL.Query().Get("fresh") == "1"
	reply := func(c archiveCache, cached, busy bool) {
		writeJSON(w, http.StatusOK, map[string]any{"archives": c.Archives, "cachedAt": c.FetchedAt, "cached": cached, "busy": busy})
	}
	if !fresh {
		if c, ok := m.cachedArchives(repo); ok {
			reply(c, true, false)
			return
		}
		// Holt das Vorausladen gerade genau diese Liste, darauf warten statt abzubrechen.
		if done := m.prefetchRunning(repo.URL); done != nil {
			select {
			case <-done:
			case <-r.Context().Done():
				return
			}
			if c, ok := m.cachedArchives(repo); ok {
				reply(c, true, false)
				return
			}
		}
	}
	unlock, ok := m.tryLockRepo(repo.URL)
	if !ok {
		if c, ok := m.cachedArchives(repo); ok {
			reply(c, true, true)
			return
		}
		m.fail(w, errBusy)
		return
	}
	defer unlock()
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Minute)
	defer cancel()
	list, err := m.fetchArchives(ctx, acc)
	if err != nil {
		m.fail(w, err)
		return
	}
	reply(m.storeArchives(repo, list), false, false)
}

// handleArchiveList liefert eine Ebene eines Archivs. Archive ändern sich nie: der Inhalt
// bleibt im Zwischenspeicher, solange die Liste das Archiv nennt.
func (m *Module) handleArchiveList(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !validArchiveName(name) {
		m.fail(w, badRequest("invalid_archive"))
		return
	}
	dir, err := cleanArchivePath(r.URL.Query().Get("path"))
	if err != nil {
		m.fail(w, badRequest("invalid_path"))
		return
	}
	repo, acc, err := m.repoForRequest(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	reply := func(entries []Entry, at int64, cached, busy bool) {
		writeJSON(w, http.StatusOK, map[string]any{"entries": entries, "cachedAt": at, "cached": cached, "busy": busy})
	}
	fresh := r.URL.Query().Get("fresh") == "1"
	if !fresh {
		if es, at, ok := m.cachedArchiveDir(repo, name, dir); ok {
			reply(es, at, true, false)
			return
		}
	}
	unlock, ok := m.tryLockRepo(repo.URL)
	if !ok {
		if es, at, ok := m.cachedArchiveDir(repo, name, dir); ok {
			reply(es, at, true, true)
			return
		}
		m.fail(w, errBusy)
		return
	}
	defer unlock()
	levels, full, err := m.collectArchiveTree(r.Context(), acc, name, dir)
	if err != nil {
		m.fail(w, err)
		return
	}
	at := m.storeArchiveTree(repo, name, dir, levels, full)
	reply(levels[dir], at, false, false)
}

func (m *Module) handleArchiveDelete(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !validArchiveName(name) {
		m.fail(w, badRequest("invalid_archive"))
		return
	}
	m.withRepo(w, r, func(repo Repository, acc access) {
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Minute)
		defer cancel()
		res, err := m.borg(ctx, acc, borgOpts{}, "delete", "--log-json", acc.url+"::"+name)
		if err != nil {
			m.fail(w, apiError{status: 502, code: "borg_failed", message: errText(err)})
			return
		}
		if res.rc >= 2 {
			m.fail(w, apiError{status: 502, code: "borg_failed", message: res.message()})
			return
		}
		// Ein später gleichnamiges Archiv darf keinen alten Vergleich und keinen alten Inhalt erben.
		m.dropRepoDiffs(repo.ID)
		m.dropArchiveContent(repo.URL, name)
		m.refreshRepo(ctx, repo.ID, acc)
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})
}

func (m *Module) handleRestore(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	var req struct {
		Paths []string `json:"paths"`
		Area  int64    `json:"area"`
		Path  string   `json:"path"`
	}
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, err)
		return
	}
	u, ok := auth.UserFrom(r.Context())
	if !ok {
		m.fail(w, errForbidden)
		return
	}
	runID, rel, err := m.startRestore(r.Context(), u, id, r.PathValue("name"), req.Paths, req.Area, req.Path)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"runId": runID, "area": req.Area, "path": rel})
}

// --- Pläne ---

func (m *Module) handlePlans(w http.ResponseWriter, r *http.Request) {
	plans, err := m.listPlans(r.Context())
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, plans)
}

func (m *Module) readPlan(w http.ResponseWriter, r *http.Request) (Plan, error) {
	var p Plan
	if err := readBody(w, r, &p); err != nil {
		return p, err
	}
	if err := normalizePlan(&p); err != nil {
		return p, err
	}
	if err := m.checkPlanRefs(r.Context(), &p); err != nil {
		return p, err
	}
	if p.Selection.Mode == "list" {
		for _, s := range p.Selection.Paths {
			if err := realDir(s); err != nil {
				return p, apiError{status: 400, code: "invalid_source", message: s + ": " + err.Error()}
			}
		}
	} else if err := realDir(p.Selection.Root); err != nil {
		return p, apiError{status: 400, code: "invalid_source", message: p.Selection.Root + ": " + err.Error()}
	}
	return p, nil
}

func (m *Module) handlePlanCreate(w http.ResponseWriter, r *http.Request) {
	p, err := m.readPlan(w, r)
	if err != nil {
		m.fail(w, err)
		return
	}
	p.ID = 0
	if err := m.savePlan(r.Context(), &p); err != nil {
		m.fail(w, err)
		return
	}
	saved, err := m.getPlan(r.Context(), p.ID)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, saved)
}

func (m *Module) handlePlanUpdate(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	if _, err := m.getPlan(r.Context(), id); err != nil {
		m.fail(w, err)
		return
	}
	p, err := m.readPlan(w, r)
	if err != nil {
		m.fail(w, err)
		return
	}
	p.ID = id
	if err := m.savePlan(r.Context(), &p); err != nil {
		m.fail(w, err)
		return
	}
	saved, err := m.getPlan(r.Context(), id)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func (m *Module) handlePlanDelete(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	p, err := m.getPlan(r.Context(), id)
	if err != nil {
		m.fail(w, err)
		return
	}
	if p.Running {
		m.fail(w, errRunning)
		return
	}
	m.db.ExecContext(r.Context(), "DELETE FROM settings WHERE key = ?", catchUpPrefix+strconv.FormatInt(id, 10))
	if _, err := m.db.ExecContext(r.Context(), "DELETE FROM backup_plans WHERE id = ?", id); err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

type previewFolder struct {
	Path          string `json:"path"`
	RepositoryURL string `json:"repositoryUrl"`
}

// preview zeigt, welche Ordner die Auswahl heute findet und wohin sie gehen.
func (m *Module) preview(r *http.Request, p Plan) (map[string]any, error) {
	folders, warnings, err := collectFolders(p.Selection)
	if err != nil {
		return nil, apiError{status: 400, code: "invalid_source", message: err.Error()}
	}
	out := []previewFolder{}
	if p.Selection.FerrumNix && !m.hasSelf(folders) {
		folders = append(folders, m.dataDir())
	}
	if p.Mode == "single" {
		repo, err := m.getRepo(r.Context(), p.RepositoryID)
		if err != nil {
			return nil, badRequest("invalid_repository")
		}
		for _, f := range folders {
			out = append(out, previewFolder{Path: f, RepositoryURL: repo.URL})
		}
	} else {
		seen := map[string]bool{}
		for _, f := range folders {
			name := baseName(f)
			if f == m.dataDir() {
				name = "ferrumnix"
			}
			if seen[name] {
				warnings = append(warnings, "duplicate folder name "+f)
			}
			if !validFolderRepoName(name) {
				warnings = append(warnings, "unusable folder name "+f)
			}
			seen[name] = true
			out = append(out, previewFolder{Path: f, RepositoryURL: p.Base.URL + "/" + name})
		}
	}
	if warnings == nil {
		warnings = []string{}
	}
	return map[string]any{"folders": out, "warnings": warnings}, nil
}

func baseName(p string) string {
	if i := strings.LastIndexByte(p, '/'); i >= 0 {
		return p[i+1:]
	}
	return p
}

func (m *Module) handlePlanPreview(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	p, err := m.getPlan(r.Context(), id)
	if err != nil {
		m.fail(w, err)
		return
	}
	out, err := m.preview(r, p)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// handlePlanPreviewBody: Vorschau für einen noch nicht gespeicherten Plan.
func (m *Module) handlePlanPreviewBody(w http.ResponseWriter, r *http.Request) {
	var p Plan
	if err := readBody(w, r, &p); err != nil {
		m.fail(w, err)
		return
	}
	if err := normalizePlan(&p); err != nil {
		m.fail(w, err)
		return
	}
	out, err := m.preview(r, p)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (m *Module) handlePlanRun(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	runID, err := m.startPlanRun(id, false)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]int64{"runId": runID})
}

// handlePlanCheck prüft alle Repositorys eines Plans mit borg check (auf Wunsch mit allen Daten).
func (m *Module) handlePlanCheck(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	var req struct {
		Full bool `json:"full"`
	}
	if r.ContentLength != 0 {
		if err := readBody(w, r, &req); err != nil {
			m.fail(w, err)
			return
		}
	}
	runID, err := m.startPlanCheck(id, req.Full)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]int64{"runId": runID})
}

// handlePlanTestRestore startet eine Probe-Wiederherstellung.
func (m *Module) handlePlanTestRestore(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	runID, err := m.startTestRestore(id)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]int64{"runId": runID})
}

// --- Läufe ---

func (m *Module) handleRuns(w http.ResponseWriter, r *http.Request) {
	planID, _ := strconv.ParseInt(r.URL.Query().Get("planId"), 10, 64)
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	runs, err := m.listRuns(r.Context(), planID, limit)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, runs)
}

func (m *Module) handleRun(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	run, err := m.getRun(r.Context(), id)
	if err != nil {
		m.fail(w, err)
		return
	}
	log, err := m.runLog(r.Context(), id)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Run
		Log []LogLine `json:"log"`
	}{run, log})
}

func (m *Module) handleRunCancel(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err == nil {
		err = m.cancelRun(id)
	}
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleSourcePath übersetzt einen Ordner der Ablage (area, path) in den Pfad auf dem Server,
// damit ein Plan ihn als Quelle nehmen kann, ohne dass man den Pfad kennen muss.
func (m *Module) handleSourcePath(w http.ResponseWriter, r *http.Request) {
	u, ok := auth.UserFrom(r.Context())
	if !ok {
		m.fail(w, errForbidden)
		return
	}
	area, err := strconv.ParseInt(r.URL.Query().Get("area"), 10, 64)
	if err != nil || area <= 0 {
		m.fail(w, badRequest("bad_request"))
		return
	}
	abs, err := m.restorer.AbsDirFor(r.Context(), u, area, r.URL.Query().Get("path"))
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"path": abs})
}
