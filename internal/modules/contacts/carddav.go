package contacts

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/emersion/go-vcard"
	"github.com/emersion/go-webdav"
	"github.com/emersion/go-webdav/carddav"

	"github.com/Bitpainter75/FerrumNix/internal/dav"
)

// CardDAV ist das Backend für internal/dav. Pfade: /dav/addressbooks/<benutzer>/<id>/ für ein
// Adressbuch, darunter <href> (meist <uid>.vcf) für einen Kontakt. Geteilte Adressbücher
// erscheinen unter dem eigenen Benutzernamen. Neue Adressbücher legt man in FerrumNix an,
// nicht per MKCOL: die Nummern vergibt FerrumNix.
type CardDAV struct {
	m *Module
}

// NewCardDAV baut das Backend.
func NewCardDAV(m *Module) *CardDAV { return &CardDAV{m: m} }

var _ carddav.Backend = (*CardDAV)(nil)

func httpErr(code int, msg string) error { return webdav.NewHTTPError(code, errors.New(msg)) }

func (b *CardDAV) user(ctx context.Context) (int64, string, error) {
	u := dav.UserFrom(ctx)
	if u == nil {
		return 0, "", httpErr(http.StatusUnauthorized, "unauthorized")
	}
	return u.ID, u.Username, nil
}

func (b *CardDAV) CurrentUserPrincipal(ctx context.Context) (string, error) {
	_, name, err := b.user(ctx)
	if err != nil {
		return "", err
	}
	return dav.PrincipalPath(name), nil
}

func (b *CardDAV) AddressBookHomeSetPath(ctx context.Context) (string, error) {
	_, name, err := b.user(ctx)
	if err != nil {
		return "", err
	}
	return dav.AddressBookHomeSet(name), nil
}

// validHref: ein Dateiname ohne Schrägstrich, ohne Punkt am Anfang, höchstens 255 Zeichen.
func validHref(h string) bool {
	if h == "" || len(h) > 255 || strings.HasPrefix(h, ".") || strings.ContainsAny(h, "/\\\x00") {
		return false
	}
	for _, r := range h {
		if r < 32 || r == 127 {
			return false
		}
	}
	return true
}

// parse zerlegt einen Pfad in Adressbuch-Nummer und href (leer beim Adressbuch selbst). Ein
// fremder Benutzername oder eine andere Form ergibt 404.
func (b *CardDAV) parse(ctx context.Context, p string) (userID, bookID int64, href string, err error) {
	userID, name, err := b.user(ctx)
	if err != nil {
		return 0, 0, "", err
	}
	home := dav.AddressBookHomeSet(name)
	if !strings.HasPrefix(p, home) {
		return 0, 0, "", dav.ErrNotFound
	}
	rest := strings.TrimPrefix(p, home)
	idPart, tail, _ := strings.Cut(rest, "/")
	id, perr := strconv.ParseInt(idPart, 10, 64)
	if perr != nil || id <= 0 || strconv.FormatInt(id, 10) != idPart {
		return 0, 0, "", dav.ErrNotFound
	}
	if tail != "" && !validHref(tail) {
		return 0, 0, "", dav.ErrNotFound
	}
	return userID, id, tail, nil
}

func bookPath(username string, id int64) string {
	return dav.AddressBookHomeSet(username) + strconv.FormatInt(id, 10) + "/"
}

func (b *CardDAV) toAddressBook(username string, bk Book) carddav.AddressBook {
	return carddav.AddressBook{
		Path:            bookPath(username, bk.ID),
		Name:            bk.Name,
		MaxResourceSize: MaxCardBytes,
		ReadOnly:        !bk.CanWrite,
	}
}

func (b *CardDAV) ListAddressBooks(ctx context.Context) ([]carddav.AddressBook, error) {
	uid, name, err := b.user(ctx)
	if err != nil {
		return nil, err
	}
	books, err := b.m.books(ctx, uid)
	if err != nil {
		return nil, err
	}
	out := make([]carddav.AddressBook, 0, len(books))
	for _, bk := range books {
		out = append(out, b.toAddressBook(name, bk))
	}
	return out, nil
}

func (b *CardDAV) visibleBook(ctx context.Context, p string) (Book, string, string, error) {
	uid, bookID, href, err := b.parse(ctx, p)
	if err != nil {
		return Book{}, "", "", err
	}
	bk, err := b.m.book(ctx, uid, bookID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return Book{}, "", "", dav.ErrNotFound
		}
		return Book{}, "", "", err
	}
	return bk, href, dav.UserFrom(ctx).Username, nil
}

func (b *CardDAV) GetAddressBook(ctx context.Context, p string) (*carddav.AddressBook, error) {
	bk, href, name, err := b.visibleBook(ctx, p)
	if err != nil {
		return nil, err
	}
	if href != "" {
		return nil, dav.ErrNotFound
	}
	ab := b.toAddressBook(name, bk)
	return &ab, nil
}

