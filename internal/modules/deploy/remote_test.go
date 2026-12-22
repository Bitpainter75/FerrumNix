package deploy

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/modules/files"
)

// Tests der Verbindungen mit einem SSH-Server im Test (golang.org/x/crypto/ssh mit dem
// SFTP-Server von pkg/sftp auf einem Ordner der Platte) und einer Ersatz-Ablage auf einem
// zweiten Ordner. ssh-keyscan kommt aus dem Fake des Pakets (Regel mit dem Host-Schlüssel).

type sshServer struct {
	t      *testing.T
	ln     net.Listener
	port   int
	hostFP string
	hostLn string
	user   string
	pass   string
	pub    ssh.PublicKey
	wg     sync.WaitGroup
}

func newHostKey(t *testing.T) ssh.Signer {
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	s, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// startSSH startet den Server; port 0 heißt frei gewählt.
func startSSH(t *testing.T, host ssh.Signer, clientPub ssh.PublicKey, port int) *sshServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		t.Fatal(err)
	}
	s := &sshServer{t: t, ln: ln, port: ln.Addr().(*net.TCPAddr).Port, user: "web", pass: "geheim", pub: clientPub}
	s.hostFP = ssh.FingerprintSHA256(host.PublicKey())
	s.hostLn = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(host.PublicKey())))
	cfg := &ssh.ServerConfig{
		PasswordCallback: func(c ssh.ConnMetadata, p []byte) (*ssh.Permissions, error) {
			if c.User() == s.user && string(p) == s.pass {
				return nil, nil
			}
			return nil, errors.New("denied")
		},
		PublicKeyCallback: func(c ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
			if c.User() == s.user && s.pub != nil && string(k.Marshal()) == string(s.pub.Marshal()) {
				return nil, nil
			}
			return nil, errors.New("denied")
		},
	}
	cfg.AddHostKey(host)
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			s.wg.Add(1)
			go func() {
				defer s.wg.Done()
				s.serve(c, cfg)
			}()
		}
	}()
	t.Cleanup(s.stop)
	return s
}

func (s *sshServer) stop() {
	s.ln.Close()
}

func (s *sshServer) serve(c net.Conn, cfg *ssh.ServerConfig) {
	defer c.Close()
	_, chans, reqs, err := ssh.NewServerConn(c, cfg)
	if err != nil {
		return
	}
	go ssh.DiscardRequests(reqs)
	for nc := range chans {
		if nc.ChannelType() != "session" {
			nc.Reject(ssh.UnknownChannelType, "")
			continue
		}
		ch, in, err := nc.Accept()
		if err != nil {
			return
		}
		go func() {
			for req := range in {
				ok := req.Type == "subsystem" && len(req.Payload) > 4 && string(req.Payload[4:]) == "sftp"
				req.Reply(ok, nil)
				if ok {
					srv, err := sftp.NewServer(ch)
					if err == nil {
						srv.Serve()
						srv.Close()
					}
					ch.Close()
					return
				}
			}
		}()
	}
}

// realKeys liefert einen echten privaten Schlüssel für die Anmeldung (id 1).
type realKeys struct{ pem string }

func (k realKeys) SSHPrivateKey(_ context.Context, id int64) (string, error) {
	if id != 1 {
		return "", errors.New("invalid_ssh_key")
	}
	return k.pem, nil
}
func (realKeys) SSHKeyExists(_ context.Context, id int64) (bool, error) { return id == 1, nil }

// fakeSealer "verschlüsselt" mit einem Präfix.
type fakeSealer struct{}

func (fakeSealer) Seal(p, s string) (string, error) { return "sealed:" + p + ":" + s, nil }
func (fakeSealer) Open(p, s string) (string, error) {
	pre := "sealed:" + p + ":"
	if !strings.HasPrefix(s, pre) {
		return "", errors.New("bad")
	}
	return s[len(pre):], nil
}

// fakeLocal ist eine Ablage auf einem Ordner: ein Bereich (1), alle Rechte, Papierkorb in .trash.
type fakeLocal struct {
	root     string
	readOnly bool
	onWrite  func(name string) // nach dem Lesen, vor dem Schreiben
}

