package discovery

import (
	"fmt"
	"io/ioutil"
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

func DiscoverDevices() ([]BlockDevice, error) {
	devices := []BlockDevice{}

	files, err := ioutil.ReadDir("/sys/block")
	if err != nil {
		return nil, err
	}

	for _, f := range files {
		name := f.Name()

		if strings.HasPrefix(name, "loop") ||
			strings.HasPrefix(name, "ram") ||
			strings.HasPrefix(name, "dm-") ||
			strings.HasPrefix(name, "sr") {
			continue
		}

		// Get Type
		rotationalPath := filepath.Join("/sys/block", name, "queue/rotational")
		rotationalBytes, err := ioutil.ReadFile(rotationalPath)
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
		sizeBytes, err := ioutil.ReadFile(sizePath)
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
		devBytes, err := ioutil.ReadFile(devPath)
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
		// Try format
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
