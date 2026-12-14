package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"fmt"
	"io"
	"math/big"
	"os"
	"path/filepath"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/config"
	"github.com/Bitpainter75/FerrumNix/internal/plugins"
	"github.com/Bitpainter75/FerrumNix/internal/store"
)

// recoverCommand ist der Notfallweg, wenn ein Konto nicht mehr hineinkommt (Kennwort vergessen,
// Handy mit der Authenticator-App verloren). Er läuft auf dem Server selbst, also nur für jemanden,
// der dort ohnehin an die Daten kommt:
//
//	ferrumnix reset-access <benutzer> [-data <ordner>]
//
// Das Konto bekommt ein neues, zufälliges Kennwort, der zweite Faktor wird zurückgesetzt (ein
// Administrator richtet ihn bei der nächsten Anmeldung neu ein) und alle Sitzungen enden.
const recoverCommand = "reset-access"

// reset2FACommand setzt nur den zweiten Faktor zurück, wenn das Kennwort noch bekannt ist, aber
// weder die Authenticator-App noch ein Wiederherstellungscode hineinführt:
//
//	ferrumnix reset-2fa <benutzer> [-data <ordner>]
//
// Das Kennwort bleibt (der Passwort-Tresor öffnet sich also weiter damit), ebenso die
// App-Kennwörter. Geheimnis, vorgemerktes Geheimnis, Zähler und Wiederherstellungscodes fallen
// weg, alle Sitzungen des Kontos enden.
const reset2FACommand = "reset-2fa"

// resetNetworksCommand stellt die Vorgabe der erlaubten Netze der Plugins wieder her, wenn niemand
// mehr aus einem erlaubten Netz kommt (ändern lassen sie sich nur von dort):
//
//	ferrumnix reset-plugin-networks [-data <ordner>]
const resetNetworksCommand = "reset-plugin-networks"

// openData öffnet die vorhandene Datenbank im Datenverzeichnis aus args.
func openData(args []string, getenv func(string) string) (*sql.DB, error) {
	cfg, err := config.Load(args, getenv)
	if err != nil {
		return nil, err
	}
	dbPath := filepath.Join(cfg.DataDir, "ferrumnix.db")
	if _, err := os.Stat(dbPath); err != nil {
		return nil, fmt.Errorf("no FerrumNix database at %s", dbPath)
	}
	return store.Open(dbPath)
}

// openAccount öffnet die Datenbank im Datenverzeichnis aus args (wie beim Start, also auch mit
// der Sicherungskopie vor einer Migration) und sucht das Konto. Der Aufrufer schließt db.
func openAccount(command string, args []string, getenv func(string) string) (*sql.DB, *auth.Users, auth.User, error) {
	if len(args) == 0 || args[0] == "" || args[0][0] == '-' {
		return nil, nil, auth.User{}, fmt.Errorf("usage: ferrumnix %s <username> [-data <dir>]", command)
	}
	username := args[0]
	db, err := openData(args[1:], getenv)
	if err != nil {
		return nil, nil, auth.User{}, err
	}
	users := auth.NewUsers(db)
	u, err := users.ByName(context.Background(), username)
	if err != nil {
		db.Close()
		return nil, nil, auth.User{}, fmt.Errorf("no account named %q", username)
	}
	return db, users, u, nil
}

func runRecover(args []string, getenv func(string) string, out io.Writer) error {
	db, users, u, err := openAccount(recoverCommand, args, getenv)
	if err != nil {
		return err
	}
	defer db.Close()

	ctx := context.Background()
	password, err := randomPassword(20)
	if err != nil {
		return err
	}
	if err := users.SetPassword(ctx, u.ID, password); err != nil {
		return err
	}
	if err := users.ResetTOTP(ctx, u.ID); err != nil {
		return err
	}
	// App-Kennwörter (CardDAV, CalDAV, Floccus) widerrufen SetPassword und ResetTOTP selbst:
	// wer den Notfallzugang braucht, weiß nicht, wer sonst noch Zugang hat.
	fmt.Fprintf(out, "Account %q has a new password:\n\n    %s\n\n", u.Username, password)
	fmt.Fprintln(out, "The second factor was reset, all sessions were ended, all app passwords were revoked and all sign-in passkeys were removed.")
	if u.IsAdmin {
		fmt.Fprintln(out, "Set up the authenticator app again right after signing in.")
	}
	// Der Passwort-Tresor hängt am alten Kennwort; mit dem neuen öffnet er sich nicht mehr.
	var vaults int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM vault_keys WHERE user_id = ?", u.ID).Scan(&vaults); err == nil && vaults > 0 {
		fmt.Fprintln(out, "")
		fmt.Fprintln(out, "WARNING: this account has a password vault. It no longer opens with the new password,")
		fmt.Fprintln(out, "only with its recovery key. Without the recovery key the stored passwords are lost.")
	}
	return nil
}

// runReset2FA setzt den zweiten Faktor eines Kontos zurück und lässt das Kennwort stehen.
func runReset2FA(args []string, getenv func(string) string, out io.Writer) error {
	db, users, u, err := openAccount(reset2FACommand, args, getenv)
	if err != nil {
		return err
	}
	defer db.Close()
	if err := users.ResetTOTP(context.Background(), u.ID); err != nil {
		return err
	}
	fmt.Fprintf(out, "The second factor of account %q was reset, all its sessions were ended, all app passwords were revoked and all sign-in passkeys were removed.\n", u.Username)
	fmt.Fprintln(out, "The password and the password vault are unchanged.")
	if u.IsAdmin {
		fmt.Fprintln(out, "Sign in with the password and set up the authenticator app again right away.")
	} else {
		fmt.Fprintln(out, "Sign in with the password; the authenticator app can be set up again under the account.")
	}
	return nil
}

// runResetPluginNetworks stellt die Vorgabe der erlaubten Netze wieder her. Ein laufendes
// FerrumNix liest sie bei jeder Anfrage neu, ein Neustart ist nicht nötig.
func runResetPluginNetworks(args []string, getenv func(string) string, out io.Writer) error {
	db, err := openData(args, getenv)
	if err != nil {
		return err
	}
	defer db.Close()
	if err := plugins.ResetNetworks(context.Background(), db); err != nil {
		return err
	}
	fmt.Fprintln(out, "The allowed networks of the plugins are back to the default: private networks and Tailscale addresses.")
	return nil
}

// randomPassword erzeugt ein Kennwort aus gut unterscheidbaren Zeichen (ohne 0/O und 1/l/I),
// damit es sich vom Bildschirm abtippen lässt.
func randomPassword(n int) (string, error) {
	const alphabet = "abcdefghijkmnopqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	b := make([]byte, n)
	for i := range b {
		k, err := rand.Int(rand.Reader, big.NewInt(int64(len(alphabet))))
		if err != nil {
			return "", err
		}
		b[i] = alphabet[k.Int64()]
	}
	return string(b), nil
}
