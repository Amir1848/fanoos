package deviceconfig

import (
	"encoding/json"
	"testing"
)

// TestPinsForCircuit checks the deterministic pin plan: every circuit gets a
// distinct pair, and circuit 1 rides the built-in LED (GPIO 2) so a bare
// board is testable with no wiring.
func TestPinsForCircuit(t *testing.T) {
	seen := map[int]bool{}
	for i := 0; i < MaxCircuits; i++ {
		out, btn := PinsForCircuit(i)
		if out == btn {
			t.Errorf("circuit %d: output pin %d equals button pin", i, out)
		}
		if seen[out] || seen[btn] {
			t.Errorf("circuit %d: pin reuse (out=%d btn=%d)", i, out, btn)
		}
		seen[out] = true
		seen[btn] = true
	}

	out, btn := PinsForCircuit(0)
	if out != 2 {
		t.Errorf("circuit 1 output pin = %d, want 2 (built-in LED)", out)
	}
	if btn != 5 {
		t.Errorf("circuit 1 button pin = %d, want 5", btn)
	}
	if ControllerButtonPin == 4 && seen[4] {
		t.Errorf("controller button pin %d reused by a circuit", ControllerButtonPin)
	}
}

// TestConfigJSONShape pins the wire format the generic firmware parses.
func TestConfigJSONShape(t *testing.T) {
	cfg := ControllerConfigDTO{
		EnvironmentID:       4,
		ControllerGUID:      "e1095eea-0c1f-4b4f-8ed5-82b9cd464764",
		ControllerButtonPin: ControllerButtonPin,
		Circuits: []CircuitDTO{
			{GUID: "2728e8e8-9ab4-4bcc-9480-8b273b87e613", Name: "چراغ 1", OutputPin: 2, ButtonPin: 5, ActiveHigh: true},
		},
	}

	b, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	var raw map[string]any
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	for _, key := range []string{"environmentId", "controllerGuid", "circuits", "controllerButtonPin"} {
		if _, ok := raw[key]; !ok {
			t.Errorf("config JSON missing key %q", key)
		}
	}

	circuits, ok := raw["circuits"].([]any)
	if !ok || len(circuits) != 1 {
		t.Fatalf("circuits missing or wrong length: %v", raw["circuits"])
	}
	c0, _ := circuits[0].(map[string]any)
	for _, key := range []string{"guid", "name", "outputPin", "buttonPin", "activeHigh"} {
		if _, ok := c0[key]; !ok {
			t.Errorf("circuit JSON missing key %q", key)
		}
	}
}
