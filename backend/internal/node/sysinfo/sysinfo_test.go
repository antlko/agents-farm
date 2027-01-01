package sysinfo

import "testing"

func TestParseMeminfo(t *testing.T) {
	m := ParseMeminfo("MemTotal:       16384000 kB\nMemFree: 100 kB\nMemAvailable:    8192000 kB\n")
	if m.TotalMB != 16000 || m.FreeMB != 8000 {
		t.Fatalf("%+v", m)
	}
}

func TestParseMeminfoSplitsTheFileCache(t *testing.T) {
	// MemAvailable counts the file cache as free; MemFree does not
	m := ParseMeminfo("MemTotal: 12000000 kB\nMemFree: 1000000 kB\nMemAvailable: 11000000 kB\n")
	if m.FreeMB != 10742 || m.CacheMB != 9765 || !m.CacheKnown {
		t.Fatalf("%+v", m)
	}
	// no cache is a value (0), not an absent one
	if m := ParseMeminfo("MemTotal: 2048 kB\nMemFree: 1024 kB\nMemAvailable: 1024 kB\n"); m.CacheMB != 0 || !m.CacheKnown {
		t.Fatalf("%+v", m)
	}
	// MemAvailable below MemFree is never a negative cache
	if m := ParseMeminfo("MemTotal: 4096 kB\nMemFree: 3072 kB\nMemAvailable: 1024 kB\n"); m.CacheMB != 0 || !m.CacheKnown || m.FreeMB != 1 {
		t.Fatalf("%+v", m)
	}
	// without MemFree the split is unknown, and FreeMB still means MemAvailable
	if m := ParseMeminfo("MemTotal: 16384000 kB\nMemAvailable: 8192000 kB\n"); m.CacheKnown || m.FreeMB != 8000 {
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
