package main

// Diagnose beim Hänger der KAI-Seite (KAI-Kiosk 0.1.48, Peter 2026-12-12: „Es nützt ja nichts, dass wir einfach neu starten.
// Die Frage ist, warum kommt es überhaupt dazu?“). Befund vorher: bei den Hängern 11.12. 00:04 und 12.12. 14:48 standen alle
// drei Büro-Kiosks Friedrichshafen gleichzeitig, der Server lief normal, und statt 11 liefen nur 10 Chromium-Prozesse.
// Jetzt hält der Dienst fest, WELCHE Art Prozess fehlt, ob Netz und KAI in dem Moment erreichbar sind, was Chromium selbst
// protokolliert hat, und — nur an der Anmeldemaske — ein Bildschirmfoto. Nichts davon verzögert den Browser-Neustart.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// prozessArt ordnet eine Chromium-Befehlszeile (Teile wie in /proc/<pid>/cmdline) einer kurzen Art zu.
func prozessArt(teile []string) string {
	typ, sub := "", ""
	for _, t := range teile {
		if strings.HasPrefix(t, "--type=") {
			typ = strings.TrimPrefix(t, "--type=")
		} else if strings.HasPrefix(t, "--utility-sub-type=") {
			sub = strings.TrimPrefix(t, "--utility-sub-type=")
		}
	}
	switch typ {
	case "":
		return "browser"
	case "renderer":
		for _, t := range teile {
			if t == "--extension-process" {
				return "erweiterung"
			}
		}
		return "seite"
	case "gpu-process":
		return "grafik"
	case "zygote":
		return "zygote"
	case "crashpad-handler":
		return "crashpad"
	case "utility":
		switch {
		case strings.Contains(sub, "NetworkService"):
			return "netz"
		case strings.Contains(sub, "StorageService"):
			return "speicher"
		case strings.Contains(sub, "Audio"):
			return "audio"
		case sub != "":
			return "hilfe:" + sub
		}
		return "hilfe"
	}
	return typ
}

// befehlsTeile: /proc/<pid>/cmdline in Teile. Chromium überschreibt bei seinen Hilfsprozessen die Befehlszeile (setproctitle):
// dann steht alles in EINEM, mit Leerzeichen getrennten Teil — deshalb zusätzlich an Leerzeichen trennen.
func befehlsTeile(b []byte) []string {
	var teile []string
	for _, t := range strings.Split(strings.TrimRight(string(b), "\x00"), "\x00") {
		teile = append(teile, strings.Fields(t)...)
	}
	return teile
}

// prozessArten zählt die Chromium-Prozesse (Programmname beginnt mit „chrom“, wie chromiumSpeicher) je Art — nur die des
// Kiosk-Profils, sofern das Profil in der Befehlszeile steht (Hilfsprozesse tragen es nicht immer). In Prüfungen mit eigenem /proc.
func prozessArten(proc string) map[string]int {
	arten := map[string]int{}
	eintraege, _ := filepath.Glob(filepath.Join(proc, "[0-9]*", "comm"))
	for _, c := range eintraege {
		name, err := os.ReadFile(c)
		if err != nil || !strings.HasPrefix(strings.TrimSpace(string(name)), "chrom") {
			continue
		}
		b, _ := os.ReadFile(filepath.Join(filepath.Dir(c), "cmdline"))
		teile := befehlsTeile(b)
		if len(teile) == 0 {
			continue
		}
		profil := ""
		for _, t := range teile {
			if strings.HasPrefix(t, "--user-data-dir=") {
				profil = t
			}
		}
		if profil != "" && !strings.Contains(profil, "kai-kiosk-chromium") {
			continue // anderer Chromium (nicht der Kiosk)
		}
		arten[prozessArt(teile)]++
	}
	return arten
}

