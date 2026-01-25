package discovery

import (
	"testing"
)

func TestDiscoverDevices(t *testing.T) {
	// This will likely return empty in a container, but we check for errors
	devs, err := DiscoverDevices()
	if err != nil {
		t.Fatalf("DiscoverDevices failed: %v", err)
	}
	t.Logf("Found %d devices", len(devs))
}
