# Deployment Plan

## 1. Prerequisites
- **Kubernetes Cluster**: v1.20+.
- **OS**: Linux with Cgroups v2 enabled (Kernel 5.8+ recommended for full writeback throttling).
- **LVM2**: Installed on worker nodes (`apt-get install lvm2` or `yum install lvm2`).
- **Raw Disks**: Worker nodes must have unformatted disks available for the CSI to claim.

## 2. Deployment Components

### A. CRDs
Deploy the Custom Resource Definitions used for communication.
- `lvmvolumegroups.storage.lorydb.io`
- `lvmvolumes.storage.lorydb.io`

### B. RBAC
- **Controller ServiceAccount**: Needs permission to watch Pods, Nodes, PVCs, PVs, and manage `LVMVolume*` CRDs.
- **Node ServiceAccount**: Needs permission to update `LVMVolume*` status and read Node info.

### C. Driver Components
1.  **CSI Controller (Deployment)**
    - Replicas: 2 (Active-Passive leader election).
    - Sidecars:
        - `csi-provisioner`: Watches PVCs and calls `CreateVolume`.
        - `csi-attacher`: (Optional for local PV, but good for dummy attach).
        - `csi-resizer`: Handles volume expansion.
        - `livenessprobe`.
2.  **CSI Node (DaemonSet)**
    - Runs on all nodes with storage.
    - **Privileged Mode**: Required for `/dev` access, mounting, and Cgroup modification.
    - **Host Network**: Often needed for iSCSI, but for Local PV, standard networking is fine.
    - **Volumes**:
        - `/dev`: Host device access.
        - `/sys`: Cgroup access.
        - `/var/lib/kubelet`: Mount propagation.
    - Sidecars:
        - `csi-node-driver-registrar`: Registers the driver with Kubelet.
        - `livenessprobe`.

## 3. Installation Steps (Helm Chart)

We will provide a Helm chart `csi/deploy/helm/lorydb-csi`.

```bash
# 1. Label nodes that have storage
kubectl label node worker-1 lorydb.io/storage-node=true

# 2. Install Chart
helm install lorydb-csi ./csi/deploy/helm/lorydb-csi \
  --namespace lorydb-system --create-namespace
```

## 4. Verification

1.  Check Pods:
    ```bash
    kubectl get pods -n lorydb-system
    ```
2.  Check Node Discovery:
    ```bash
    kubectl get lvmvolumegroups
    # Should list nodes and their detected VGs (ssd/hdd) and free capacity.
    ```
3.  Deploy Test App:
    ```yaml
    apiVersion: v1
    kind: PersistentVolumeClaim
    metadata:
      name: test-pvc
    spec:
      storageClassName: lorydb-local-ssd
      accessModes: [ReadWriteOnce]
      resources:
        requests:
          storage: 10Gi
    ---
    apiVersion: v1
    kind: Pod
    metadata:
      name: test-pod
    spec:
      containers:
      - name: busybox
        image: busybox
        command: ["sleep", "3600"]
        volumeMounts:
        - mountPath: /data
          name: vol
      volumes:
      - name: vol
        persistentVolumeClaim:
          claimName: test-pvc
    ```
