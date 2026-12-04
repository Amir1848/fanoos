// Package deviceconfig manages controller GPIO assignments and serves the
// resulting configuration to both the installer and the ESP32.
package deviceconfig

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/amir1848/fanoos/internal/app/device"
	"github.com/amir1848/fanoos/utils/dbutils"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const ControllerButtonPin = 4

// Preferred output/button pairs for an ESP32-WROOM-32 DevKit.
var pinPlan = [...][2]int{
	{2, 5}, {25, 26}, {27, 14}, {13, 23}, {22, 21}, {19, 18}, {17, 16}, {33, 32},
}

const MaxCircuits = len(pinPlan)

// GPIOs available for both output and INPUT_PULLUP on the supported board.
// GPIO 2 and 5 retain their existing defaults. Serial, flash, input-only,
// and the other boot-strapping pins are excluded.
var allowedPins = []int{2, 4, 5, 13, 14, 16, 17, 18, 19, 21, 22, 23, 25, 26, 27, 32, 33}

type CircuitDTO struct {
	GUID       string `json:"guid"`
	Name       string `json:"name"`
	OutputPin  int    `json:"outputPin"`
	ButtonPin  int    `json:"buttonPin"`
	ActiveHigh bool   `json:"activeHigh"`
}

type ControllerConfigDTO struct {
	EnvironmentID       int64        `json:"environmentId"`
	ControllerGUID      string       `json:"controllerGuid"`
	Circuits            []CircuitDTO `json:"circuits"`
	ControllerButtonPin int          `json:"controllerButtonPin"`
}

type WiringCircuitDTO struct {
	CircuitDTO
	Index  int   `json:"index"`
	LinkID int64 `json:"linkId"`
}

type WiringDTO struct {
	DeviceID            int64              `json:"deviceId"`
	Name                string             `json:"name"`
	ControllerButtonPin int                `json:"controllerButtonPin"`
	Circuits            []WiringCircuitDTO `json:"circuits"`
	AllowedPins         []int              `json:"allowedPins"`
}

type CircuitPins struct {
	LinkID    int64 `json:"linkId"`
	OutputPin int   `json:"outputPin"`
	ButtonPin int   `json:"buttonPin"`
}

type WiringUpdate struct {
	ControllerButtonPin int           `json:"controllerButtonPin"`
	Circuits            []CircuitPins `json:"circuits"`
}

type controller struct {
	ID                  int64
	EnvironmentID       int64
	GUID                string
	Name                string
	DeviceType          int
	ControllerButtonPin int
}

type circuitRow struct {
	CircuitPins
	GUID string
	Name string
}

func findController(query *gorm.DB) (controller, error) {
	var ctrl controller
	err := query.Table("devices").
		Select("id, environment_id, guid, name, device_type, controller_button_pin").
		Take(&ctrl).Error
	if err != nil {
		return ctrl, err
	}
	if ctrl.DeviceType != device.TypeController {
		return ctrl, fmt.Errorf("device %d is not a controller", ctrl.ID)
	}
	return ctrl, nil
}

func loadCircuits(tx *gorm.DB, controllerID int64) ([]circuitRow, error) {
	var rows []circuitRow
	err := tx.Table("device_links dl").
		Select("dl.id AS link_id, d.guid, d.name, dl.output_pin, dl.button_pin").
		Joins("JOIN devices d ON (d.id = dl.target_device_id AND dl.source_device_id = ?) OR (d.id = dl.source_device_id AND dl.target_device_id = ?)", controllerID, controllerID).
		Where("dl.link_type = 1 AND d.device_type = ?", device.TypeLight).
		Order("d.id, dl.id").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	if len(rows) > MaxCircuits {
		return nil, fmt.Errorf("controller has %d circuits, more than the %d a single ESP32 can host", len(rows), MaxCircuits)
	}
	return rows, nil
}

// resolvedCircuits assigns a temporary default to any legacy link that did not
// fit in the migration. Existing assignments always take priority.
func resolvedCircuits(tx *gorm.DB, ctrl controller) ([]circuitRow, error) {
	rows, err := loadCircuits(tx, ctrl.ID)
	if err != nil {
		return nil, err
	}
	used := map[int]bool{ctrl.ControllerButtonPin: true}
	for _, row := range rows {
		used[row.OutputPin], used[row.ButtonPin] = true, true
	}
	for i := range rows {
		if rows[i].OutputPin == 0 {
			rows[i].OutputPin, rows[i].ButtonPin = nextPins(used)
			used[rows[i].OutputPin], used[rows[i].ButtonPin] = true, true
		}
	}
	return rows, nil
}

func nextPins(used map[int]bool) (int, int) {
	for _, pair := range pinPlan {
		if !used[pair[0]] && !used[pair[1]] {
			return pair[0], pair[1]
		}
	}
	var output int
	for _, pin := range allowedPins {
		if used[pin] {
			continue
		}
		if output != 0 {
			return output, pin
		}
		output = pin
	}
	return 0, 0
}

func (row circuitRow) config() CircuitDTO {
	return CircuitDTO{
		GUID: row.GUID, Name: row.Name, OutputPin: row.OutputPin,
		ButtonPin: row.ButtonPin, ActiveHigh: true,
	}
}