func (l *fakeLocal) abs(p string) string { return filepath.Join(l.root, filepath.FromSlash(p)) }

func (l *fakeLocal) StatAs(_ context.Context, _ auth.User, area int64, p string) (files.LocalEntry, error) {
	if area != 1 {
		return files.LocalEntry{}, fs.ErrNotExist
	}
	st, err := os.Lstat(l.abs(p))
	if err != nil {
		return files.LocalEntry{}, err
	}
	return files.LocalEntry{Name: path.Base(p), Path: p, IsDir: st.IsDir(), Size: st.Size(), Mtime: st.ModTime().Unix()}, nil
}

func (l *fakeLocal) OpenFileAs(_ context.Context, _ auth.User, _ int64, p string) (*os.File, os.FileInfo, error) {
	f, err := os.Open(l.abs(p))
	if err != nil {
		return nil, nil, err
	}
	st, _ := f.Stat()
	return f, st, nil
}

func (l *fakeLocal) ListTreeAllAs(_ context.Context, _ auth.User, _ int64, dir string, _ int) ([]files.TreeFile, error) {
	base := l.abs(dir)
	out := []files.TreeFile{}
	err := filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == base {
			return err
		}
		rel, _ := filepath.Rel(base, p)
		info, _ := d.Info()
		out = append(out, files.TreeFile{Path: filepath.ToSlash(rel), Dir: d.IsDir(), Size: info.Size(), Mtime: info.ModTime().Unix()})
		return nil
	})
	return out, err
}

func (l *fakeLocal) MkdirAs(_ context.Context, _ auth.User, _ int64, dir, name string, unique bool) (string, error) {
	if l.readOnly {
		return "", fs.ErrPermission
	}
	if unique {
		name = uniqueRemoteName(name, func(n string) bool { _, err := os.Lstat(l.abs(joinLocal(dir, n))); return err == nil })
	}
	p := joinLocal(dir, name)
	return p, os.Mkdir(l.abs(p), 0o755)
}

func (l *fakeLocal) WriteFileResolved(_ context.Context, _ auth.User, _ int64, dir, name string, r io.Reader, mode, newName string) (string, error) {
	if l.readOnly {
		return "", fs.ErrPermission
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return "", err
	}
	if l.onWrite != nil {
		l.onWrite(name)
	}
	p := joinLocal(dir, name)
	_, statErr := os.Lstat(l.abs(p))
	if statErr == nil {
		switch mode {
		case "skip":
			return "", files.ErrSkipped
		case "replace":
			os.RemoveAll(l.abs(p))
		case "rename":
			p = joinLocal(dir, newName)
			if _, err := os.Lstat(l.abs(p)); err == nil {
				return "", fs.ErrExist
			}
		default:
			p = joinLocal(dir, uniqueRemoteName(name, func(n string) bool { _, err := os.Lstat(l.abs(joinLocal(dir, n))); return err == nil }))
		}
	}
	os.MkdirAll(filepath.Dir(l.abs(p)), 0o755)
	return p, os.WriteFile(l.abs(p), data, 0o644)
}

func (l *fakeLocal) TrashAs(_ context.Context, _ auth.User, _ int64, p string) error {
	os.MkdirAll(filepath.Join(l.root, ".trash"), 0o755)
	return os.Rename(l.abs(p), filepath.Join(l.root, ".trash", path.Base(p)+strconv.FormatInt(time.Now().UnixNano(), 10)))
}

func (l *fakeLocal) CheckWritable(_ context.Context, _ auth.User, _ int64, dir string) error {
	if l.readOnly {
		return fs.ErrPermission
	}
	st, err := os.Stat(l.abs(dir))
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return fs.ErrNotExist
	}
	return nil
}

type remoteEnv struct {
	*env
	srv    *sshServer
	remote string // Ordner des Servers
	local  *fakeLocal
	host   ssh.Signer
	pub    ssh.PublicKey
}

