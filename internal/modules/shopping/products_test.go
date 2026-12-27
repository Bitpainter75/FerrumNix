package shopping

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func testImage(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			// Links rot, rechts blau: daran ist die Drehung zu erkennen.
			c := color.RGBA{255, 0, 0, 255}
			if x >= w/2 {
				c = color.RGBA{0, 0, 255, 255}
			}
			img.SetRGBA(x, y, c)
		}
	}
	return img
}

func testPNG(w, h int) []byte {
	var b bytes.Buffer
	png.Encode(&b, testImage(w, h))
	return b.Bytes()
}

// exifBlock: TIFF-Block mit Ausrichtung und einem Text, der nicht in der Ausgabe stehen darf.
func exifBlock(orientation uint16) []byte {
	b := []byte("II*\x00\x08\x00\x00\x00\x01\x00")
	b = binary.LittleEndian.AppendUint16(b, 0x0112)
	b = binary.LittleEndian.AppendUint16(b, 3)
	b = binary.LittleEndian.AppendUint32(b, 1)
	b = binary.LittleEndian.AppendUint32(b, uint32(orientation))
	return append(b, "\x00\x00\x00\x00GEHEIMER ORT"...)
}

func testJPEG(w, h int, orientation uint16) []byte {
	var b bytes.Buffer
	jpeg.Encode(&b, testImage(w, h), nil)
	seg := append([]byte("Exif\x00\x00"), exifBlock(orientation)...)
	out := append([]byte{}, b.Bytes()[:2]...)
	out = append(out, 0xff, 0xe1)
	out = binary.BigEndian.AppendUint16(out, uint16(len(seg)+2))
	return append(append(out, seg...), b.Bytes()[2:]...)
}

func pngWith(kind string, data []byte, w, h int) []byte {
	p := testPNG(w, h)
	chunk := binary.BigEndian.AppendUint32(nil, uint32(len(data)))
	chunk = append(append(chunk, kind...), data...)
	chunk = binary.BigEndian.AppendUint32(chunk, crc32.ChecksumIEEE(chunk[4:]))
	return append(append(append([]byte{}, p[:33]...), chunk...), p[33:]...)
}

func TestImages(t *testing.T) {
	e := newEnv(t)
	p := e.newProduct("anna", M{"name": "Eier"})
	path := fmt.Sprintf("/products/%d/image", p.ID)
	get := func() image.Image {
		t.Helper()
		w := e.raw("anna", "GET", "/images/"+p.Image, nil)
		if w.Code != 200 || bytes.Contains(w.Body.Bytes(), []byte("GEHEIM")) || bytes.Contains(w.Body.Bytes(), []byte("Exif")) {
			t.Fatalf("image: %d", w.Code)
		}
		img, kind, err := image.Decode(w.Body)
		if err != nil || kind != "jpeg" {
			t.Fatalf("%s %v", kind, err)
		}
		return img
	}
	for name, data := range map[string][]byte{"jpeg": testJPEG(200, 100, 6), "png": pngWith("eXIf", exifBlock(6), 200, 100)} {
		old := p.Image
		e.do("anna", "PUT", path, data, 200, &p)
		if p.Image == old {
			t.Fatal("same name for a new image")
		}
		img := get()
		if b := img.Bounds(); b.Dx() != 100 || b.Dy() != 200 {
			t.Fatalf("%s not rotated: %v", name, b)
		}
		// Im Uhrzeigersinn gedreht liegt links (rot) oben.
		if r, _, b, _ := img.At(50, 20).RGBA(); r < 0xc000 || b > 0x4000 {
			t.Fatalf("%s rotated the wrong way", name)
		}
	}
	e.do("anna", "PUT", path, testPNG(3000, 1500), 200, &p)
	if b := get().Bounds(); b.Dx() != imageEdge || b.Dy() != imageEdge/2 {
		t.Fatalf("not scaled: %v", b)
	}
	// Riesige Abmessungen im Kopf fallen auf, bevor etwas dekodiert wird.
	huge := testPNG(4, 4)
	binary.BigEndian.PutUint32(huge[16:], 60000)
	binary.BigEndian.PutUint32(huge[20:], 60000)
	binary.BigEndian.PutUint32(huge[29:], crc32.ChecksumIEEE(huge[12:29]))
	e.wantErr("anna", "PUT", path, huge, 413, "image_too_large")
	e.wantErr("anna", "PUT", path, make([]byte, maxImageBytes+1), 413, "image_too_large")
	for _, bad := range []string{"", "GIF89a", "<svg onload=alert(1)>", "\xff\xd8\xff", "RIFF\x00\x00\x00\x00WEBPVP8X", "\x89PNG\r\n\x1a\n\xff\xff\xff\xffeXIf"} {
		e.wantErr("anna", "PUT", path, []byte(bad), 415, "unsupported_image")
	}
	name := p.Image
	e.do("anna", "DELETE", path, nil, 200, &p)
	if p.Image != "" {
		t.Fatal("image still set")
	}
	e.wantErr("anna", "GET", "/images/"+name, nil, 404, "not_found")
}

