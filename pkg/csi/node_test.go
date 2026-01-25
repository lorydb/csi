package csi

import (
	"testing"
)

func TestExtractPodUID(t *testing.T) {
	cases := []struct {
		path string
		expected string
	}{
		{"/var/lib/kubelet/pods/123-456/volumes/kubernetes.io~csi/pvc-abc/mount", "123-456"},
		{"/pods/uuid/volumes", "uuid"},
		{"/invalid/path", ""},
	}

	for _, c := range cases {
		res := extractPodUID(c.path)
		if res != c.expected {
			t.Errorf("Path %s: expected %s, got %s", c.path, c.expected, res)
		}
	}
}

func TestParseIOLimits(t *testing.T) {
	ctx := map[string]string{
		"io.max.rbps": "104857600",
		"io.max.wiops": "5000",
	}
	limits := parseIOLimits(ctx)
	if limits.ReadBPS != 104857600 {
		t.Errorf("Expected 104857600, got %d", limits.ReadBPS)
	}
	if limits.WriteIOPS != 5000 {
		t.Errorf("Expected 5000, got %d", limits.WriteIOPS)
	}
}
