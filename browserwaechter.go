package main

// Browser-Wächter (ab 0.1.46, Peter 2026-12-09): in der Nacht 08./09.12. fror um 01:27 an allen drei Büro-Kiosks
// Friedrichshafen gleichzeitig Chromium ein — weißer Bildschirm, F5 ging nicht, dieser Dienst lief weiter (Herzschlag an KAI kam),
// aber die KAI-Seite schickte keine Zustandsberichte mehr. Erst ein Neustart des Geräts aus KAI half.
//
// Jetzt meldet die KAI-Seite jede Minute ein Lebenszeichen an POST /api/kai/seite-lebt (gleiche Prüfung wie das Herunterfahren:
// nur vom Gerät, nur von der KAI-Seite, nur mit dem Geräteschlüssel). Kommt seit 15 Min. keines mehr, ABER früher schon eines
// (ein älteres KAI schickt keine — sonst startete der Browser ständig neu), und der Browser läuft, startet der Dienst den Browser
// neu: er beendet Chromium, kiosk-browser.sh startet ihn nach 2 s wieder auf den Ladebildschirm (/boot → KAI). Höchstens ein
// Neustart je 30 Min.; meldet sich die Seite nach 3 Browser-Neustarts in Folge immer noch nicht, startet er einmal das Gerät neu.
// Öffnet die KAI-Seite ein Portal (fremde Seite, dort läuft KAI nicht), meldet sie das mit — dann gilt eine Frist von 60 Min.
// Jede Aktion steht im Geräte-Protokoll (logEvent) und geht damit an KAI (Monitoring → Kiosks → Protokoll).

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os/exec"
	"strings"
	"sync"
	"time"
)

const (
	waechterFrist       = 15 * time.Minute // ohne Lebenszeichen → Browser neu starten
	waechterPortalFrist = 60 * time.Minute // KAI-Seite hat ein Portal geöffnet
	waechterSperre      = 30 * time.Minute // höchstens ein Neustart je 30 Min.
	waechterMaxVersuche = 3                // danach einmal das Gerät neu starten
	waechterTakt        = time.Minute
)

type browserWaechter struct {
	mu              sync.Mutex
	gesehen         bool // seit dem Start schon ein Lebenszeichen?
	letztesLeben    time.Time
	frist           time.Duration
	letzterNeustart time.Time
	versuche        int  // Browser-Neustarts in Folge ohne Lebenszeichen danach
	geraetNeu       bool // Gerät schon neu gestartet (in diesem Lauf nur einmal)
}

var waechter = &browserWaechter{}

// lebt: Lebenszeichen der KAI-Seite. portal = die Seite verlässt KAI gleich für ein Portal.
func (w *browserWaechter) lebt(jetzt time.Time, portal bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.gesehen = true
	w.letztesLeben = jetzt
	w.frist = waechterFrist
	if portal {
		w.frist = waechterPortalFrist
	}
	w.versuche = 0
}

// pruefen entscheidet: "" (nichts) | "browser" (Browser neu starten) | "geraet" (Gerät neu starten). Ändert den Zustand.
func (w *browserWaechter) pruefen(jetzt time.Time, browserLaeuft bool) (aktion string, still time.Duration) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.gesehen || w.geraetNeu {
		return "", 0
	}
	still = jetzt.Sub(w.letztesLeben)
	frist := w.frist
	if frist == 0 {
		frist = waechterFrist
	}
	if still < frist || !browserLaeuft {
		return "", still
	}
	if !w.letzterNeustart.IsZero() && jetzt.Sub(w.letzterNeustart) < waechterSperre {
		return "", still
	}
	w.letzterNeustart = jetzt
	if w.versuche >= waechterMaxVersuche {
		w.geraetNeu = true
		return "geraet", still
	}
	w.versuche++
	return "browser", still
}

const browserMuster = "user-data-dir=.*kai-kiosk-chromium"

// browserLaeuftJetzt: läuft das Kiosk-Chromium (Profil aus kiosk-browser.sh)? In Prüfungen ersetzt.
var browserLaeuftJetzt = func() bool {
	return exec.Command("pgrep", "-f", browserMuster).Run() == nil
}

// browserBeenden beendet Chromium; kiosk-browser.sh (Schleife) startet ihn nach 2 s neu. Hängt er, nach 5 s hart. In Prüfungen ersetzt.
var browserBeenden = func() {
	if err := exec.Command("pkill", "-TERM", "-f", browserMuster).Run(); err != nil {
		log.Printf("browser-wächter: pkill -TERM: %v", err)
	}
	time.Sleep(5 * time.Second)
	if browserLaeuftJetzt() {
		_ = exec.Command("pkill", "-KILL", "-f", browserMuster).Run()
	}
}

func minuten(d time.Duration) int { return int(d / time.Minute) }

// browserWaechterSchritt: ein Durchgang (aus der Schleife; in Prüfungen direkt mit fester Zeit).
func browserWaechterSchritt(jetzt time.Time) string {
	aktion, still := waechter.pruefen(jetzt, browserLaeuftJetzt())
	switch aktion {
	case "browser":
		logEvent("warn", fmt.Sprintf("Browser neu gestartet (Seite meldete sich %d Min. nicht)", minuten(still)))
		browserBeenden()
	case "geraet":
		logEvent("error", fmt.Sprintf("Gerät neu gestartet: Seite meldete sich nach %d Browser-Neustarts nicht (seit %d Min. still)", waechterMaxVersuche, minuten(still)))
		go systemAus("reboot")
	}
	return aktion
}

func (a *App) browserWaechterLoop() {
	t := time.NewTicker(waechterTakt)
	defer t.Stop()
	for range t.C {
		browserWaechterSchritt(time.Now())
	}
}

// kaiCors: CORS nur für die KAI-Seite (die läuft unter https://…, der Dienst unter http://127.0.0.1:8091).
func kaiCors(w http.ResponseWriter, r *http.Request, cfg *Config) {
	if her := kaiHerkunft(cfg.KaiURL); her != "" && strings.ToLower(r.Header.Get("Origin")) == her {
		w.Header().Set("Access-Control-Allow-Origin", r.Header.Get("Origin"))
		w.Header().Set("Vary", "Origin")
		w.Header().Set("Access-Control-Allow-Methods", "POST, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, X-KAI-Device")
		w.Header().Set("Access-Control-Allow-Private-Network", "true")
	}
	w.Header().Set("Cache-Control", "no-store")
}

func (a *App) seiteLebtRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/kai/seite-lebt", func(w http.ResponseWriter, r *http.Request) {
		cfg := a.getCfg()
		kaiCors(w, r, cfg)
		if r.Method == http.MethodOptions {
			if !vomGeraet(r) {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Method != http.MethodPost {
			http.Error(w, "nur POST", http.StatusMethodNotAllowed)
			return
		}
		if code, grund := herunterfahrenPruefen(r, cfg); code != 0 {
			http.Error(w, grund, code) // kein logEvent: käme jede Minute
			return
		}
		var b struct {
			Portal bool `json:"portal"`
		}
		_ = json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&b)
		waechter.lebt(time.Now(), b.Portal)
		writeJSON(w, map[string]any{"ok": true})
	})
}
