package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBordlichtWeiterleitung(t *testing.T) {
	dir := t.TempDir()
	os.Setenv("KAI_KIOSK_CONFIG", filepath.Join(dir, "config.json"))
	var gesehen string
	bw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		gesehen = r.Method + " " + r.URL.Path + "?" + r.URL.RawQuery + " " + string(b)
		w.Write([]byte(`{"ok":true}`))
	}))
	defer bw.Close()
	blGeladen, blListe = true, nil
	bordlichtAusHerzschlag([]bordLichtZiel{{ShipID: 7, URL: bw.URL, Token: "geheim"}})
	mux := http.NewServeMux()
	(&App{cfg: &Config{}}).bordlichtRoutes(mux)
	req := httptest.NewRequest("POST", "/api/bordlicht/befehl?ship_id=7", strings.NewReader(`{"stimmung_id":3}`))
	req.RemoteAddr = "127.0.0.1:5555"
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != 200 || gesehen != `POST /api/licht/befehl?token=geheim {"stimmung_id":3}` {
		t.Fatalf("%d %q", rec.Code, gesehen)
	}
	// nur vom eigenen Gerät
	req = httptest.NewRequest("POST", "/api/bordlicht/befehl?ship_id=7", strings.NewReader(`{}`))
	req.RemoteAddr = "192.168.1.5:5555"
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("fremde Adresse: %d", rec.Code)
	}
	// anderes Schiff unbekannt
	req = httptest.NewRequest("GET", "/api/bordlicht/stand?ship_id=8", nil)
	req.RemoteAddr = "127.0.0.1:5555"
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != 404 {
		t.Fatalf("Schiff 8: %d", rec.Code)
	}
}
