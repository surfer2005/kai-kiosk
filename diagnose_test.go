package main

// Momentaufnahme und neue Ereignisse des Browser-Wächters (ab 0.1.47).

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDiagnoseText(t *testing.T) {
	mem := map[string]int64{"MemTotal": 3984588, "MemAvailable": 1258291, "SwapTotal": 1048572, "SwapFree": 943714}
	got := diagnoseText(mem, 14, 1630, 210, 190000, 0.41, nil)
	for _, teil := range []string{"Speicher frei 1,2 von 3,8 GB", "Swap frei 0,9 von 1,0 GB", "Chromium 14 Prozesse 1.630 MB",
		"KAI-Seite 210 MB", "Gerät läuft seit 2 T 4 Std.", "Last 0,41", "kein Speichermangel"} {
		if !strings.Contains(got, teil) {
			t.Fatalf("fehlt %q in %q", teil, got)
		}
	}
	if g := diagnoseText(map[string]int64{}, 0, 0, 0, 0, 0, []string{"Out of memory: Killed process 1 (chromium)"}); !strings.Contains(g, "Chromium läuft nicht") || !strings.Contains(g, "Killed process") {
		t.Fatalf("ohne Chromium/mit OOM: %q", g)
	}
}

func TestKernelZeilen(t *testing.T) {
	text := "usb 1-1: new device\nOut of memory: Killed process 4242 (chromium) total-vm:...\nchromium[999]: segfault at 0 ip 0\n" +
		"eth0: link up\nfirefox[1]: segfault at 0\n"
	z := kernelZeilen(text)
	if len(z) != 2 || !strings.Contains(z[0], "Out of memory") || !strings.Contains(z[1], "chromium[999]") {
		t.Fatalf("%v", z)
	}
}

func TestChromiumSpeicher(t *testing.T) {
	d := t.TempDir()
	mach := func(pid, comm, rss string) {
		_ = os.MkdirAll(filepath.Join(d, pid), 0o755)
		_ = os.WriteFile(filepath.Join(d, pid, "comm"), []byte(comm+"\n"), 0o644)
		_ = os.WriteFile(filepath.Join(d, pid, "status"), []byte("Name:\t"+comm+"\nVmRSS:\t"+rss+" kB\n"), 0o644)
	}
	mach("10", "chromium", "512000")
	mach("11", "chromium-browse", "512000")
	mach("12", "bash", "4000")
	if n, mb := chromiumSpeicher(d); n != 2 || mb != 1000 {
		t.Fatalf("n=%d mb=%d", n, mb)
	}
}

func TestStilleMeldenUndZurueck(t *testing.T) {
	w := &browserWaechter{}
	t0 := time.Date(2026, 12, 10, 1, 0, 0, 0, time.UTC)
	if ja, _ := w.stilleMelden(t0); ja {
		t.Fatal("ohne je ein Lebenszeichen nie melden")
	}
	w.lebt(t0, false)
	if ja, _ := w.stilleMelden(t0.Add(2 * time.Minute)); ja {
		t.Fatal("vor 3 Min.")
	}
	if ja, still := w.stilleMelden(t0.Add(3 * time.Minute)); !ja || still != 3*time.Minute {
		t.Fatal("ab 3 Min. einmal melden")
	}
	if ja, _ := w.stilleMelden(t0.Add(4 * time.Minute)); ja {
		t.Fatal("nur einmal je Stille")
	}
	if war := w.lebt(t0.Add(7*time.Minute), false); war != 7*time.Minute {
		t.Fatalf("zurück nach gemeldeter Stille: %v", war)
	}
	if war := w.lebt(t0.Add(8*time.Minute), false); war != 0 {
		t.Fatalf("normales Lebenszeichen: %v", war)
	}
}

func TestBrowserWechselOhneWaechter(t *testing.T) {
	pidMu.Lock()
	letztePid, selbstBeendet = 0, false
	pidMu.Unlock()
	if browserWechsel(100) {
		t.Fatal("erster Blick ist kein Wechsel")
	}
	if browserWechsel(100) || browserWechsel(0) {
		t.Fatal("gleich bzw. gerade keiner")
	}
	if !browserWechsel(200) {
		t.Fatal("neuer Browser ohne Wächter = Absturz/geschlossen")
	}
	pidMu.Lock()
	selbstBeendet = true
	pidMu.Unlock()
	if browserWechsel(300) {
		t.Fatal("vom Wächter neu gestartet zählt nicht")
	}
}
