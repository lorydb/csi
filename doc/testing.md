# Integration Test Plan (Shared Disk Model)

## 1. Test Environment
- **Cluster**: Kind (Kubernetes in Docker).
- **Setup**: 
  - Attach two loopback devices to the Kind worker container: `/dev/loop0` (SSD) and `/dev/loop1` (HDD).
  - The CSI Node Agent will detect these, format them, and mount them to `/var/lib/lorydb/disks/ssd/loop0` and `/var/lib/lorydb/disks/hdd/loop1`.

## 2. Test Cases

### Suite 1: Shared Disk Provisioning
1.  **Discovery**: Verify `LocalPool` CRD shows `loop0` and `loop1` with correct types.
2.  **Creation**: Create PVC-A and PVC-B (both `storageClass: lorydb-local-ssd`).
3.  **Verification**: 
    - Verify `LocalVolume` CRDs are created.
    - Verify Node Agent creates sub-directories `/var/lib/lorydb/disks/ssd/loop0/pvc-A` and `/var/lib/lorydb/disks/ssd/loop0/pvc-B`.
    - Both PVCs share the same physical disk `loop0`.

### Suite 2: IO Isolation (Multi-tenant)
1.  **Pod A (High Speed)**:
    - PVC-A with `io.max.rbps: 100M`.
    - Run `fio` read test. Expect ~100MB/s.
2.  **Pod B (Low Speed)**:
    - PVC-B with `io.max.rbps: 10M`.
    - Run `fio` read test. Expect ~10MB/s.
3.  **Contention Test**:
    - Run `fio` in both simultaneously. Verify Pod B is still throttled to 10MB/s and doesn't impact Pod A significantly (if the disk has enough bandwidth).

### Suite 3: Persistence & Cleanup
1.  **Persistence**: Write data to Pod A, delete Pod A, recreate Pod A. Verify data is intact in the sub-directory.
2.  **Cleanup**: Delete PVC-A. Verify `/var/lib/lorydb/disks/ssd/loop0/pvc-A` is deleted.

## 3. Running the tests
Use the provided script `test/run_integration.sh` (mocked for now).
```bash
go test -v ./test/integration_test.go
```
