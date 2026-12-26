package discovery

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

type DiskType string

const (
	DiskTypeSSD DiskType = "ssd"
	DiskTypeHDD DiskType = "hdd"
)

type BlockDevice struct {
	Name       string
	Path       string
	Type       DiskType
	Size       int64
	MajorMinor string
}

const MountRoot = "/var/lib/lorydb/disks"

// Host paths used by DiscoverDevices/EnsureDiskMounted. Helpers take them as
// arguments so the safety rules can be unit-tested without touching the host.
const (
	sysBlockRoot      = "/sys/block"
	procMountInfoPath = "/proc/self/mountinfo"
	procSwapsPath     = "/proc/swaps"
)

// isVirtualDevice reports whether name is a virtual/in-memory block device that
// must never be treated as a raw data-disk pool member.
func isVirtualDevice(name string) bool {
	for _, p := range []string{"loop", "ram", "dm-", "sr", "zram", "md", "nbd", "rbd", "mtdblock", "fd"} {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// devicePartitions returns the partition block names found under
// <sysBlock>/<name> (e.g. nvme0n1 -> nvme0n1p1, sda -> sda1).
//
// Any disk that already carries partitions is in use (OS disk, data disk, ...)
// and must not be opened/mounted as a whole-disk pool member: the kernel will
// refuse it with EBUSY and print "<dev>: Can't open blockdev" on every attempt.
func devicePartitions(sysBlock, name string) []string {
	entries, err := os.ReadDir(filepath.Join(sysBlock, name))
	if err != nil {
		return nil
	}
	parts := []string{}
	for _, e := range entries {
		child := e.Name()
		if child == name || !strings.HasPrefix(child, name) {
			continue
		}
		suffix := child[len(name):]
		// Partition naming: <disk><N> (sda1) or <disk>p<N> (nvme0n1p1).
		if suffix[0] >= '1' && suffix[0] <= '9' {
			parts = append(parts, child)
		} else if len(suffix) > 1 && suffix[0] == 'p' && suffix[1] >= '1' && suffix[1] <= '9' {
			parts = append(parts, child)
		}
	}
	return parts
}

// deviceInUse reports whether the block device is already claimed by something:
// device-mapper/md holder, active swap, or mounted filesystem.
func deviceInUse(sysBlock, mountInfoPath, swapsPath, name string) (bool, string) {
	devPath := "/dev/" + name

	// 1) holders (dm/md/multipath/... already claim this device)
	if entries, err := os.ReadDir(filepath.Join(sysBlock, name, "holders")); err == nil && len(entries) > 0 {
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		return true, "claimed by " + strings.Join(names, ",")
	}

	// 2) active swap (zram0/swapfile/swap partition)
	if f, err := os.Open(swapsPath); err == nil {
		defer f.Close()
		sc := bufio.NewScanner(f)
		first := true
		for sc.Scan() {
			if first { // header line: Filename Type Size Used Priority
				first = false
				continue
			}
			fields := strings.Fields(sc.Text())
			if len(fields) > 0 && fields[0] == devPath {
				return true, "active swap device"
			}
		}
	}

	// 3) already mounted (mountinfo source field after the " - " separator)
	if f, err := os.Open(mountInfoPath); err == nil {
		defer f.Close()
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			line := sc.Text()
			idx := strings.Index(line, " - ")
			if idx < 0 {
				continue
			}
			fields := strings.Fields(line[idx+3:])
			if len(fields) >= 2 && (fields[1] == devPath || strings.HasPrefix(fields[1], devPath+"p")) {
				return true, "already mounted"
			}
		}
	}

	return false, ""
}

// skipReason decides whether a block device must be skipped from the pool
// discovery. Empty string means the device looks like a free whole disk.
func skipReason(sysBlock, mountInfoPath, swapsPath, name string) string {
	if isVirtualDevice(name) {
		return "virtual device"
	}
	if parts := devicePartitions(sysBlock, name); len(parts) > 0 {
		return "device has partitions: " + strings.Join(parts, ",")
	}
	if inUse, why := deviceInUse(sysBlock, mountInfoPath, swapsPath, name); inUse {
		return why
	}
	return ""
}

func DiscoverDevices() ([]BlockDevice, error) {
	devices := []BlockDevice{}

	files, err := os.ReadDir(sysBlockRoot)
	if err != nil {
		return nil, err
	}

	for _, f := range files {
		name := f.Name()

		// Safety filter: never expose virtual devices, partitioned disks,
		// active swap devices or already-mounted disks as raw pool disks.
		if reason := skipReason(sysBlockRoot, procMountInfoPath, procSwapsPath, name); reason != "" {
			continue
		}

		// Get Type
		rotationalPath := filepath.Join("/sys/block", name, "queue/rotational")
		rotationalBytes, err := os.ReadFile(rotationalPath)
		if err != nil {
			continue
		}
		rotational := strings.TrimSpace(string(rotationalBytes))
		diskType := DiskTypeHDD
		if rotational == "0" {
			diskType = DiskTypeSSD
		}

		// Get Size
		sizePath := filepath.Join("/sys/block", name, "size")
		sizeBytes, err := os.ReadFile(sizePath)
		if err != nil {
			continue
		}
		var sectors int64
		fmt.Sscanf(strings.TrimSpace(string(sizeBytes)), "%d", &sectors)
		size := sectors * 512

		if size < 1024*1024*1024 {
			continue
		}

		// Get Major:Minor
		devPath := filepath.Join("/sys/block", name, "dev")
		devBytes, err := os.ReadFile(devPath)
		if err != nil {
			continue
		}
		majorMinor := strings.TrimSpace(string(devBytes))

		devices = append(devices, BlockDevice{
			Name:       name,
			Path:       "/dev/" + name,
			Type:       diskType,
			Size:       size,
			MajorMinor: majorMinor,
		})
	}

	return devices, nil
}

func EnsureDiskMounted(dev BlockDevice) (string, error) {
	// Defense in depth: DiscoverDevices already filters these out, but never
	// let a caller mount/format an in-use device (this path previously caused
	// both the EBUSY "Can't open blockdev" log storm and a risk of mkfs on
	// partitions/OS disks if blkid happened to fail).
	if reason := skipReason(sysBlockRoot, procMountInfoPath, procSwapsPath, dev.Name); reason != "" {
		return "", fmt.Errorf("refusing to mount %s: %s", dev.Path, reason)
	}

	mountPath := filepath.Join(MountRoot, string(dev.Type), dev.Name)
	if err := os.MkdirAll(mountPath, 0755); err != nil {
		return "", err
	}

	// Check if mounted
	cmd := exec.Command("mountpoint", "-q", mountPath)
	if err := cmd.Run(); err == nil {
		return mountPath, nil
	}

	// Format if needed
	// blkid returns 0 if formatted, 2 if not
	cmd = exec.Command("blkid", dev.Path)
	if err := cmd.Run(); err != nil {
		// Try format (only reached for clean, unused, whole disks)
		mkfsCmd := "mkfs.xfs"
		if dev.Type == DiskTypeHDD {
			mkfsCmd = "mkfs.ext4"
		}
		if out, err := exec.Command(mkfsCmd, dev.Path).CombinedOutput(); err != nil {
			return "", fmt.Errorf("failed to format %s: %v, out: %s", dev.Path, err, string(out))
		}
	}

	// Mount
	if out, err := exec.Command("mount", dev.Path, mountPath).CombinedOutput(); err != nil {
		return "", fmt.Errorf("failed to mount %s to %s: %v, out: %s", dev.Path, mountPath, err, string(out))
	}

	return mountPath, nil
}
