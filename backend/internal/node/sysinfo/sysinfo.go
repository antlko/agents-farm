// Package sysinfo reads machine facts for hello, heartbeat and doctor:
// RAM and free disk. Linux and macOS only (Windows runs the Linux build in WSL2).
package sysinfo

import (
	"bufio"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"syscall"
)

// Mem is memory in MB.
type Mem struct {
	TotalMB, FreeMB int
	// CacheMB is the file cache inside FreeMB (MemAvailable - MemFree, at least 0);
	// CacheKnown is false when the system does not say (macOS).
	CacheMB    int
	CacheKnown bool
}

// Memory returns total and available RAM; zeros when unknown.
func Memory() Mem {
	switch runtime.GOOS {
	case "linux":
		b, err := os.ReadFile("/proc/meminfo")
		if err != nil {
			return Mem{}
		}
		return ParseMeminfo(string(b))
	case "darwin":
		var m Mem
		if out, err := exec.Command("sysctl", "-n", "hw.memsize").Output(); err == nil {
			if n, err := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64); err == nil {
				m.TotalMB = int(n >> 20)
			}
		}
		if out, err := exec.Command("vm_stat").Output(); err == nil {
			m.FreeMB = ParseVMStat(string(out))
		}
		return m
	}
	return Mem{}
}

// ParseMeminfo reads MemTotal and MemAvailable (FreeMB) from /proc/meminfo text, and with
// MemFree also the file cache that MemAvailable counts as free.
func ParseMeminfo(s string) Mem {
	var m Mem
	var freeKB, availKB int
	var haveFree, haveAvail bool
	sc := bufio.NewScanner(strings.NewReader(s))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 2 {
			continue
		}
		kb, _ := strconv.Atoi(f[1])
		switch f[0] {
		case "MemTotal:":
			m.TotalMB = kb / 1024
		case "MemAvailable:":
			m.FreeMB = kb / 1024
			availKB, haveAvail = kb, true
		case "MemFree:":
			freeKB, haveFree = kb, true
		}
	}
	if haveFree && haveAvail {
		m.CacheMB, m.CacheKnown = max(0, (availKB-freeKB)/1024), true
	}
	return m
}

// ParseVMStat estimates available memory (free + inactive + speculative
// pages) from macOS `vm_stat` output, in MB.
func ParseVMStat(s string) int {
	page := 4096
	pages := 0
	sc := bufio.NewScanner(strings.NewReader(s))
	for sc.Scan() {
		line := sc.Text()
		if strings.Contains(line, "page size of") {
			for _, w := range strings.Fields(line) {
				if n, err := strconv.Atoi(w); err == nil {
					page = n
				}
			}
			continue
		}
		name, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		switch strings.TrimSpace(name) {
		case "Pages free", "Pages inactive", "Pages speculative":
			n, _ := strconv.Atoi(strings.TrimSuffix(strings.TrimSpace(val), "."))
			pages += n
		}
	}
	return pages * page >> 20
}

// DiskFreeMB is the free space (for an ordinary user) of the filesystem of path.
func DiskFreeMB(path string) int {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0
	}
	return int(uint64(st.Bavail) * uint64(st.Bsize) >> 20)
}

// IsWSL2 reports whether this Linux runs inside WSL2.
func IsWSL2() bool {
	if runtime.GOOS != "linux" {
		return false
	}
	b, err := os.ReadFile("/proc/version")
	return err == nil && strings.Contains(strings.ToLower(string(b)), "microsoft")
}

// DirSizeMB sums the size of regular files under dir.
func DirSizeMB(dir string) int {
	var total int64
	_ = walk(dir, func(n int64) { total += n })
	return int(total >> 20)
}

// DirBytes sums the size of regular files under dir.
func DirBytes(dir string) int64 {
	var total int64
	_ = walk(dir, func(n int64) { total += n })
	return total
}

// DiskUsedPercent is how full the filesystem of path is (0 when unknown).
func DiskUsedPercent(path string) int {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil || st.Blocks == 0 {
		return 0
	}
	used := uint64(st.Blocks) - uint64(st.Bavail)
	return int(used * 100 / uint64(st.Blocks))
}