func (b *CardDAV) CreateAddressBook(ctx context.Context, ab *carddav.AddressBook) error {
	return httpErr(http.StatusForbidden, "address books are created in FerrumNix")
}

func (b *CardDAV) DeleteAddressBook(ctx context.Context, p string) error {
	bk, href, _, err := b.visibleBook(ctx, p)
	if err != nil {
		return err
	}
	if href != "" || !bk.Own || bk.IsDefault {
		return dav.ErrForbidden
	}
	return b.m.deleteBook(ctx, bk.OwnerID, bk.ID)
}

func (b *CardDAV) object(username string, c Contact) (carddav.AddressObject, error) {
	card, err := decodeCard(c.VCard)
	if err != nil {
		return carddav.AddressObject{}, err
	}
	return carddav.AddressObject{
		Path:          bookPath(username, c.BookID) + c.Href,
		ModTime:       c.UpdatedAt,
		ContentLength: int64(len(c.VCard)),
		ETag:          c.ETag,
		Card:          quoteParams(card),
	}, nil
}

func (b *CardDAV) GetAddressObject(ctx context.Context, p string, req *carddav.AddressDataRequest) (*carddav.AddressObject, error) {
	bk, href, name, err := b.visibleBook(ctx, p)
	if err != nil {
		return nil, err
	}
	if href == "" {
		return nil, dav.ErrNotFound
	}
	c, err := b.m.contactByHref(ctx, bk.ID, href)
	if errors.Is(err, ErrNotFound) {
		return nil, dav.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	ao, err := b.object(name, c)
	if err != nil {
		return nil, err
	}
	return &ao, nil
}

func (b *CardDAV) ListAddressObjects(ctx context.Context, p string, req *carddav.AddressDataRequest) ([]carddav.AddressObject, error) {
	bk, href, name, err := b.visibleBook(ctx, p)
	if err != nil {
		return nil, err
	}
	if href != "" {
		return nil, dav.ErrNotFound
	}
	list, err := b.m.contactsIn(ctx, bk.ID)
	if err != nil {
		return nil, err
	}
	out := make([]carddav.AddressObject, 0, len(list))
	for _, c := range list {
		ao, err := b.object(name, c)
		if err != nil {
			continue // eine kaputte vCard soll nicht das ganze Adressbuch blockieren
		}
		out = append(out, ao)
	}
	return out, nil
}

func (b *CardDAV) QueryAddressObjects(ctx context.Context, p string, query *carddav.AddressBookQuery) ([]carddav.AddressObject, error) {
	all, err := b.ListAddressObjects(ctx, p, &query.DataRequest)
	if err != nil {
		return nil, err
	}
	return carddav.Filter(query, all)
}

func (b *CardDAV) PutAddressObject(ctx context.Context, p string, card vcard.Card, opts *carddav.PutAddressObjectOptions) (*carddav.AddressObject, error) {
	bk, href, name, err := b.visibleBook(ctx, p)
	if err != nil {
		return nil, err
	}
	if href == "" {
		return nil, httpErr(http.StatusBadRequest, "invalid name")
	}
	if !bk.CanWrite {
		return nil, dav.ErrForbidden
	}
	ifMatch, mustNotExist := "", false
	if opts != nil {
		if opts.IfNoneMatch.IsWildcard() {
			mustNotExist = true
		}
		if opts.IfMatch.IsSet() && !opts.IfMatch.IsWildcard() {
			if ifMatch, err = opts.IfMatch.ETag(); err != nil {
				return nil, httpErr(http.StatusBadRequest, "invalid If-Match")
			}
		}
		if opts.IfMatch.IsWildcard() {
			if _, err := b.m.contactByHref(ctx, bk.ID, href); errors.Is(err, ErrNotFound) {
				return nil, httpErr(http.StatusPreconditionFailed, "resource does not exist")
			}
		}
	}
	c, _, err := b.m.putCard(ctx, bk.ID, href, card, ifMatch, mustNotExist)
	switch {
	case errors.Is(err, ErrConflict):
		return nil, httpErr(http.StatusPreconditionFailed, "precondition failed")
	case errors.Is(err, ErrUIDTaken):
		return nil, httpErr(http.StatusConflict, "uid already used in this address book")
	case errors.Is(err, errTooLarge):
		return nil, httpErr(http.StatusRequestEntityTooLarge, "vCard too large")
	case err != nil:
		return nil, err
	}
	ao, err := b.object(name, c)
	if err != nil {
		return nil, err
	}
	return &ao, nil
}

func (b *CardDAV) DeleteAddressObject(ctx context.Context, p string) error {
	bk, href, _, err := b.visibleBook(ctx, p)
	if err != nil {
		return err
	}
	if href == "" {
		return dav.ErrNotFound
	}
	if !bk.CanWrite {
		return dav.ErrForbidden
	}
	c, err := b.m.contactByHref(ctx, bk.ID, href)
	if errors.Is(err, ErrNotFound) {
		return dav.ErrNotFound
	}
	if err != nil {
		return err
	}
	return b.m.deleteContact(ctx, c, "")
}
