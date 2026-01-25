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
}

type LocalVolumeStatus struct {
	State   string `json:"state"` // Pending, Ready, Failed
	Path    string `json:"path,omitempty"`
	Message string `json:"message,omitempty"`
}

// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object

type LocalVolumeList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []LocalVolume `json:"items"`
}
