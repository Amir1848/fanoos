// Package firmware serves the generic ESP32 controller sketch (plus its
// README) to the web UI. There is one firmware for every board — nothing
// per-device is generated anymore — so this package simply hands out the
// canonical source, kept in sync with /firmware/controller (enforced by a
// drift-guard test in service_test.go; update BOTH copies together).
//
// The route is public by design (no secrets inside: the USER CONFIGURATION
// block contains placeholders only). See docs/architucture.md §4.
package firmware

import (
	"embed"
	"fmt"
)

//go:embed source/controller.ino source/README.md
var sourceFS embed.FS

// SourceDTO is the payload served to the frontend (the "get source code"
// action in the environment editor).
type SourceDTO struct {
	INO    string `json:"ino"`
	Readme string `json:"readme"`
}

// GetSource returns the generic controller sketch and its README.
func GetSource() (*SourceDTO, error) {
	ino, err := sourceFS.ReadFile("source/controller.ino")
	if err != nil {
		return nil, fmt.Errorf("reading embedded controller.ino: %w", err)
	}
	readme, err := sourceFS.ReadFile("source/README.md")
	if err != nil {
		return nil, fmt.Errorf("reading embedded README.md: %w", err)
	}
	return &SourceDTO{INO: string(ino), Readme: string(readme)}, nil
}
