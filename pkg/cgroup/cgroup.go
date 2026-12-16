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

// podCgroupRoots 是查找 Pod cgroup slice 的候选根目录，按常见度排序。
//
// 2026-11-17 修复（e2e 实测定位）：原实现只查 /sys/fs/cgroup/kubepods.slice，
// kind 节点上根本不存在该目录（kind 的 kubelet cgroup 根嵌在
// kubelet.slice/kubelet-kubepods.slice 下），walk 每步报错被静默跳过、
// 最终 "cgroup path not found" 又被 NodePublish 打成一行 Warning——
// 限额从未生效且无任何可见错误（"CSI 限流失效"案）。现按候选根逐个找，
// 全部落空再全树兜底；错误全部带路径，方便下次定位。
var podCgroupRoots = []string{
	"/sys/fs/cgroup/kubepods.slice",                     // 标准 systemd
	"/sys/fs/cgroup/kubepods",                           // cgroupfs driver
	"/sys/fs/cgroup/kubelet.slice/kubelet-kubepods.slice", // kind 嵌套布局
	"/sys/fs/cgroup", // 全树兜底（最贵，放最后）
}

// ApplyIOLimits applies IO limits to the Pod's cgroup
func ApplyIOLimits(podUID string, deviceMajorMinor string, limits IOLimits) error {
	cgroupPath, err := findPodCgroup(podUID)
	if err != nil {
		return fmt.Errorf("failed to find cgroup for pod %s: %v", podUID, err)
	}

	// 分区号必须归并到整盘：io.max 的节流挂在 request queue 上，分区与整盘
	// 共享队列；本内核（7.0.0-42）对分区号直接回 ENODEV（259:0 整盘可写、
	// 259:1/259:4 分区拒绝——2026-11-17 实测）。st_dev 给的是承载文件的
	// 分区号，这里解析回整盘号，语义不变（队列级限流覆盖其全部分区）。
	deviceMajorMinor, err = resolveWholeDisk(deviceMajorMinor)
	if err != nil {
		return fmt.Errorf("resolve whole disk for %s: %v", deviceMajorMinor, err)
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
		return fmt.Errorf("no io limits to apply (all zero) for pod %s", podUID)
	}

	content := fmt.Sprintf("%s %s", deviceMajorMinor, strings.Join(rules, " "))

	// Write to io.max
	// Note: Use O_WRONLY
	err = ioutil.WriteFile(ioMaxPath, []byte(content), 0644)
	if err != nil {
		return fmt.Errorf("failed to write io.max at %s: %v (content=%q)", ioMaxPath, err, content)
	}

	return nil
}

func findPodCgroup(podUID string) (string, error) {
	// Pod UID in systemd paths usually has dashes replaced by underscores
	targetName := "pod" + strings.ReplaceAll(podUID, "-", "_") + ".slice"

	var lastErr error
	for _, root := range podCgroupRoots {
		if _, err := os.Stat(root); err != nil {
			lastErr = err
			continue
		}
		found, err := walkForPodSlice(root, targetName)
		if err == nil && found != "" {
			return found, nil
		}
		if err != nil {
			lastErr = err
		}
	}
	if lastErr != nil {
		return "", fmt.Errorf("pod slice %s not found under any candidate root %v (last err: %v)", targetName, podCgroupRoots, lastErr)
	}
	return "", fmt.Errorf("pod slice %s not found under any candidate root %v", targetName, podCgroupRoots)
}

func walkForPodSlice(root, targetName string) (string, error) {
	var foundPath string
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if info.IsDir() && strings.HasSuffix(info.Name(), targetName) {
			foundPath = path
			return filepath.SkipDir // Found it, stop searching this branch
		}
		return nil
	})
	return foundPath, err
}