func newRemoteEnv(t *testing.T) *remoteEnv {
	e := newEnv(t)
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	block, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		t.Fatal(err)
	}
	pub, _ := ssh.NewPublicKey(priv.Public())
	e.m.SetKeys(realKeys{pem: string(pem.EncodeToMemory(block))})
	e.m.SetSecrets(fakeSealer{})
	re := &remoteEnv{env: e, remote: t.TempDir(), local: &fakeLocal{root: t.TempDir()}, host: newHostKey(t), pub: pub}
	e.m.SetLocal(re.local)
	re.srv = startSSH(t, re.host, pub, 0)
	re.fake.setRules(re.scanRule())
	return re
}

func (re *remoteEnv) scanRule() fakeRule {
	return fakeRule{Prog: "ssh-keyscan", Stdout: "127.0.0.1 " + re.srv.hostLn + "\n"}
}

func (re *remoteEnv) connBody(extra map[string]any) map[string]any {
	b := map[string]any{"name": "Web", "host": "127.0.0.1", "port": re.srv.port, "username": "web", "auth": "key",
		"sshKeyId": 1, "startPath": re.remote, "hostKeyFingerprint": re.srv.hostFP}
	for k, v := range extra {
		b[k] = v
	}
	return b
}

func (re *remoteEnv) createConn(extra map[string]any) Connection {
	re.t.Helper()
	r := re.do(re.admin, "POST", "/connections", re.connBody(extra))
	if r.code != 201 {
		re.t.Fatalf("create: %d %s", r.code, r.body)
	}
	var c Connection
	r.json(re.t, &c)
	return c
}

func (re *remoteEnv) write(base, rel, content string) {
	p := filepath.Join(base, filepath.FromSlash(rel))
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		re.t.Fatal(err)
	}
}

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// waitTransfer wartet auf das Ende einer Übertragung.
func (re *remoteEnv) waitTransfer(id int64) Transfer {
	re.t.Helper()
	for i := 0; i < 400; i++ {
		r := re.do(re.admin, "GET", "/transfers/"+strconv.FormatInt(id, 10), nil)
		var tr Transfer
		r.json(re.t, &tr)
		if tr.FinishedAt > 0 {
			return tr
		}
		time.Sleep(25 * time.Millisecond)
	}
	re.t.Fatal("transfer did not finish")
	return Transfer{}
}

func (re *remoteEnv) transfer(ref string, body map[string]any) Transfer {
	re.t.Helper()
	r := re.do(re.admin, "POST", "/remote/"+ref+"/transfer", body)
	if r.code != 202 {
		re.t.Fatalf("transfer: %d %s", r.code, r.body)
	}
	var out struct{ ID int64 }
	r.json(re.t, &out)
	return re.waitTransfer(out.ID)
}

