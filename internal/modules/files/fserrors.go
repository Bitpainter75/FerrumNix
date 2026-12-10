package files

import (
	"errors"
	"io/fs"
	"net/http"
	"os"
	"syscall"
)

// fsErrorCode übersetzt Fehler des Dateisystems, die nicht an FerrumNix liegen, sondern an
// den Rechten oder dem Zustand des Datenträgers auf dem Server, in verständliche Codes statt
// "internal". Typisch: Ordner, die ein anderes Programm (etwa ein Container als root) angelegt
// hat und in die FerrumNix mit PUID/PGID nicht schreiben darf, oder ein schreibgeschützt
// eingehängter Ordner.
func fsErrorCode(err error) (int, string, bool) {
	switch {
	case err == nil:
		return 0, "", false
	case errors.Is(err, fs.ErrPermission), errors.Is(err, syscall.EROFS):
		return http.StatusForbidden, "fs_denied", true
	case errors.Is(err, syscall.ENOSPC), errors.Is(err, syscall.EDQUOT):
		return http.StatusInsufficientStorage, "disk_full", true
	}
	return 0, "", false
}

// fsErrDetail beschreibt einen Fehler des Dateisystems ohne Pfad: Vorgang und Ursache, etwa
// "mkdirat: permission denied". Für andere Fehler leer (ihr Text kann Pfade tragen).
func fsErrDetail(err error) string {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Op + ": " + pe.Err.Error()
	}
	var le *os.LinkError
	if errors.As(err, &le) {
		return le.Op + ": " + le.Err.Error()
	}
	var se *os.SyscallError
	if errors.As(err, &se) {
		return se.Syscall + ": " + se.Err.Error()
	}
	return ""
}
