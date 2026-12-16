package cgroup

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// resolveWholeDisk 把 "major:minor"（可能是分区）归并到其整盘号。
//
// 为什么需要（2026-11-17 实测）：cgroup v2 io.max 的节流挂在块设备的
// request queue 上；分区与整盘共享队列，内核要求配置必须 targeting 整盘。
// 本环境内核（7.0.0-42-generic）对分区号写 io.max 直接回 ENODEV
// （259:0 nvme1n1 可写，259:1/259:4 分区被拒），而 st_dev 给的恰恰是
// 承载目录文件系统的分区号。映射关系从 sysfs 读：
//
//	/sys/dev/block/259:4 -> .../nvme0n1/nvme0n1p1   （分区：指向盘内子目录）
//	/sys/block/nvme0n1/dev -> "259:3"               （整盘号）
//
// 已是整盘时原样返回。
func resolveWholeDisk(dev string) (string, error) {
	link, err := os.Readlink(filepath.Join("/sys/dev/block", dev))
	if err != nil {
		return "", fmt.Errorf("readlink /sys/dev/block/%s: %w", dev, err)
	}
	// link 形如 ../../devices/.../nvme0n1/nvme0n1p1（分区）或
	// ../../devices/.../nvme0n1/nvme0n1（整盘）。
	name := filepath.Base(link)
	if _, err := os.Stat(filepath.Join("/sys/block", name)); err == nil {
		return dev, nil // 本身就是整盘
	}
	// 找父盘：/sys/block/* 下存在同名分区项的即为父盘。
	disks, err := os.ReadDir("/sys/block")
	if err != nil {
		return "", fmt.Errorf("readdir /sys/block: %w", err)
	}
	for _, d := range disks {
		if _, err := os.Stat(filepath.Join("/sys/block", d.Name(), name)); err == nil {
			diskDev, err := os.ReadFile(filepath.Join("/sys/block", d.Name(), "dev"))
			if err != nil {
				return "", fmt.Errorf("read /sys/block/%s/dev: %w", d.Name(), err)
			}
			return strings.TrimSpace(string(diskDev)), nil
		}
	}
	return "", fmt.Errorf("no parent disk found for partition %s (%s)", dev, name)
}