func TestConnectionCRUDAndHostKey(t *testing.T) {
	re := newRemoteEnv(t)
	// Ohne bestätigten Fingerabdruck wird nichts gespeichert.
	if r := re.do(re.admin, "POST", "/connections", re.connBody(map[string]any{"hostKeyFingerprint": ""})); r.errCode() != "host_key_unconfirmed" {
		t.Fatalf("unconfirmed: %d %s", r.code, r.body)
	}
	if r := re.do(re.admin, "POST", "/connections", re.connBody(map[string]any{"hostKeyFingerprint": "SHA256:anders"})); r.errCode() != "host_key_changed" {
		t.Fatalf("changed: %d %s", r.code, r.body)
	}
	if r := re.do(re.user, "GET", "/connections", nil); r.code != 403 {
		t.Fatalf("non-admin: %d", r.code)
	}
	if r := re.do(re.admin, "POST", "/connections", re.connBody(map[string]any{"startPath": "/a/../b"})); r.errCode() != "invalid_remote_path" {
		t.Fatalf("path: %s", r.body)
	}
	c := re.createConn(nil)
	kh := readFile(t, re.m.knownHostsForConn(c.ID))
	if !strings.Contains(kh, "[127.0.0.1]:"+strconv.Itoa(re.srv.port)) {
		t.Fatalf("known_hosts %q", kh)
	}
	// Kennwort: nur verschlüsselt gespeichert, nie in der Antwort.
	pc := re.createConn(map[string]any{"name": "PW", "auth": "password", "password": "geheim", "sshKeyId": 0})
	var stored string
	re.db.QueryRow("SELECT password FROM remote_connections WHERE id = ?", pc.ID).Scan(&stored)
	if stored != "sealed:"+passwordPurpose+":geheim" || !pc.HasPassword {
		t.Fatalf("stored %q %+v", stored, pc)
	}
	r := re.do(re.admin, "GET", "/connections", nil)
	if strings.Contains(string(r.body), "geheim") {
		t.Fatal("password leaked")
	}
	// Ändern ohne Kennwort behält es; Anmeldung mit Kennwort klappt.
	if r := re.do(re.admin, "PUT", "/connections/"+strconv.FormatInt(pc.ID, 10), re.connBody(map[string]any{"name": "PW2", "auth": "password", "sshKeyId": 0, "hostKeyFingerprint": ""})); r.code != 200 {
		t.Fatalf("update: %d %s", r.code, r.body)
	}
	re.write(re.remote, "index.html", "hallo")
	r = re.do(re.admin, "GET", "/remote/c"+strconv.FormatInt(pc.ID, 10)+"/list", nil)
	if r.code != 200 || !strings.Contains(string(r.body), "index.html") {
		t.Fatalf("list with password: %d %s", r.code, r.body)
	}
	// Quellen nennen Verbindungen und Ziele.
	r = re.do(re.admin, "GET", "/remote/sources", nil)
	if !strings.Contains(string(r.body), `"ref":"c`+strconv.FormatInt(c.ID, 10)+`"`) {
		t.Fatalf("sources %s", r.body)
	}
	if r := re.do(re.admin, "DELETE", "/connections/"+strconv.FormatInt(c.ID, 10), nil); r.code != 200 {
		t.Fatal("delete")
	}
	if _, err := os.Stat(re.m.knownHostsForConn(c.ID)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("known_hosts left")
	}
}

func TestConnectionTest(t *testing.T) {
	re := newRemoteEnv(t)
	re.write(re.remote, "a.txt", "x")
	os.Mkdir(filepath.Join(re.remote, "css"), 0o755)
	r := re.do(re.admin, "POST", "/connections/test", re.connBody(nil))
	var out struct {
		OK          bool
		Fingerprint string
		Path        string
		Entries     []string
		Message     string
	}
	r.json(t, &out)
	if !out.OK || out.Fingerprint != re.srv.hostFP || out.Path != re.remote || !slices.Contains(out.Entries, "css/") {
		t.Fatalf("test: %s", r.body)
	}
	r = re.do(re.admin, "POST", "/connections/test", re.connBody(map[string]any{"auth": "password", "password": "falsch", "sshKeyId": 0}))
	r.json(t, &out)
	if out.OK || out.Message != "remote_auth_failed" {
		t.Fatalf("wrong password: %s", r.body)
	}
}

func TestRemoteHostKeyChanged(t *testing.T) {
	re := newRemoteEnv(t)
	c := re.createConn(nil)
	ref := "c" + strconv.FormatInt(c.ID, 10)
	if r := re.do(re.admin, "GET", "/remote/"+ref+"/list", nil); r.code != 200 {
		t.Fatalf("list: %s", r.body)
	}
	// Derselbe Port, anderer Host-Schlüssel: jede Anmeldung scheitert.
	port := re.srv.port
	re.srv.stop()
	re.m.pool.closeAll()
	startSSH(t, newHostKey(t), re.pub, port)
	r := re.do(re.admin, "GET", "/remote/"+ref+"/list", nil)
	if r.errCode() != "host_key_changed" {
		t.Fatalf("changed key: %d %s", r.code, r.body)
	}
	// Auch eine Übertragung startet nicht.
	os.MkdirAll(filepath.Join(re.local.root, "x"), 0o755)
	re.write(re.local.root, "x/a.txt", "a")
	tr := re.transfer(ref, map[string]any{"direction": "upload", "paths": []string{"x/a.txt"}, "area": 1, "remoteDir": re.remote})
	if tr.Status != statusFailed || tr.Message != "host_key_changed" {
		t.Fatalf("transfer: %+v", tr)
	}
}

