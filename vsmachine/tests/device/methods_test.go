package device_test

import (
	"testing"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/device"
)

// Every method in the table says which Policy setting it needs, or that it
// needs none: a method nobody thought to check is a test failing, not a
// feature left open.
func TestEveryMethodSaysWhatItNeeds(t *testing.T) {
	if unchecked := device.Unchecked(); len(unchecked) > 0 {
		t.Fatalf("methods that do not say what they need: %v", unchecked)
	}
}
