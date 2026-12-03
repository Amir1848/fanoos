// Package deviceconfig serves a controller board its own configuration:
// the ESP32 firmware is generic, identifies itself by its registered chip ID
// (WiFi STA MAC), and fetches environment/GUID/circuit/pin definitions from
// here at boot (see docs/plans/config-driven-firmware.md). This replaces
// the old per-device sketch generation.
package deviceconfig

import (
	"context"
	"errors"
	"fmt"
	"log"

	"github.com/amir1848/fanoos/internal/app/device"
	"github.com/amir1848/fanoos/utils/dbutils"
	"gorm.io/gorm"
)

// ControllerButtonPin is the GPIO the controller's own momentary button is
// wired to (INPUT_PULLUP). Kept away from every circuit pin below.
const ControllerButtonPin = 4

// pinPlan is the default per-circuit allocation in wiring order: each entry
// is {lightPin, buttonPin}. Pairs stay deterministic so re-fetching the
// config never reshuffles pins someone has already wired.
//
// Chosen for a standard ESP32-WROOM-32 DevKit: only output-capable pins with
// internal pull-ups; boot-strapping pins GPIO 0/12 (and 15) are avoided, and
// input-only pins 34–39 (no pull-ups) are never used. Circuit 1 defaults to
// the built-in LED (GPIO 2) so the board is testable with no wiring at all.
var pinPlan = [8][2]int{
	{2, 5},
	{25, 26},
	{27, 14},
	{13, 23},
	{22, 21},
	{19, 18},
	{17, 16},
	{33, 32},
}

// MaxCircuits is how many light circuits one ESP32 board can host.
const MaxCircuits = len(pinPlan)

// CircuitDTO is one light circuit as served to the firmware and the wiring view.
type CircuitDTO struct {
	GUID       string `json:"guid"`
	Name       string `json:"name"`
	OutputPin  int    `json:"outputPin"`
	ButtonPin  int    `json:"buttonPin"`
	ActiveHigh bool   `json:"activeHigh"`
}

// ControllerConfigDTO is the payload the generic firmware fetches at boot.
type ControllerConfigDTO struct {
	EnvironmentID       int64        `json:"environmentId"`
	ControllerGUID      string       `json:"controllerGuid"`
	Circuits            []CircuitDTO `json:"circuits"`
	ControllerButtonPin int          `json:"controllerButtonPin"`
}

// WiringCircuitDTO adds the human-facing index to CircuitDTO for the wiring view.
type WiringCircuitDTO struct {
	Index      int    `json:"index"`
	GUID       string `json:"guid"`
	Name       string `json:"name"`
	OutputPin  int    `json:"outputPin"`
	ButtonPin  int    `json:"buttonPin"`
	ActiveHigh bool   `json:"activeHigh"`
}

// WiringDTO is the installer-facing pin table for one controller (frontend).
type WiringDTO struct {
	DeviceID            int64              `json:"deviceId"`
	Name                string             `json:"name"`
	ControllerButtonPin int                `json:"controllerButtonPin"`
	Circuits            []WiringCircuitDTO `json:"circuits"`
}

// GetConfigByChip resolves a chip ID (any reasonable MAC spelling) to its
// registered controller and returns the full runtime config.
func GetConfigByChip(ctx context.Context, rawChip string) (*ControllerConfigDTO, error) {
	chip, err := device.NormalizeChipID(rawChip)
	if err != nil {
		return nil, err
	}

	var ctrl struct {
		ID            int64
		EnvironmentID int64
		GUID          string
		Name          string
		DeviceType    int
	}
	err = dbutils.GetDB().WithContext(ctx).
		Table("devices").
		Select("id, environment_id, guid, name, device_type").
		Where("chip_id = ?", chip).
		Take(&ctrl).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, fmt.Errorf("no device registered for chip %s", chip)
	}
	if err != nil {
		return nil, err
	}
	if ctrl.DeviceType != device.TypeController {
		return nil, fmt.Errorf("device for chip %s is not a controller", chip)
	}

	circuits, err := loadCircuits(ctx, ctrl.ID)
	if err != nil {
		return nil, err
	}

	cfg := &ControllerConfigDTO{
		EnvironmentID:       ctrl.EnvironmentID,
		ControllerGUID:      ctrl.GUID,
		Circuits:            make([]CircuitDTO, 0, len(circuits)),
		ControllerButtonPin: ControllerButtonPin,
	}
	for i, c := range circuits {
		pins := pinPlan[i]
		cfg.Circuits = append(cfg.Circuits, CircuitDTO{
			GUID:       c.GUID,
			Name:       c.Name,
			OutputPin:  pins[0],
			ButtonPin:  pins[1],
			ActiveHigh: true, // every Fanoos light is active-HIGH (HIGH = light on)
		})
	}

	log.Printf("deviceconfig: serving config for chip %s (controller %s, env %d, %d circuit(s))", chip, ctrl.GUID, ctrl.EnvironmentID, len(cfg.Circuits))
	return cfg, nil
}

// GetWiring returns the installer-facing pin table for a controller device.
func GetWiring(ctx context.Context, deviceID int64) (*WiringDTO, error) {
	var ctrl struct {
		Name       string
		DeviceType int
	}
	err := dbutils.GetDB().WithContext(ctx).
		Table("devices").
		Select("name, device_type").
		Where("id = ?", deviceID).
		Take(&ctrl).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, fmt.Errorf("device %d not found", deviceID)
	}
	if err != nil {
		return nil, err
	}
	if ctrl.DeviceType != device.TypeController {
		return nil, fmt.Errorf("device %d is not a controller", deviceID)
	}

	circuits, err := loadCircuits(ctx, deviceID)
	if err != nil {
		return nil, err
	}

	wiring := &WiringDTO{
		DeviceID:            deviceID,
		Name:                ctrl.Name,
		ControllerButtonPin: ControllerButtonPin,
		Circuits:            make([]WiringCircuitDTO, 0, len(circuits)),
	}
	for i, c := range circuits {
		pins := pinPlan[i]
		wiring.Circuits = append(wiring.Circuits, WiringCircuitDTO{
			Index:      i + 1,
			GUID:       c.GUID,
			Name:       c.Name,
			OutputPin:  pins[0],
			ButtonPin:  pins[1],
			ActiveHigh: true,
		})
	}
	return wiring, nil
}

// circuitRow is one linked light in wiring order.
type circuitRow struct {
	GUID string
	Name string
}

// loadCircuits finds every light linked to the controller via a toggle
// device_link (either direction — the API allows both), ordered by device id
// so the pin plan is stable.
func loadCircuits(ctx context.Context, controllerID int64) ([]circuitRow, error) {
	var rows []circuitRow
	err := dbutils.GetDB().WithContext(ctx).
		Table("device_links dl").
		Select("d.guid AS guid, d.name AS name").
		Joins("JOIN devices d ON (d.id = dl.target_device_id AND dl.source_device_id = ?) OR (d.id = dl.source_device_id AND dl.target_device_id = ?)", controllerID, controllerID).
		Where("dl.link_type = ? AND d.device_type = ?", 1, device.TypeLight).
		Order("d.id").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}

	if len(rows) > MaxCircuits {
		return nil, fmt.Errorf("controller has %d circuits, more than the %d a single ESP32 can host", len(rows), MaxCircuits)
	}
	return rows, nil
}

// PinsForCircuit returns the {outputPin, buttonPin} pair for the circuit at
// the given 0-based wiring index.
func PinsForCircuit(index int) (output int, button int) {
	pins := pinPlan[index]
	return pins[0], pins[1]
}