func TestRemoteFileOps(t *testing.T) {
	re := newRemoteEnv(t)
	c := re.createConn(nil)
	ref := "/remote/c" + strconv.FormatInt(c.ID, 10)
	re.write(re.remote, "dir/a.txt", "a")
	re.write(re.remote, "b.txt", "b")
	os.Symlink(filepath.Join(re.remote, "dir"), filepath.Join(re.remote, "link"))

	r := re.do(re.admin, "GET", ref+"/list", nil)
	var l struct {
		Path, Start string
		Entries     []RemoteEntry
	}
	r.json(t, &l)
	sort.Slice(l.Entries, func(i, j int) bool { return l.Entries[i].Name < l.Entries[j].Name })
	if l.Path != re.remote || len(l.Entries) != 3 || !l.Entries[1].IsDir || !l.Entries[2].Link || !l.Entries[2].IsDir {
		t.Fatalf("list %s", r.body)
	}
	if r := re.do(re.admin, "GET", ref+"/list?path=relative", nil); r.errCode() != "invalid_remote_path" {
		t.Fatalf("relative: %s", r.body)
	}
	if r := re.do(re.admin, "GET", ref+"/list?path="+re.remote+"/fehlt", nil); r.code != 404 {
		t.Fatalf("missing: %d", r.code)
	}
	if r := re.do(re.admin, "POST", ref+"/mkdir", map[string]any{"path": re.remote, "name": "neu"}); r.code != 201 {
		t.Fatalf("mkdir %s", r.body)
	}
	if r := re.do(re.admin, "POST", ref+"/mkdir", map[string]any{"path": re.remote, "name": "neu"}); r.errCode() != "exists" {
		t.Fatalf("mkdir twice %s", r.body)
	}
	if r := re.do(re.admin, "POST", ref+"/mkdir", map[string]any{"path": re.remote, "name": "a/b"}); r.code != 400 {
		t.Fatal("bad name")
	}
	if r := re.do(re.admin, "POST", ref+"/rename", map[string]any{"path": re.remote + "/b.txt", "name": "dir"}); r.errCode() != "exists" {
		t.Fatalf("rename onto %s", r.body)
	}
	if r := re.do(re.admin, "POST", ref+"/rename", map[string]any{"path": re.remote + "/b.txt", "name": "c.txt"}); r.code != 200 {
		t.Fatalf("rename %s", r.body)
	}
	if r := re.do(re.admin, "POST", ref+"/move", map[string]any{"paths": []string{re.remote + "/c.txt"}, "to": re.remote + "/neu"}); r.code != 200 {
		t.Fatalf("move %s", r.body)
	}
	if readFile(t, filepath.Join(re.remote, "neu", "c.txt")) != "b" {
		t.Fatal("moved content")
	}
	// Löschen: der Symlink selbst, nie sein Ziel; Ordner samt Inhalt; nie "/".
	if r := re.do(re.admin, "POST", ref+"/delete", map[string]any{"paths": []string{"/"}}); r.code != 400 {
		t.Fatal("delete root")
	}
	if r := re.do(re.admin, "POST", ref+"/delete", map[string]any{"paths": []string{re.remote + "/link", re.remote + "/neu"}}); r.code != 200 || strings.Contains(string(r.body), "path") {
		t.Fatalf("delete %s", r.body)
	}
	if _, err := os.Stat(filepath.Join(re.remote, "dir", "a.txt")); err != nil {
		t.Fatal("symlink target deleted")
	}
	if _, err := os.Stat(filepath.Join(re.remote, "neu")); err == nil {
		t.Fatal("folder not deleted")
	}
	// Konflikte vor dem Hochladen.
	r = re.do(re.admin, "POST", ref+"/conflicts", map[string]any{"dir": re.remote, "items": []map[string]any{
		{"key": "x/dir", "name": "dir", "isDir": true}, {"key": "x/frei.txt", "name": "frei.txt"}}})
	var cf struct{ Conflicts []remoteConflict }
	r.json(t, &cf)
	if len(cf.Conflicts) != 1 || cf.Conflicts[0].Key != "x/dir" || cf.Conflicts[0].Suggestion != "dir (2)" || !cf.Conflicts[0].Existing.IsDir {
		t.Fatalf("conflicts %s", r.body)
	}
}