func TestOrientationNeverPanics(t *testing.T) {
	for _, src := range [][]byte{testJPEG(8, 8, 6), pngWith("eXIf", exifBlock(3), 8, 8), append([]byte("RIFF\x40\x00\x00\x00WEBPEXIF\x20\x00\x00\x00"), exifBlock(8)...)} {
		for i := range src {
			sniffImage(src[:i])
			for _, v := range []byte{0, 0x7f, 0xff} {
				c := bytes.Clone(src)
				c[i] = v
				sniffImage(c)
			}
		}
	}
}

func TestBarcodes(t *testing.T) {
	for in, want := range map[string]string{
		"4006381333931":     "4006381333931",
		"400638 1333931":    "4006381333931",
		"036000291452":      "0036000291452", // UPC-A
		"0036000291452":     "0036000291452",
		"96385074":          "96385074",      // EAN-8
		"04252614":          "0042100005264", // UPC-E
		"01234565":          "0012345000065",
		"4006381333932":     "",
		"036000291453":      "",
		"96385075":          "",
		"0000000000000":     "",
		"12345":             "",
		"":                  "",
		"40063813339a1":     "",
		"\u0661234567":      "",
		"12345678901234567": "",
	} {
		got, ok := normalizeBarcode(in)
		if ok != (want != "") || (ok && got != want) {
			t.Errorf("%q: %q %v, want %q", in, got, ok, want)
		}
	}
}

func TestProductsMarketsPrices(t *testing.T) {
	e := newEnv(t)
	p := e.newProduct("anna", M{"name": "Tücher", "barcode": "036000291452"})
	if p.Barcode != "0036000291452" || string(p.Info) != "null" && p.Info != nil {
		t.Fatalf("%+v", p)
	}
	e.wantErr("anna", "POST", "/products", M{"name": "x", "barcode": "0036000291452"}, 409, "barcode_taken")
	e.newProduct("ben", M{"name": "Anderer Haushalt", "barcode": "0036000291452"})
	e.wantErr("anna", "POST", "/products", M{"name": "x", "barcode": "123"}, 400, "invalid_barcode")
	e.wantErr("anna", "POST", "/products", M{"name": ""}, 400, "invalid_name")
	e.wantErr("anna", "POST", "/products", M{"name": "x", "department": "x"}, 400, "invalid_department")
	var got struct{ Product Product }
	e.do("anna", "POST", "/lookup", M{"barcode": "036000291452"}, 200, &got)
	if got.Product.ID != p.ID {
		t.Fatalf("own product: %+v", got)
	}
	var a, b Market
	e.do("anna", "POST", "/markets", M{"name": "Alpha"}, 201, &a)
	e.do("anna", "POST", "/markets", M{"name": "Beta"}, 201, &b)
	e.wantErr("anna", "POST", "/markets", M{"name": "alpha"}, 409, "market_taken")
	e.do("anna", "PUT", fmt.Sprintf("/markets/%d", b.ID), M{"name": "Gamma"}, 200, nil)
	price := fmt.Sprintf("/products/%d/price", p.ID)
	e.do("anna", "PUT", price, M{"cents": 199, "marketId": a.ID}, 200, nil)
	e.forward(time.Hour)
	e.do("anna", "PUT", price, M{"cents": 179, "marketId": b.ID}, 200, &p)
	if p.PriceCents != 179 || p.MarketID != b.ID || p.PriceAt != e.m.now().UnixMilli() {
		t.Fatalf("%+v", p)
	}
	e.wantErr("anna", "PUT", price, M{"cents": -1}, 400, "invalid_price")
	e.do("anna", "DELETE", fmt.Sprintf("/markets/%d", b.ID), nil, 200, nil)
	var list []Price
	e.do("anna", "GET", fmt.Sprintf("/products/%d/prices", p.ID), nil, 200, &list)
	if len(list) != 2 || list[0].Cents != 179 || list[0].MarketID != 0 || list[1].MarketID != a.ID {
		t.Fatalf("%+v", list)
	}
	e.do("anna", "PUT", price, M{"cents": 0}, 200, &p)
	if p.PriceCents != 0 || p.PriceAt != 0 || p.MarketID != 0 {
		t.Fatalf("%+v", p)
	}
	// Der Markt gilt auch ohne Preis und kommt nicht in den Verlauf.
	e.do("anna", "PUT", price, M{"cents": 0, "marketId": a.ID}, 200, &p)
	if p.PriceCents != 0 || p.PriceAt != 0 || p.MarketID != a.ID {
		t.Fatalf("market alone: %+v", p)
	}
	only := e.newProduct("anna", M{"name": "Nur Markt", "priceCents": 0, "marketId": a.ID})
	if only.MarketID != a.ID {
		t.Fatalf("new product: %+v", only)
	}
	e.do("anna", "PUT", fmt.Sprintf("/products/%d", only.ID), M{"name": "Nur Markt", "priceCents": 0, "marketId": 0}, 200, &only)
	if only.MarketID != 0 {
		t.Fatalf("market removed: %+v", only)
	}
	e.do("anna", "GET", fmt.Sprintf("/products/%d/prices", p.ID), nil, 200, &list)
	if len(list) != 2 {
		t.Fatalf("%+v", list)
	}
}

