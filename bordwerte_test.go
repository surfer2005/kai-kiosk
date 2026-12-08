package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestBordwerteWeiterleitung(t *testing.T) {
	dir := t.TempDir()
	os.Setenv("KAI_KIOSK_CONFIG", filepath.Join(dir, "config.json"))
	defer os.Unsetenv("KAI_KIOSK_CONFIG")
	var gesehen string
	bw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gesehen = r.Method + " " + r.URL.Path + "?" + r.URL.RawQuery
		w.Write([]byte(`{"quelle":"bordwaechter","smartmeter":[],"temperaturen":[],"batterie":null}`))
	}))
	defer bw.Close()
	bwGeladen, bwListe = true, nil
	bordwerteAusHerzschlag([]bordWerteZiel{{ShipID: 11, Name: "BW MF-FN", URL: bw.URL, Token: "geheim"}, {ShipID: 11, Name: "BW aus", URL: "http://127.0.0.1:1", Token: "x"}})
	// Liste liegt in eigener Datei (0600), nicht in config.json
	if st, err := os.Stat(filepath.Join(dir, "bordwerte.json")); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("bordwerte.json: %v %v", st, err)
	}
	mux := http.NewServeMux()
	(&App{cfg: &Config{}}).bordwerteRoutes(mux)
	req := httptest.NewRequest("GET", "/api/bordwerte?ship_id=11", nil)
	req.RemoteAddr = "127.0.0.1:5555"
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != 200 || gesehen != "GET /api/bord/werte?token=geheim" {
		t.Fatalf("%d %q", rec.Code, gesehen)
	}
	var out struct {
		OK      bool              `json:"ok"`
		Quellen []json.RawMessage `json:"quellen"`
		Fehler  []string          `json:"fehler"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || !out.OK || len(out.Quellen) != 1 || len(out.Fehler) != 1 {
		t.Fatalf("Antwort: %s", rec.Body.String())
	}
	// nur vom eigenen Gerät
	req = httptest.NewRequest("GET", "/api/bordwerte?ship_id=11", nil)
	req.RemoteAddr = "192.168.1.5:5555"
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("fremde Adresse: %d", rec.Code)
	}
	// anderes Schiff unbekannt
	req = httptest.NewRequest("GET", "/api/bordwerte?ship_id=8", nil)
	req.RemoteAddr = "127.0.0.1:5555"
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != 404 {
		t.Fatalf("Schiff 8: %d", rec.Code)
	}
}