func TestRemoteTransfers(t *testing.T) {
	re := newRemoteEnv(t)
	c := re.createConn(nil)
	ref := "c" + strconv.FormatInt(c.ID, 10)
	L := re.local.root
	re.write(L, "site/index.html", "<h1>neu</h1>")
	re.write(L, "site/css/a.css", "body{}")
	os.MkdirAll(filepath.Join(L, "site", "leer"), 0o755)
	re.write(L, "note.txt", "lokal")

	// Hochladen: Ordner samt leerem Unterordner und eine Datei.
	tr := re.transfer(ref, map[string]any{"direction": "upload", "paths": []string{"site", "note.txt"}, "area": 1, "remoteDir": re.remote})
	if tr.Status != statusOK || tr.Files != 3 || tr.TotalFiles != 3 || tr.Bytes != tr.TotalBytes {
		t.Fatalf("upload %+v", tr)
	}
	if readFile(t, filepath.Join(re.remote, "site", "css", "a.css")) != "body{}" {
		t.Fatal("uploaded content")
	}
	if st, err := os.Stat(filepath.Join(re.remote, "site", "leer")); err != nil || !st.IsDir() {
		t.Fatal("empty folder")
	}
	left, _ := filepath.Glob(filepath.Join(re.remote, ".fnx-*"))
	if len(left) != 0 {
		t.Fatalf("temp files left %v", left)
	}
	// Noch einmal: ohne Entscheidung "beide behalten", dann überspringen, ersetzen, umbenennen.
	re.write(L, "note.txt", "lokal 2")
	tr = re.transfer(ref, map[string]any{"direction": "upload", "paths": []string{"note.txt"}, "area": 1, "remoteDir": re.remote})
	if tr.Status != statusOK || readFile(t, filepath.Join(re.remote, "note (2).txt")) != "lokal 2" {
		t.Fatalf("keep %+v", tr)
	}
	tr = re.transfer(ref, map[string]any{"direction": "upload", "paths": []string{"note.txt"}, "area": 1, "remoteDir": re.remote,
		"resolutions": map[string]any{"note.txt": map[string]string{"action": "skip"}}})
	if tr.Skipped != 1 || tr.Files != 0 {
		t.Fatalf("skip %+v", tr)
	}
	tr = re.transfer(ref, map[string]any{"direction": "upload", "paths": []string{"note.txt"}, "area": 1, "remoteDir": re.remote,
		"resolutions": map[string]any{"note.txt": map[string]string{"action": "replace"}}})
	if tr.Status != statusOK || readFile(t, filepath.Join(re.remote, "note.txt")) != "lokal 2" {
		t.Fatalf("replace %+v", tr)
	}
	tr = re.transfer(ref, map[string]any{"direction": "upload", "paths": []string{"note.txt"}, "area": 1, "remoteDir": re.remote,
		"resolutions": map[string]any{"note.txt": map[string]string{"action": "rename", "name": "other.txt"}}})
	if tr.Status != statusOK || readFile(t, filepath.Join(re.remote, "other.txt")) != "lokal 2" {
		t.Fatalf("rename %+v", tr)
	}
	// Ordner ersetzen: der alte Ordner auf dem Server geht ganz.
	re.write(re.remote, "site/alt.txt", "alt")
	tr = re.transfer(ref, map[string]any{"direction": "upload", "paths": []string{"site"}, "area": 1, "remoteDir": re.remote,
		"resolutions": map[string]any{"site": map[string]string{"action": "replace"}}})
	if _, err := os.Stat(filepath.Join(re.remote, "site", "alt.txt")); tr.Status != statusOK || err == nil {
		t.Fatalf("replace folder %+v", tr)
	}

	// Herunterladen: Ordner und Datei in einen Unterordner der Ablage.
	os.MkdirAll(filepath.Join(L, "in"), 0o755)
	tr = re.transfer(ref, map[string]any{"direction": "download", "paths": []string{re.remote + "/site", re.remote + "/other.txt"}, "area": 1, "localDir": "in"})
	if tr.Status != statusOK || tr.Files != 3 {
		t.Fatalf("download %+v", tr)
	}
	if readFile(t, filepath.Join(L, "in", "site", "css", "a.css")) != "body{}" || readFile(t, filepath.Join(L, "in", "other.txt")) != "lokal 2" {
		t.Fatal("downloaded content")
	}
	if st, err := os.Stat(filepath.Join(L, "in", "site", "leer")); err != nil || !st.IsDir() {
		t.Fatal("empty folder downloaded")
	}
	// Ordner noch einmal: beide behalten ergibt "site (2)"; Datei ersetzen.
	tr = re.transfer(ref, map[string]any{"direction": "download", "paths": []string{re.remote + "/site", re.remote + "/other.txt"}, "area": 1, "localDir": "in",
		"resolutions": map[string]any{re.remote + "/other.txt": map[string]string{"action": "replace"}}})
	if _, err := os.Stat(filepath.Join(L, "in", "site (2)", "index.html")); tr.Status != statusOK || err != nil {
		t.Fatalf("keep folder %+v %v", tr, err)
	}
	// Verschieben: die Quelle verschwindet erst nach Erfolg.
	tr = re.transfer(ref, map[string]any{"direction": "download", "move": true, "paths": []string{re.remote + "/note (2).txt"}, "area": 1, "localDir": "in"})
	if _, err := os.Stat(filepath.Join(re.remote, "note (2).txt")); tr.Status != statusOK || err == nil {
		t.Fatalf("move down %+v", tr)
	}
	tr = re.transfer(ref, map[string]any{"direction": "upload", "move": true, "paths": []string{"in/note (2).txt"}, "area": 1, "remoteDir": re.remote})
	if _, err := os.Stat(filepath.Join(L, "in", "note (2).txt")); tr.Status != statusOK || err == nil {
		t.Fatalf("move up %+v", tr)
	}
	// Ohne Schreibrecht in der Ablage: sofort 403, nichts startet.
	re.local.readOnly = true
	r := re.do(re.admin, "POST", "/remote/"+ref+"/transfer", map[string]any{"direction": "download", "paths": []string{re.remote + "/other.txt"}, "area": 1, "localDir": "in"})
	if r.code != 403 {
		t.Fatalf("read only: %d %s", r.code, r.body)
	}
	re.local.readOnly = false
	// Fehler je Datei: ein Eintrag, den es nicht gibt.
	tr = re.transfer(ref, map[string]any{"direction": "download", "paths": []string{re.remote + "/fehlt.txt", re.remote + "/other.txt"}, "area": 1, "localDir": "in"})
	if tr.Status != statusWarning || len(tr.Errors) != 1 || tr.Errors[0].Error != "not_found" {
		t.Fatalf("partial %+v", tr)
	}
	// Ungültige Angaben.
	if r := re.do(re.admin, "POST", "/remote/"+ref+"/transfer", map[string]any{"direction": "upload", "paths": []string{"note.txt"}, "area": 1, "remoteDir": "relativ"}); r.code != 400 {
		t.Fatal("relative remote dir")
	}
	if r := re.do(re.user, "POST", "/remote/"+ref+"/transfer", map[string]any{}); r.code != 403 {
		t.Fatal("non-admin transfer")
	}
}