func artenText(a map[string]int) string {
	if len(a) == 0 {
		return "keine"
	}
	keys := make([]string, 0, len(a))
	for k := range a {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	teile := make([]string, 0, len(keys))
	for _, k := range keys {
		teile = append(teile, fmt.Sprintf("%s %d", k, a[k]))
	}
	return strings.Join(teile, ", ")
}

// artenUnterschied: was im Hänger fehlt bzw. dazugekommen ist, gegenüber dem letzten Stand, als die Seite noch lebte.
func artenUnterschied(vorher, jetzt map[string]int) string {
	var weg, neu []string
	keys := map[string]bool{}
	for k := range vorher {
		keys[k] = true
	}
	for k := range jetzt {
		keys[k] = true
	}
	ks := make([]string, 0, len(keys))
	for k := range keys {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	for _, k := range ks {
		d := jetzt[k] - vorher[k]
		if d < 0 {
			weg = append(weg, fmt.Sprintf("%s %d", k, -d))
		} else if d > 0 {
			neu = append(neu, fmt.Sprintf("%s %d", k, d))
		}
	}
	if len(weg) == 0 && len(neu) == 0 {
		return "gleich wie vorher"
	}
	s := ""
	if len(weg) > 0 {
		s = "fehlt: " + strings.Join(weg, ", ")
	}
	if len(neu) > 0 {
		if s != "" {
			s += "; "
		}
		s += "neu: " + strings.Join(neu, ", ")
	}
	return s
}

// Letzter Stand der Prozessarten, solange die Seite lebte (jede Minute fortgeschrieben).
var (
	artenMu      sync.Mutex
	artenLebend  map[string]int
	artenLebendT time.Time
)

var leseArten = func() map[string]int { return prozessArten("/proc") }

func artenMerken(jetzt time.Time) {
	a := leseArten()
	artenMu.Lock()
	artenLebend, artenLebendT = a, jetzt
	artenMu.Unlock()
}

// artenBefund: Zeile für das Protokoll beim Hänger.
func artenBefund() string {
	jetzt := leseArten()
	artenMu.Lock()
	vorher, t := artenLebend, artenLebendT
	artenMu.Unlock()
	s := "Chromium-Prozesse jetzt: " + artenText(jetzt)
	if vorher != nil {
		s += fmt.Sprintf(" · zuletzt lebend (%s): %s · %s", t.Local().Format("15:04"), artenText(vorher), artenUnterschied(vorher, jetzt))
	}
	return s
}

// ---------------------------------------------------------------------------------------------
// Netz in dem Moment
// ---------------------------------------------------------------------------------------------

// standardGateway aus /proc/net/route (Zieladresse 00000000), "" = keins.
func standardGateway(inhalt string) string {
	for _, z := range strings.Split(inhalt, "\n")[1:] {
		f := strings.Fields(z)
		if len(f) < 3 || f[1] != "00000000" {
			continue
		}
		var g uint32
		if _, err := fmt.Sscanf(f[2], "%X", &g); err != nil || g == 0 {
			continue
		}
		return fmt.Sprintf("%d.%d.%d.%d", byte(g), byte(g>>8), byte(g>>16), byte(g>>24))
	}
	return ""
}

func dauerMs(t0 time.Time) string { return fmt.Sprintf("%d ms", time.Since(t0).Milliseconds()) }

// netzBefund prüft Gateway, Namensauflösung und KAI (/api/ping), je mit kurzer Frist.
var netzBefund = func(kaiURL string) string {
	var teile []string
	b, _ := os.ReadFile("/proc/net/route")
	if gw := standardGateway(string(b)); gw == "" {
		teile = append(teile, "Router: kein Standard-Gateway")
	} else {
		t0 := time.Now()
		ok := false
		for _, port := range []string{"80", "443", "53"} {
			c, err := net.DialTimeout("tcp", net.JoinHostPort(gw, port), 2*time.Second)
			if err == nil {
				c.Close()
				ok = true
				break
			}
			if strings.Contains(err.Error(), "refused") { // abgewiesen = erreichbar
				ok = true
				break
			}
		}
		teile = append(teile, fmt.Sprintf("Router %s: %s (%s)", gw, map[bool]string{true: "erreichbar", false: "NICHT erreichbar"}[ok], dauerMs(t0)))
	}
	u, err := url.Parse(strings.TrimSpace(kaiURL))
	if err != nil || u.Host == "" {
		return strings.Join(append(teile, "KAI-Adresse unbekannt"), " · ")
	}
	t0 := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	addrs, err := net.DefaultResolver.LookupHost(ctx, u.Hostname())
	cancel()
	if err != nil {
		teile = append(teile, fmt.Sprintf("DNS %s: FEHLER %v (%s)", u.Hostname(), err, dauerMs(t0)))
	} else {
		teile = append(teile, fmt.Sprintf("DNS %s: %s (%s)", u.Hostname(), strings.Join(addrs, ", "), dauerMs(t0)))
	}
	t0 = time.Now()
	ping := strings.TrimRight(u.Scheme+"://"+u.Host+strings.TrimSuffix(u.Path, "/"), "/") + "/api/ping"
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Get(ping)
	if err != nil {
		teile = append(teile, fmt.Sprintf("KAI /api/ping: FEHLER %v (%s)", err, dauerMs(t0)))
	} else {
		resp.Body.Close()
		teile = append(teile, fmt.Sprintf("KAI /api/ping: %d (%s)", resp.StatusCode, dauerMs(t0)))
	}
	return strings.Join(teile, " · ")
}

// ---------------------------------------------------------------------------------------------
// Chromium-Protokoll (kiosk-browser.sh leitet ab 0.1.48 stderr nach <home>/.config/kai-kiosk-chromium.log)
// ---------------------------------------------------------------------------------------------

// chromiumLogPfad: neben dem Profil des laufenden Browsers (user-data-dir aus dessen Befehlszeile), sonst übliche Orte.
func chromiumLogPfad(proc string) string {
	eintraege, _ := filepath.Glob(filepath.Join(proc, "[0-9]*", "cmdline"))
	for _, c := range eintraege {
		b, err := os.ReadFile(c)
		if err != nil {
			continue
		}
		for _, t := range befehlsTeile(b) {
			if strings.HasPrefix(t, "--user-data-dir=") && strings.Contains(t, "kai-kiosk-chromium") {
				return strings.TrimPrefix(t, "--user-data-dir=") + ".log"
			}
		}
	}
	for _, p := range []string{"/home/kiosk/.config/kai-kiosk-chromium.log", "/home/pi/.config/kai-kiosk-chromium.log"} {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

// logAuszug: die letzten Warn-/Fehlerzeilen (höchstens n Zeilen, höchstens max Zeichen).
func logAuszug(inhalt string, n, max int) string {
	var treffer []string
	for _, z := range strings.Split(inhalt, "\n") {
		l := strings.ToLower(z)
		if strings.Contains(z, ":ERROR:") || strings.Contains(z, ":FATAL:") || strings.Contains(z, ":WARNING:") ||
			strings.Contains(l, "crash") || strings.Contains(l, "gpu") || strings.Contains(l, "network service") || strings.Contains(l, "killed") {
			treffer = append(treffer, strings.TrimSpace(z))
		}
	}
	if len(treffer) > n {
		treffer = treffer[len(treffer)-n:]
	}
	s := strings.Join(treffer, "\n")
	if len(s) > max {
		s = "…" + s[len(s)-max:]
	}
	return s
}

func chromiumLogBefund() string {
	p := chromiumLogPfad("/proc")
	if p == "" {
		return "Chromium-Protokoll: keines gefunden"
	}
	f, err := os.Open(p)
	if err != nil {
		return "Chromium-Protokoll: " + err.Error()
	}
	defer f.Close()
	st, _ := f.Stat()
	ab := int64(0)
	if st != nil && st.Size() > 256*1024 {
		ab = st.Size() - 256*1024
	}
	buf := make([]byte, 256*1024)
	n, _ := f.ReadAt(buf, ab)
	a := logAuszug(string(buf[:n]), 30, 2000)
	if a == "" {
		return "Chromium-Protokoll: keine Warnungen oder Fehler"
	}
	return "Chromium-Protokoll (Auszug):\n" + a
}

// ---------------------------------------------------------------------------------------------
// Bildschirmfoto — NUR an der Anmeldemaske (letztes Lebenszeichen: niemand angemeldet), sonst nie
// ---------------------------------------------------------------------------------------------

// bildschirmfoto: JPEG des Bildschirms :0, verkleinert; nil = kein Werkzeug/kein Zugriff.
var bildschirmfoto = func() ([]byte, string) {
	env := append(os.Environ(), "DISPLAY=:0")
	for _, xa := range []string{"/var/run/lightdm/root/:0", "/home/kiosk/.Xauthority", "/home/pi/.Xauthority"} {
		if _, err := os.Stat(xa); err == nil {
			env = append(env, "XAUTHORITY="+xa)
			break
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	versuche := [][]string{
		{"import", "-silent", "-window", "root", "-resize", "960x", "-quality", "70", "jpg:-"},
		{"sh", "-c", "xwd -root -silent | convert xwd:- -resize 960x -quality 70 jpg:-"},
	}
	var fehler []string
	for _, v := range versuche {
		if _, err := exec.LookPath(v[0]); err != nil {
			fehler = append(fehler, v[0]+" fehlt")
			continue
		}
		cmd := exec.CommandContext(ctx, v[0], v[1:]...)
		cmd.Env = env
		out, err := cmd.Output()
		if err == nil && len(out) > 1000 {
			return out, ""
		}
		fehler = append(fehler, fmt.Sprintf("%s: %v", v[0], err))
	}
	return nil, strings.Join(fehler, "; ")
}

func (a *App) bildschirmfotoSenden(jpg []byte, anlass string) error {
	cfg := a.getCfg()
	base := strings.TrimRight(strings.TrimSpace(cfg.KaiURL), "/")
	token := strings.TrimSpace(cfg.DeviceToken)
	if base == "" || token == "" {
		return fmt.Errorf("nicht gekoppelt")
	}
	body, _ := json.Marshal(map[string]string{"anlass": anlass, "bild": base64.StdEncoding.EncodeToString(jpg)})
	req, err := http.NewRequest("POST", base+"/api/edge/bildschirmfoto", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Edge-Token", token)
	resp, err := (&http.Client{Timeout: 20 * time.Second}).Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("KAI antwortet %d", resp.StatusCode)
	}
	return nil
}

// haengerDiagnose: alles zusammen, im Hintergrund (blockiert den Wächter nicht). angemeldet = laut letztem Lebenszeichen.
func (a *App) haengerDiagnose(angemeldet bool) {
	logEvent("warn", "Hänger-Diagnose: "+artenBefund())
	logEvent("warn", "Hänger-Diagnose Netz: "+netzBefund(a.getCfg().KaiURL))
	logEvent("warn", "Hänger-Diagnose "+chromiumLogBefund())
	if angemeldet {
		logEvent("info", "Hänger-Diagnose: kein Bildschirmfoto — es war jemand angemeldet")
		return
	}
	jpg, grund := bildschirmfoto()
	if jpg == nil {
		logEvent("info", "Hänger-Diagnose: kein Bildschirmfoto ("+grund+")")
		return
	}
	if err := a.bildschirmfotoSenden(jpg, "Seite meldet sich nicht"); err != nil {
		logEvent("info", "Hänger-Diagnose: Bildschirmfoto nicht gesendet ("+err.Error()+")")
		return
	}
	logEvent("warn", "Hänger-Diagnose: Bildschirmfoto an KAI gesendet (Monitoring → Kiosk)")
}
