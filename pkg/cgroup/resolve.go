package cgroup

import (
	"fmt"

	"golang.org/x/sys/unix"
)

// ResolveMajorMinor 返回 preferred（非空时透传），否则从 path 所在文件系统
// 的 st_dev 推导 major:minor。
//
// 为什么需要（2026-11-17）：kind 测试集群的 LocalPool 是手搓的目录
// （/var/lib/lorydb-verify），discovery 只扫 /sys/block 真块设备、
// 手搓池的 MajorMinor 恒为空 → NodePublish 的 `if majorMinor != ""`
// 整段跳过 → io.max 永远不写。池目录 st_dev 就是它承载文件系统的设备，
// io.max 按设备限流，语义正确。
func ResolveMajorMinor(preferred, path string) (string, error) {
	if preferred != "" {
		return preferred, nil
	}
	var st unix.Stat_t
	if err := unix.Stat(path, &st); err != nil {
		return "", fmt.Errorf("stat %s for major:minor: %w", path, err)
	}
	return fmt.Sprintf("%d:%d", unix.Major(st.Dev), unix.Minor(st.Dev)), nil
}
