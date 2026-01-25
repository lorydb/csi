# Shared Disk Local PV CSI Driver Design

## 1. Overview
This CSI driver manages local storage by sharing physical disks among multiple pods. Instead of partitioning disks (like LVM), it uses sub-directories on a pre-formatted filesystem. IO isolation is enforced via Cgroups v2 on the underlying block device for each pod.

## 2. Architecture

```mermaid
graph TD
    K8s[Kubernetes API] <--> Ctrl[CSI Controller]
    K8s <--> Node[CSI Node Agent]
    
    subgraph "Worker Node"
    Node -->|Scan| Disks[Physical Disks /dev/nvme...]
    Node -->|Manage| FS[Filesystem Mountpoints /mnt/lorydb/ssd/...]
    Node -->|Apply| CG[Cgroups v2 io.max]
    
    subgraph "Shared Storage Pool"
    FS -->|Subdir| MySQL1[MySQL Pod 1 Data]
    FS -->|Subdir| MySQL2[MySQL Pod 2 Data]
    end
    end
```

### 2.1 Core Concepts
- **Storage Pool**: A physical disk formatted and mounted at a specific path (e.g., `/mnt/lorydb/ssd-0`).
- **Shared Volume**: A sub-directory within a Storage Pool assigned to a PVC.
- **IO Isolation**: Throttling the pod's access to the *shared* block device using Cgroup v2 `io` controller.

## 3. Component Design

### 3.1 Node Agent (DaemonSet)
- **Disk Discovery**: Automatically identifies SSD/HDD, formats them if raw, and mounts them to a managed root (e.g., `/var/lib/lorydb/disks/`).
- **Capacity Reporting**: Reports total/free space of each storage pool via `LVMVolumeGroup` (renamed to `LocalPool`) CRDs.
- **IO Enforcement**: In `NodePublishVolume`, it identifies the major:minor of the physical disk and applies `io.max` to the pod's cgroup.

### 3.2 Controller (Deployment)
- **Scheduling**: Uses `WaitForFirstConsumer` to ensure volumes are provisioned on the node where the pod is scheduled.
- **Provisioning**: Creates a `LocalVolume` CRD which the Node Agent picks up to create a directory.

## 4. IO Isolation Mechanism
Even though multiple pods share `/dev/nvme0n1`, Cgroups v2 allows setting per-cgroup limits on that specific device.

**Example**:
- Pod A: `253:0 rbps=100M wbps=50M`
- Pod B: `253:0 rbps=20M wbps=10M`
The kernel ensures Pod B doesn't exceed 20MB/s read, even if Pod A is idle.

## 5. StorageClass Parameters
```yaml
parameters:
  diskType: "ssd"      # ssd or hdd
  io.max.rbps: "100M"
  io.max.wbps: "50M"
```