// offline ahmt die Gegenstelle nach; nie eine echte Abfrage in automatischen Tests.
type fakeFacts struct {
	srv      *httptest.Server
	products atomic.Int32
	images   atomic.Int32
	status   atomic.Int32
	evil     string
}

func (e *env) fakeFacts(t *testing.T) *fakeFacts {
	f := &fakeFacts{}
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+lookupPath+"{code}", func(w http.ResponseWriter, r *http.Request) {
		f.products.Add(1)
		if r.URL.Query().Get("product_type") != "all" || !strings.HasPrefix(r.UserAgent(), "FerrumNix/") || r.Header.Get("Cookie") != "" {
			t.Errorf("request: %s %q", r.URL, r.UserAgent())
		}
		if s := int(f.status.Load()); s != 0 {
			w.WriteHeader(s)
			return
		}
		switch r.PathValue("code") {
		case "4006381333931":
			http.Redirect(w, r, lookupPath+"0036000291452?product_type=all", http.StatusFound)
		case "0036000291452":
			json.NewEncoder(w).Encode(M{"result": M{"id": "product_found"}, "product": M{"product_name": "Gummy bears", "product_name_de": "Goldbären",
				"brands": "Marke, Andere", "quantity": "200 g e", "product_type": "food", "categories_tags": []string{"en:snacks"},
				"image_front_url": f.srv.URL + "/front.png", "nutriscore_grade": "d", "allergens_tags": []string{"en:milk"},
				"nutriments":          M{"energy-kcal_100g": 343, "fat_100g": "0.5", "fat_serving": 9, "nova-group_100g": 4},
				"ingredients_text_de": "Zucker"}})
		case "96385074":
			http.Redirect(w, r, f.evil, http.StatusFound)
		default:
			w.WriteHeader(404)
			json.NewEncoder(w).Encode(M{"result": M{"id": "product_not_found"}})
		}
	})
	mux.HandleFunc("GET /front.png", func(w http.ResponseWriter, r *http.Request) {
		f.images.Add(1)
		w.Write(testPNG(40, 20))
	})
	f.srv = httptest.NewTLSServer(mux)
	t.Cleanup(f.srv.Close)
	host, _ := url.Parse(f.srv.URL)
	c := newLookupClient(f.srv.Client().Transport.(*http.Transport).TLSClientConfig)
	e.m.net.base, e.m.net.http, e.m.net.loopback = f.srv.URL, c.http, true
	e.m.net.project = func(h string) string {
		if h == host.Host {
			return "openfoodfacts"
		}
		return ""
	}
	return f
}

