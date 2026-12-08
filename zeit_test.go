package main

import (
	"testing"
	"time"
	"unsafe"
)

func TestRtcAus(t *testing.T) {
	z := rtcAus(time.Date(2026, 12, 8, 4, 5, 6, 0, time.FixedZone("CET", 3600)))
	// 04:05:06 Ortszeit (+1) = 03:05:06 Weltzeit
	if z.Hour != 3 || z.Min != 5 || z.Sec != 6 || z.Mday != 8 || z.Mon != 11 || z.Year != 126 || z.Yday != 341 {
		t.Fatalf("falsch: %+v", z)
	}
	if unsafe.Sizeof(z) != 36 {
		t.Fatalf("struct rtc_time muss 36 Byte haben, ist %d", unsafe.Sizeof(z))
	}
}
