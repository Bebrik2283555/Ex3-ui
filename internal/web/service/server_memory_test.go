package service

import (
	"testing"

	"github.com/shirou/gopsutil/v4/mem"
)

func TestLinuxUsedMemoryExcludesBuffersAndReclaimableCache(t *testing.T) {
	// Debian 12, htop 3.2.2. gopsutil includes SReclaimable in Cached.
	sample := &mem.VirtualMemoryStat{
		Total: 725676 << 10, Free: 51164 << 10, Available: 220284 << 10,
		Buffers: 12204 << 10, Cached: 273508 << 10, Sreclaimable: 40336 << 10,
	}
	if got := linuxUsedMemory(sample); got != 388800<<10 {
		t.Fatalf("used %d KiB, want 388800 KiB", got>>10)
	}
	partial := &mem.VirtualMemoryStat{Total: 2048 << 20, Available: 1920 << 20}
	if got := linuxUsedMemory(partial); got != 128<<20 {
		t.Fatalf("incomplete container counters: got %d, want 128 MiB", got)
	}
	skewed := &mem.VirtualMemoryStat{Total: 100, Free: 20, Cached: 90}
	if got := linuxUsedMemory(skewed); got != 80 {
		t.Fatalf("inconsistent cache: got %d, want 80", got)
	}
}
