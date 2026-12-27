package sysinfo

import "testing"

func TestParseMeminfo(t *testing.T) {
	m := ParseMeminfo("MemTotal:       16384000 kB\nMemFree: 100 kB\nMemAvailable:    8192000 kB\n")
	if m.TotalMB != 16000 || m.FreeMB != 8000 {
		t.Fatalf("%+v", m)
	}
}

func TestParseVMStat(t *testing.T) {
	out := "Mach Virtual Memory Statistics: (page size of 16384 bytes)\nPages free:                               1000.\nPages inactive:                           3000.\nPages speculative:                        1000.\nPages active: 5.\n"
	if got := ParseVMStat(out); got != 5000*16384>>20 {
		t.Fatalf("%d", got)
	}
}

func TestDiskFree(t *testing.T) {
	if DiskFreeMB(t.TempDir()) <= 0 {
		t.Fatal("expected some free space")
	}
}
