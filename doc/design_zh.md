# 共享磁盘 Local PV CSI 驱动设计

## 1. 概述
该 CSI 驱动通过在多个 Pod 之间共享物理磁盘来管理本地存储。它不是像 LVM 那样对磁盘进行分区，而是在预先格式化的文件系统上使用子目录。通过针对每个 Pod 的底层块设备上的 Cgroups v2 强制执行 IO 隔离。

## 2. 架构

```mermaid
graph TD
    K8s[Kubernetes API] <--> Ctrl[CSI Controller]
    K8s <--> Node[CSI Node Agent]
    
    subgraph "Worker Node"
    Node -->|扫描| Disks[物理磁盘 /dev/nvme...]
    Node -->|管理| FS[文件系统挂载点 /mnt/lorydb/ssd/...]
    Node -->|应用| CG[Cgroups v2 io.max]
    
    subgraph "共享存储池"
    FS -->|子目录| MySQL1[MySQL Pod 1 数据]
    FS -->|子目录| MySQL2[MySQL Pod 2 数据]
    end
    end
```

### 2.1 核心概念
- **存储池 (Storage Pool)**: 格式化并挂载在特定路径（例如 `/mnt/lorydb/ssd-0`）的物理磁盘。
- **共享卷 (Shared Volume)**: 分配给 PVC 的存储池内的子目录。
- **IO 隔离**: 使用 Cgroup v2 `io` 控制器限制 Pod 对 *共享* 块设备的访问。

## 3. 组件设计

### 3.1 节点代理 (Node Agent - DaemonSet)
- **磁盘发现**: 自动识别 SSD/HDD，如果是原始磁盘则进行格式化，并将其挂载到托管根目录（例如 `/var/lib/lorydb/disks/`）。
- **容量报告**: 通过 `LocalPool` CRD 报告每个存储池的总空间/剩余空间。
- **IO 强制执行**: 在 `NodePublishVolume` 中，它识别物理磁盘的 major:minor，并将 `io.max` 应用于 Pod 的 cgroup。

### 3.2 控制器 (Controller - Deployment)
- **调度**: 使用 `WaitForFirstConsumer` 确保在 Pod 调度的节点上分配卷。
- **配置**: 创建 `LocalVolume` CRD，节点代理获取该 CRD 以创建目录。

## 4. IO 隔离机制
即使多个 Pod 共享 `/dev/nvme0n1`，Cgroups v2 也允许在该特定设备上设置每个 cgroup 的限制。

**示例**:
- Pod A: `253:0 rbps=100M wbps=50M`
- Pod B: `253:0 rbps=20M wbps=10M`
内核确保即使 Pod A 处于空闲状态，Pod B 的读取速度也不会超过 20MB/s。

## 5. StorageClass 参数
```yaml
parameters:
  diskType: "ssd"      # ssd 或 hdd
  io.max.rbps: "100M"
  io.max.wbps: "50M"
```