func wiringDTO(ctrl controller, rows []circuitRow) *WiringDTO {
	wiring := &WiringDTO{
		DeviceID: ctrl.ID, Name: ctrl.Name, ControllerButtonPin: ctrl.ControllerButtonPin,
		Circuits: make([]WiringCircuitDTO, 0, len(rows)), AllowedPins: allowedPins,
	}
	for i, row := range rows {
		wiring.Circuits = append(wiring.Circuits, WiringCircuitDTO{
			CircuitDTO: row.config(), Index: i + 1, LinkID: row.LinkID,
		})
	}
	return wiring
}

func readWiring(ctx context.Context, condition string, value any) (ctrl controller, rows []circuitRow, err error) {
	err = dbutils.GetDB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		ctrl, err = findController(tx.Where(condition, value))
		if err != nil {
			return err
		}
		rows, err = resolvedCircuits(tx, ctrl)
		return err
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	return
}

func GetConfigByChip(ctx context.Context, rawChip string) (*ControllerConfigDTO, error) {
	chip, err := device.NormalizeChipID(rawChip)
	if err != nil {
		return nil, err
	}
	ctrl, rows, err := readWiring(ctx, "chip_id = ?", chip)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, fmt.Errorf("no device registered for chip %s", chip)
	}
	if err != nil {
		return nil, err
	}
	cfg := &ControllerConfigDTO{
		EnvironmentID: ctrl.EnvironmentID, ControllerGUID: ctrl.GUID,
		ControllerButtonPin: ctrl.ControllerButtonPin, Circuits: make([]CircuitDTO, 0, len(rows)),
	}
	for _, row := range rows {
		cfg.Circuits = append(cfg.Circuits, row.config())
	}
	return cfg, nil
}

func GetWiring(ctx context.Context, deviceID int64) (*WiringDTO, error) {
	ctrl, rows, err := readWiring(ctx, "id = ?", deviceID)
	if err != nil {
		return nil, err
	}
	return wiringDTO(ctrl, rows), nil
}

func lockController(tx *gorm.DB, deviceID int64) (controller, error) {
	return findController(tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", deviceID))
}

// AllocateCircuitPins reserves a default pair through the caller's link
// insertion transaction. Wiring edits and other link inserts lock the same board.
func AllocateCircuitPins(tx *gorm.DB, deviceID int64) (int, int, error) {
	ctrl, err := lockController(tx, deviceID)
	if err != nil {
		return 0, 0, err
	}
	rows, err := resolvedCircuits(tx, ctrl)
	if err != nil {
		return 0, 0, err
	}
	if len(rows) >= MaxCircuits {
		return 0, 0, fmt.Errorf("a controller supports up to %d circuits", MaxCircuits)
	}
	used := map[int]bool{ctrl.ControllerButtonPin: true}
	for _, row := range rows {
		used[row.OutputPin], used[row.ButtonPin] = true, true
	}
	output, button := nextPins(used)
	return output, button, nil
}

func UpdateWiring(ctx context.Context, deviceID int64, update WiringUpdate) (*WiringDTO, error) {
	var wiring *WiringDTO
	err := dbutils.GetDB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		ctrl, err := lockController(tx, deviceID)
		if err != nil {
			return err
		}
		rows, err := loadCircuits(tx, deviceID)
		if err != nil {
			return err
		}
		pinsByLink, err := validateWiring(update, rows)
		if err != nil {
			return err
		}

		ctrl.ControllerButtonPin = update.ControllerButtonPin
		if err := tx.Table("devices").Where("id = ?", deviceID).
			Update("controller_button_pin", ctrl.ControllerButtonPin).Error; err != nil {
			return err
		}
		for i := range rows {
			pins := pinsByLink[rows[i].LinkID]
			result := tx.Table("device_links").Where("id = ?", pins.LinkID).
				Updates(map[string]any{"output_pin": pins.OutputPin, "button_pin": pins.ButtonPin})
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected != 1 {
				return errWiringChanged
			}
			rows[i].CircuitPins = pins
		}
		wiring = wiringDTO(ctrl, rows)
		return nil
	})
	return wiring, err
}

var errWiringChanged = errors.New("controller circuits changed; reload the wiring and try again")

func validateWiring(update WiringUpdate, rows []circuitRow) (map[int64]CircuitPins, error) {
	if len(update.Circuits) != len(rows) {
		return nil, errWiringChanged
	}
	used := make(map[int]bool)
	checkPin := func(pin int) error {
		if used[pin] {
			return fmt.Errorf("GPIO %d is assigned more than once", pin)
		}
		for _, allowed := range allowedPins {
			if allowed == pin {
				used[pin] = true
				return nil
			}
		}
		return fmt.Errorf("GPIO %d is unavailable on the supported ESP32 board", pin)
	}
	if err := checkPin(update.ControllerButtonPin); err != nil {
		return nil, err
	}
	pinsByLink := make(map[int64]CircuitPins, len(rows))
	for _, pins := range update.Circuits {
		for _, pin := range []int{pins.OutputPin, pins.ButtonPin} {
			if err := checkPin(pin); err != nil {
				return nil, err
			}
		}
		pinsByLink[pins.LinkID] = pins
	}
	for _, row := range rows {
		if _, ok := pinsByLink[row.LinkID]; !ok {
			return nil, errWiringChanged
		}
	}
	return pinsByLink, nil
}

func PinsForCircuit(index int) (output int, button int) {
	pins := pinPlan[index]
	return pins[0], pins[1]
}
