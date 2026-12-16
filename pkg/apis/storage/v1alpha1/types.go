package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// +genclient
// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object

// LocalPool represents a node's shared storage capacity
type LocalPool struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   LocalPoolSpec   `json:"spec,omitempty"`
	Status LocalPoolStatus `json:"status,omitempty"`
}

type LocalPoolSpec struct {
	NodeName string `json:"nodeName"`
}

type LocalPoolStatus struct {
	Pools []PoolStatus `json:"pools,omitempty"`
}

type PoolStatus struct {
	Name       string `json:"name"`       // e.g. ssd-0
	Path       string `json:"path"`       // mount point
	DevicePath string `json:"devicePath"` // /dev/nvme...
	MajorMinor string `json:"majorMinor"` // for cgroups
	TotalSize  string `json:"totalSize"`
	FreeSize   string `json:"freeSize"`
	Type       string `json:"type"` // ssd or hdd
}

// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object

type LocalPoolList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []LocalPool `json:"items"`
}

// +genclient
// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object

// LocalVolume represents a request for a directory-based volume
type LocalVolume struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   LocalVolumeSpec   `json:"spec,omitempty"`
	Status LocalVolumeStatus `json:"status,omitempty"`
}

type LocalVolumeSpec struct {
	PoolName      string `json:"poolName"`
	CapacityBytes int64  `json:"capacityBytes"`
	NodeName      string `json:"nodeName"`
	// IOLimits 是本卷的活体 IO 限额（cgroup v2 io.max）。由上层（如
	// DBK8SDeploy MCP io_limits_set）写入；本节点 agent 发现变化后对当前
	// 挂载本卷的全部 Pod 重新应用。nil = 不设限。
	IOLimits *IOLimitsSpec `json:"ioLimits,omitempty"`
}

// IOLimitsSpec 对应 cgroup v2 io.max 的四条规则；0 = 该项不设限。
type IOLimitsSpec struct {
	ReadBPS   uint64 `json:"rbps,omitempty"`
	WriteBPS  uint64 `json:"wbps,omitempty"`
	ReadIOPS  uint64 `json:"riops,omitempty"`
	WriteIOPS uint64 `json:"wiops,omitempty"`
}

type LocalVolumeStatus struct {
	State   string `json:"state"` // Pending, Ready, Failed
	Path    string `json:"path,omitempty"`
	Message string `json:"message,omitempty"`
	// CapacityBytes 反映最近一次扩容后的记账容量（目录型卷无 fs 级强制，
	// 见 ControllerExpandVolume 的诚实声明）。0 = 尚未回填。
	CapacityBytes int64 `json:"capacityBytes,omitempty"`
	// IOLimitsApplied 由节点 agent 回填最近一次活体应用的摘要
	// （如 "3 pods applied" 或错误说明），供上层轮询确认。
	IOLimitsApplied string `json:"ioLimitsApplied,omitempty"`
}

// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object

type LocalVolumeList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []LocalVolume `json:"items"`
}