func TestLookup(t *testing.T) {
	e := newEnv(t)
	var logs bytes.Buffer
	e.m.log = slog.New(slog.NewTextHandler(&logs, nil))
	f := e.fakeFacts(t)
	var other atomic.Int32
	evil := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { other.Add(1) }))
	defer evil.Close()
	f.evil = evil.URL

	var got struct {
		Found struct {
			Name, Brand, Size, Department, ImageToken, Source string
			Info                                              Info
		}
	}
	look := func(who, code string) { t.Helper(); e.do(who, "POST", "/lookup", M{"barcode": code}, 200, &got) }
	look("anna", "4006381333931")
	g := got.Found
	if g.Name != "Goldbären" || g.Brand != "Marke" || g.Size != "200 g" || g.Department != "sweets" || g.Source != "openfoodfacts" || g.ImageToken == "" ||
		g.Info.Nutriscore != "d" || len(g.Info.Nutriments) != 2 || g.Info.Nutriments["fat"] != 0.5 || g.Info.Allergens[0] != "milk" || g.Info.Ingredients != "Zucker" {
		t.Fatalf("%+v", g)
	}
	n := f.products.Load()
	look("ben", "4006381333931")
	if f.products.Load() != n {
		t.Fatal("not taken from the cache")
	}
	if w := e.raw("anna", "GET", "/lookup/images/"+g.ImageToken, nil); w.Code != 200 || w.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatalf("image: %d", w.Code)
	}
	p := e.newProduct("anna", M{"name": g.Name, "barcode": "4006381333931", "imageToken": g.ImageToken})
	if p.Image == "" || p.Source != "openfoodfacts" || !strings.Contains(string(p.Info), "Zucker") || f.images.Load() != 1 {
		t.Fatalf("%+v, %d images", p, f.images.Load())
	}
	// Von Hand angelegt: Nachholen füllt nur Lücken; ohne Barcode und für Fremde geht es nicht.
	own := e.newProduct("ben", M{"name": "Meine Bärchen", "brand": "Eigene"})
	path := fmt.Sprintf("/products/%d/lookup", own.ID)
	e.wantErr("ben", "POST", path, nil, 400, "invalid_barcode")
	e.wantErr("anna", "POST", path, nil, 404, "not_found")
	if _, err := e.m.db.Exec("UPDATE shop_products SET barcode = '4006381333931' WHERE id = ?", own.ID); err != nil {
		t.Fatal(err)
	}
	e.do("ben", "POST", path, nil, 200, &own)
	if own.Name != "Meine Bärchen" || own.Brand != "Eigene" || own.Size != "200 g" || own.Image == "" || own.Source != "openfoodfacts" ||
		!strings.Contains(string(own.Info), "Zucker") || f.products.Load() != n {
		t.Fatalf("%+v", own)
	}
	// Unbekannt: gemerkt, aber nur einen Tag.
	for range 2 {
		e.wantErr("anna", "POST", "/lookup", M{"barcode": "4000000000006"}, 404, "product_unknown")
	}
	if f.products.Load() != n+1 {
		t.Fatalf("%d requests", f.products.Load()-n)
	}
	e.forward(25 * time.Hour)
	e.wantErr("anna", "POST", "/lookup", M{"barcode": "4000000000006"}, 404, "product_unknown")
	if f.products.Load() != n+2 {
		t.Fatal("missing product not asked again")
	}
	// Umleitung zu einem anderen Rechner oder ohne https: nie.
	e.wantErr("anna", "POST", "/lookup", M{"barcode": "96385074"}, 502, "lookup_failed")
	if other.Load() != 0 {
		t.Fatal("followed a redirect to another host")
	}
	e.wantErr("anna", "POST", "/lookup", M{"barcode": "4000000000007"}, 400, "invalid_barcode")
	if s := logs.String(); strings.Contains(s, "96385074") || strings.Contains(s, "Gold") || strings.Contains(s, "40000") {
		t.Fatalf("log names products: %s", s)
	}
	// Abgeschaltet: keine Abfrage, auch nichts aus dem Zwischenspeicher.
	n = f.products.Load()
	e.do("ben", "PUT", "/household", M{"lookup": false}, 200, nil)
	e.wantErr("ben", "POST", path, nil, 404, "product_unknown")
	e.do("ben", "DELETE", fmt.Sprintf("/products/%d", own.ID), nil, 200, nil)
	e.wantErr("ben", "POST", "/lookup", M{"barcode": "4006381333931"}, 404, "product_unknown")
	e.wantErr("ben", "GET", "/lookup/images/"+g.ImageToken, nil, 404, "not_found")
	e.wantErr("anna", "POST", "/lookup", M{"barcode": "4006381333932"}, 400, "invalid_barcode")
	if f.products.Load() != n {
		t.Fatal("asked although switched off")
	}
}

func TestLookupLimits(t *testing.T) {
	e := newEnv(t)
	f := e.fakeFacts(t)
	ean := func(n int) string {
		for d := range 10 {
			if s := fmt.Sprintf("%012d%d", 400000000000+n, d); checkDigitOK(s) {
				return s
			}
		}
		return ""
	}
	for i := range lookupPerMinute {
		e.wantErr("anna", "POST", "/lookup", M{"barcode": ean(i)}, 404, "product_unknown")
	}
	e.wantErr("anna", "POST", "/lookup", M{"barcode": ean(50)}, 429, "lookup_busy")
	if n := f.products.Load(); n != lookupPerMinute {
		t.Fatalf("%d requests", n)
	}
	// Bittet die Gegenstelle um Ruhe, fragt FerrumNix eine Minute lang nicht.
	e.m.net.recent = nil
	f.status.Store(429)
	for range 3 {
		e.wantErr("anna", "POST", "/lookup", M{"barcode": ean(51)}, 429, "lookup_busy")
	}
	if n := f.products.Load(); n != lookupPerMinute+1 {
		t.Fatalf("%d requests after refusal", n)
	}
}

func TestLookupHosts(t *testing.T) {
	for host, want := range map[string]string{"world.openfoodfacts.org": "openfoodfacts", "images.openbeautyfacts.org": "openbeautyfacts",
		"openfoodfacts.org.evil.example": "", "world.openfoodfacts.org:8080": "", "evil.example": "", "": ""} {
		if got := lookupHost(host); got != want {
			t.Errorf("%q: %q", host, got)
		}
	}
}
