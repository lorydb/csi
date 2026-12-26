package discovery

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func mustMkdirAll(t *testing.T, p string) {
	t.Helper()
	if err := os.MkdirAll(p, 0755); err != nil {
		t.Fatalf("mkdir %s: %v", p, err)
	}
}

func mustWriteFile(t *testing.T, p, content string) {
	t.Helper()
	if err := os.WriteFile(p, []byte(content), 0644); err != nil {
		t.Fatalf("write %s: %v", p, err)
	}
}

func TestIsVirtualDevice(t *testing.T) {
	cases := map[string]bool{
		"zram0":   true,
		"loop0":   true,
		"dm-0":    true,
		"ram0":    true,
		"sr0":     true,
		"md0":     true,
		"nvme0n1": false,
		"sda":     false,
	}
	for name, want := range cases {
		if got := isVirtualDevice(name); got != want {
			t.Errorf("isVirtualDevice(%q)=%v want %v", name, got, want)
		}
	}
}

func TestDevicePartitions(t *testing.T) {
	sys := t.TempDir()
	mustMkdirAll(t, filepath.Join(sys, "nvme0n1", "nvme0n1p1"))
	mustMkdirAll(t, filepath.Join(sys, "nvme0n1", "nvme0n1p2"))
	mustMkdirAll(t, filepath.Join(sys, "nvme0n1", "queue"))
	mustMkdirAll(t, filepath.Join(sys, "nvme1n1"))
	mustMkdirAll(t, filepath.Join(sys, "sda", "sda1"))
	mustMkdirAll(t, filepath.Join(sys, "vda"))

	got := devicePartitions(sys, "nvme0n1")
	if len(got) != 2 || got[0] != "nvme0n1p1" || got[1] != "nvme0n1p2" {
		t.Errorf("nvme0n1 partitions=%v want [nvme0n1p1 nvme0n1p2]", got)
	}
	if got := devicePartitions(sys, "nvme1n1"); len(got) != 0 {
		t.Errorf("nvme1n1 partitions=%v want none", got)
	}
	if got := devicePartitions(sys, "sda"); len(got) != 1 || got[0] != "sda1" {
		t.Errorf("sda partitions=%v want [sda1]", got)
	}
	if got := devicePartitions(sys, "vda"); len(got) != 0 {
		t.Errorf("vda partitions=%v want none", got)
	}
}

func TestSkipReason(t *testing.T) {
	sys := t.TempDir()
	mustMkdirAll(t, filepath.Join(sys, "nvme0n1", "nvme0n1p1"))
	mustMkdirAll(t, filepath.Join(sys, "nvme1n1"))
	mustMkdirAll(t, filepath.Join(sys, "sdb"))
	mustMkdirAll(t, filepath.Join(sys, "sdc"))
	mustMkdirAll(t, filepath.Join(sys, "sdd", "holders", "dm-0"))
	mustMkdirAll(t, filepath.Join(sys, "zram0"))
	mustMkdirAll(t, filepath.Join(sys, "loop0"))
	mustMkdirAll(t, filepath.Join(sys, "vda"))

	tmp := t.TempDir()
	swaps := filepath.Join(tmp, "swaps")
	mustWriteFile(t, swaps, "Filename\t\t\t\tType\t\tSize\t\tUsed\t\tPriority\n/dev/sdb                               partition\t2097152\t\t0\t\t-3\n")
	mountinfo := filepath.Join(tmp, "mountinfo")
	mustWriteFile(t, mountinfo,
		"36 35 98:0 / /mnt/data rw,noatime shared:1 - ext4 /dev/sdc rw\n"+
			"37 35 98:1 / / rw shared:2 - ext4 /dev/nvme0n1p1 rw\n")

	cases := []struct {
		name string
		want string
	}{
		{"zram0", "virtual device"},
		{"loop0", "virtual device"},
		{"nvme0n1", "device has partitions"},
		{"sdb", "active swap device"},
		{"sdc", "already mounted"},
		{"sdd", "claimed by dm-0"},
		{"nvme1n1", ""},
		{"vda", ""},
	}
	for _, c := range cases {
		got := skipReason(sys, mountinfo, swaps, c.name)
		if c.want == "" {
			if got != "" {
				t.Errorf("skipReason(%q)=%q want empty", c.name, got)
			}
			continue
		}
		if !strings.Contains(got, c.want) {
			t.Errorf("skipReason(%q)=%q want contains %q", c.name, got, c.want)
		}
	}
}

func TestEnsureDiskMountedRefusesInUseDevice(t *testing.T) {
	_, err := EnsureDiskMounted(BlockDevice{Name: "loop0", Path: "/dev/loop0", Type: DiskTypeSSD})
	if err == nil || !strings.Contains(err.Error(), "refusing to mount") {
		t.Fatalf("EnsureDiskMounted(loop0) err=%v want refusing to mount", err)
	}
}