// Verschieben vom Server löscht dort nur, was geholt ist und sich nicht geändert hat.
func TestMoveFromServerKeepsChanges(t *testing.T) {
	re := newRemoteEnv(t)
	c := re.createConn(nil)
	ref := "c" + strconv.FormatInt(c.ID, 10)
	os.MkdirAll(filepath.Join(re.local.root, "in"), 0o755)
	for _, f := range []string{"d/a.txt", "d/b.txt", "d/sub/c.txt", "d/weg/e.txt"} {
		re.write(re.remote, f, "alt")
	}
	if err := os.Symlink("a.txt", filepath.Join(re.remote, "d", "link")); err != nil {
		t.Fatal(err)
	}
	re.local.onWrite = func(name string) {
		if name == "b.txt" {
			re.write(re.remote, "d/b.txt", "geändert")
			re.write(re.remote, "d/sub/neu.txt", "neu")
		}
	}
	move := func() Transfer {
		return re.transfer(ref, map[string]any{"direction": "download", "move": true, "paths": []string{re.remote + "/d"}, "area": 1, "localDir": "in"})
	}
	tr := move()
	if tr.Status != statusWarning || len(tr.Errors) != 1 || tr.Errors[0].Error != "move_incomplete" {
		t.Fatalf("%+v", tr)
	}
	for f, want := range map[string]string{"d/b.txt": "geändert", "d/sub/neu.txt": "neu"} {
		if got := readFile(t, filepath.Join(re.remote, f)); got != want {
			t.Errorf("%s: %q", f, got)
		}
	}
	if _, err := os.Lstat(filepath.Join(re.remote, "d", "link")); err != nil {
		t.Error("symlink gone")
	}
	for _, f := range []string{"d/a.txt", "d/sub/c.txt", "d/weg"} {
		if _, err := os.Lstat(filepath.Join(re.remote, f)); err == nil {
			t.Errorf("%s still on the server", f)
		}
	}
	// Ohne Änderungen verschwindet der Ordner ganz.
	re.local.onWrite = nil
	os.Remove(filepath.Join(re.remote, "d", "link"))
	if tr := move(); tr.Status != statusOK {
		t.Fatalf("%+v", tr)
	}
	if _, err := os.Lstat(filepath.Join(re.remote, "d")); err == nil {
		t.Error("folder still on the server")
	}
}

