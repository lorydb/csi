package cgroup

import (
	"fmt"
	"io/ioutil"
	"os"
	"path/filepath"
	"strings"
)

type IOLimits struct {
	ReadBPS   uint64
	WriteBPS  uint64
	ReadIOPS  uint64
	WriteIOPS uint64
}

// ApplyIOLimits applies IO limits to the Pod's cgroup
func ApplyIOLimits(podUID string, deviceMajorMinor string, limits IOLimits) error {
	cgroupPath, err := findPodCgroup(podUID)
	if err != nil {
		return fmt.Errorf("failed to find cgroup for pod %s: %v", podUID, err)
	}

	ioMaxPath := filepath.Join(cgroupPath, "io.max")
	
	// Check if io.max exists (Cgroup v2)
	if _, err := os.Stat(ioMaxPath); os.IsNotExist(err) {
		return fmt.Errorf("io.max not found at %s. Ensure Cgroups v2 is enabled", cgroupPath)
	}

	// Format: "major:minor rbps=... wbps=... riops=... wiops=..."
	var rules []string
	if limits.ReadBPS > 0 {
		rules = append(rules, fmt.Sprintf("rbps=%d", limits.ReadBPS))
	}
	if limits.WriteBPS > 0 {
		rules = append(rules, fmt.Sprintf("wbps=%d", limits.WriteBPS))
	}
	if limits.ReadIOPS > 0 {
		rules = append(rules, fmt.Sprintf("riops=%d", limits.ReadIOPS))
	}
	if limits.WriteIOPS > 0 {
		rules = append(rules, fmt.Sprintf("wiops=%d", limits.WriteIOPS))
	}

	if len(rules) == 0 {
		return nil
	}

	content := fmt.Sprintf("%s %s", deviceMajorMinor, strings.Join(rules, " "))
	
	// Write to io.max
	// Note: Use O_WRONLY
	err = ioutil.WriteFile(ioMaxPath, []byte(content), 0644)
	if err != nil {
		return fmt.Errorf("failed to write to io.max: %v", err)
	}

	return nil
}

func findPodCgroup(podUID string) (string, error) {
	// Pod UID in systemd paths usually has dashes replaced by underscores
	targetName := "pod" + strings.ReplaceAll(podUID, "-", "_") + ".slice"
	basePath := "/sys/fs/cgroup/kubepods.slice"

	var foundPath string
	err := filepath.Walk(basePath, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if info.IsDir() && strings.HasSuffix(info.Name(), targetName) {
			foundPath = path
			return filepath.SkipDir // Found it, stop searching this branch
		}
		return nil
	})

	if foundPath != "" {
		return foundPath, nil
	}

	if err != nil {
		return "", err
	}

	return "", fmt.Errorf("cgroup path not found for pod %s", podUID)
}
