package firmware

import (
	"os"
	"strings"
	"testing"
)

// TestSourceMatchesCanonical guards against drift between the embedded copy
// served to the web UI (source/) and the canonical sketch used for flashing
// (/firmware/controller). When one changes, copy it to the other.
//
// The canonical path is resolved relative to this package directory (the
// working directory when running `go test`); the test skips if it is absent
// (e.g. inside a Docker image that only contains the fanoos module).
func TestSourceMatchesCanonical(t *testing.T) {
	const canonical = "../../../../firmware/controller"

	for _, name := range []string{"controller.ino", "README.md"} {
		want, err := os.ReadFile(canonical + "/" + name)
		if os.IsNotExist(err) {
			t.Skipf("canonical /firmware/controller not present in this checkout; skipping drift check")
			return
		}
		if err != nil {
			t.Fatalf("reading canonical %s: %v", name, err)
		}

		got, err := sourceFS.ReadFile("source/" + name)
		if err != nil {
			t.Fatalf("reading embedded %s: %v", name, err)
		}

		if string(got) != string(want) {
			t.Errorf("embedded source/%s is out of sync with /firmware/controller/%s — copy the canonical file over the embedded one (or vice versa)", name, name)
		}
	}
}

// TestSourceHasNoCredentials — the route is public, so the served sketch
// must never contain real WiFi credentials or LAN addresses.
func TestSourceHasNoCredentials(t *testing.T) {
	ino, err := sourceFS.ReadFile("source/controller.ino")
	if err != nil {
		t.Fatalf("reading embedded controller.ino: %v", err)
	}
	src := string(ino)

	for _, want := range []string{"YOUR_WIFI_SSID", "YOUR_WIFI_PASSWORD"} {
		if !strings.Contains(src, want) {
			t.Errorf("controller.ino placeholder %q missing — USER CONFIGURATION must be placeholders, not real credentials", want)
		}
	}

	if !strings.Contains(src, "USER CONFIGURATION") {
		t.Error("controller.ino is missing the USER CONFIGURATION block marker")
	}

	for _, secret := range []string{"amir1843", "192.168.43."} {
		if strings.Contains(src, secret) {
			t.Errorf("controller.ino contains real credential/address %q — public endpoint must not leak it", secret)
		}
	}
}

// TestGetSource pins the JSON shape the frontend parses.
func TestGetSource(t *testing.T) {
	src, err := GetSource()
	if err != nil {
		t.Fatalf("GetSource: %v", err)
	}
	if !strings.Contains(src.INO, "fanoos controller starting") {
		t.Error("ino payload does not look like the controller sketch")
	}
	if !strings.Contains(src.Readme, "# ESP32 Controller Firmware") {
		t.Error("readme payload does not look like the controller README")
	}
}