func TestTransferCancel(t *testing.T) {
	re := newRemoteEnv(t)
	c := re.createConn(nil)
	ref := "c" + strconv.FormatInt(c.ID, 10)
	big := strings.Repeat("x", 1<<20)
	for i := 0; i < 40; i++ {
		re.write(re.local.root, fmt.Sprintf("big/%02d.bin", i), big)
	}
	r := re.do(re.admin, "POST", "/remote/"+ref+"/transfer", map[string]any{"direction": "upload", "paths": []string{"big"}, "area": 1, "remoteDir": re.remote})
	var out struct{ ID int64 }
	r.json(t, &out)
	re.do(re.admin, "POST", "/transfers/"+strconv.FormatInt(out.ID, 10)+"/cancel", nil)
	tr := re.waitTransfer(out.ID)
	if tr.Status != trCancelled {
		t.Fatalf("cancel %+v", tr)
	}
}

func TestRemotePathChecks(t *testing.T) {
	for _, p := range []string{"/", "/var/www", "/a b/c"} {
		if _, ok := cleanRemotePath(p); !ok {
			t.Errorf("%q should be ok", p)
		}
	}
	for _, p := range []string{"", "rel", "/a/../b", "/a//b", "/a/./b", "/a\nb", "/a\x00"} {
		if _, ok := cleanRemotePath(p); ok {
			t.Errorf("%q should fail", p)
		}
	}
	if c, _ := cleanRemotePath("/var/www/"); c != "/var/www" {
		t.Error("trailing slash")
	}
	for _, n := range []string{"", ".", "..", "a/b", "a\tb"} {
		if validRemoteName(n) {
			t.Errorf("%q should fail", n)
		}
	}
	taken := map[string]bool{"a.txt": true, "a (2).txt": true, ".env": true}
	f := func(n string) bool { return taken[n] }
	if uniqueRemoteName("a.txt", f) != "a (3).txt" || uniqueRemoteName(".env", f) != ".env (2)" || uniqueRemoteName("b", f) != "b" {
		t.Error("uniqueRemoteName")
	}
}
