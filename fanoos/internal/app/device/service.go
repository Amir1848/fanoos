package device

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"

	"github.com/amir1848/fanoos/utils/dbutils"
	"github.com/amir1848/fanoos/utils/mqttutils"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

func init() {
	mqttutils.SetStateHandler(handleDeviceStateUpdate)
}

// handleDeviceStateUpdate persists a device's reported state to the
// device_states table so any backend instance can read it back (state
// can't live in memory once more than one instance is running - see
// docs/architucture.md §8). A nil field in update means the MQTT message
// didn't mention it (e.g. a last-will "offline" message only carries
// Online), so the previously stored value for that field is kept.
func handleDeviceStateUpdate(deviceGUID uuid.UUID, update mqttutils.StateUpdate) {
	id, err := persistState(dbutils.GetDB(), deviceGUID, update)
	if err != nil {
		log.Printf("device: storing state for %s failed: %v", deviceGUID, err)
		return
	}
	if id > 0 {
		NotifyStateChange(id)
	}
}

// Preserve omitted fields atomically. Resolve the environment from the
// database, never from a publisher-supplied topic.
func persistState(db *gorm.DB, guid uuid.UUID, update mqttutils.StateUpdate) (int64, error) {
	var id int64
	err := db.Raw(`
 WITH saved AS (
   INSERT INTO device_states (device_guid,is_on,online,ts,updated_at)
   SELECT guid,coalesce(?::boolean,false),coalesce(?::boolean,false),?,now()
   FROM devices WHERE guid=?
   ON CONFLICT (device_guid) DO UPDATE SET
     is_on=coalesce(?::boolean,device_states.is_on),
     online=coalesce(?::boolean,device_states.online),
     ts=excluded.ts, updated_at=excluded.updated_at
   RETURNING device_guid
 )
 SELECT d.environment_id FROM saved JOIN devices d ON d.guid=saved.device_guid`,
		update.On, update.Online, update.Ts, guid, update.On, update.Online).Scan(&id).Error
	return id, err
}

// NormalizeChipID turns any reasonable MAC spelling ("aa:bb:cc:dd:ee:ff",
// "AA-BB-CC-DD-EE-FF", "aabbccddeeff") into the canonical stored form
// "AA:BB:CC:DD:EE:FF", or errors if it isn't a 6-byte MAC.
func NormalizeChipID(raw string) (string, error) {
	var hex strings.Builder
	for _, r := range raw {
		switch {
		case r == ':' || r == '-' || r == ' ' || r == '\t':
			// separator, ignore
		case (r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F'):
			hex.WriteRune(r)
		default:
			return "", fmt.Errorf("chip id %q contains invalid character %q", raw, r)
		}
	}
	s := strings.ToUpper(hex.String())
	if len(s) != 12 {
		return "", fmt.Errorf("chip id %q is not a 6-byte MAC address", raw)
	}
	return fmt.Sprintf("%s:%s:%s:%s:%s:%s", s[0:2], s[2:4], s[4:6], s[6:8], s[8:10], s[10:12]), nil
}

// validateChipID normalizes dto.ChipID (if set) and enforces that only
// controllers carry one. Returns the normalized value ("" = no chip id).
func validateChipID(dto *DeviceSaveDTO) (string, error) {
	if dto.ChipID == "" {
		return "", nil
	}
	if dto.DeviceType != TypeController {
		return "", fmt.Errorf("only controller devices can have a chip id")
	}
	return NormalizeChipID(dto.ChipID)
}

// chipIDTaken reports whether another device already claims the chip id
// (the UNIQUE constraint remains the race-condition backstop).
func chipIDTaken(ctx context.Context, chipID string, excludeID int64) (bool, error) {
	var count int64
	err := dbutils.GetDB().WithContext(ctx).
		Table("devices").
		Where("chip_id = ? AND id <> ?", chipID, excludeID).
		Count(&count).Error
	return count > 0, err
}

func CreateDevice(ctx context.Context, dto *DeviceSaveDTO) (*Device, error) {
	if !IsValidType(dto.DeviceType) {
		return nil, fmt.Errorf("invalid device type: %d", dto.DeviceType)
	}

	chipID, err := validateChipID(dto)
	if err != nil {
		return nil, err
	}
	if chipID != "" {
		taken, err := chipIDTaken(ctx, chipID, 0)
		if err != nil {
			return nil, err
		}
		if taken {
			return nil, fmt.Errorf("chip id %s is already registered to another device", chipID)
		}
	}

	d := Device{
		EnvironmentID: dto.EnvironmentID,
		DeviceType:    dto.DeviceType,
		Name:          dto.Name,
		PositionX:     dto.PositionX,
		PositionY:     dto.PositionY,
		Rotation:      dto.Rotation,
	}
	if chipID != "" {
		d.ChipID = &chipID
	}

	err = dbutils.Transaction(func(tx *gorm.DB) error {
		return tx.Create(&d).Error
	})
	if err != nil {
		if strings.Contains(err.Error(), "duplicate key") {
			return nil, fmt.Errorf("chip id %s is already registered to another device", chipID)
		}
		return nil, err
	}

	return &d, nil
}

func UpdateDevice(ctx context.Context, dto *DeviceSaveDTO) error {
	if !IsValidType(dto.DeviceType) {
		return fmt.Errorf("invalid device type: %d", dto.DeviceType)
	}

	chipID, err := validateChipID(dto)
	if err != nil {
		return err
	}
	if chipID != "" {
		taken, err := chipIDTaken(ctx, chipID, dto.ID)
		if err != nil {
			return err
		}
		if taken {
			return fmt.Errorf("chip id %s is already registered to another device", chipID)
		}
	}

	return dbutils.Transaction(func(tx *gorm.DB) error {
		return tx.Exec(
			`UPDATE devices SET device_type = ?, name = ?, chip_id = NULLIF(?, ''), position_x = ?, position_y = ?, rotation = ? WHERE id = ?`,
			dto.DeviceType, dto.Name, chipID, dto.PositionX, dto.PositionY, dto.Rotation, dto.ID,
		).Error
	})
}

func DeleteDevices(ctx context.Context, ids []int64) error {
	return dbutils.Transaction(func(tx *gorm.DB) error {
		return tx.Exec(`DELETE FROM devices WHERE id IN (?)`, ids).Error
	})
}

type LightCommandDTO struct {
	DeviceID int64
	On       bool
}

// SendLightCommand looks up the device's environment and GUID, then
// publishes an `{"on": bool}` command to its MQTT cmd topic (see
// docs/architucture.md §8). The device must be a light.
func SendLightCommand(ctx context.Context, dto *LightCommandDTO) error {
	var target struct {
		EnvironmentID int64
		GUID          uuid.UUID
		DeviceType    int
	}

	err := dbutils.GetDB().WithContext(ctx).
		Table("devices").
		Select("guid, environment_id, device_type").
		Where("id = ?", dto.DeviceID).
		Take(&target).Error
	if err != nil {
		return fmt.Errorf("device %d not found: %w", dto.DeviceID, err)
	}

	if target.DeviceType != TypeLight {
		return fmt.Errorf("device %d is not a light", dto.DeviceID)
	}

	payload, err := json.Marshal(struct {
		On bool `json:"on"`
	}{On: dto.On})
	if err != nil {
		return err
	}

	topic := mqttutils.LightCmdTopic(target.EnvironmentID, target.GUID)
	if err := mqttutils.Publish(topic, payload); err != nil {
		return fmt.Errorf("publish to %s failed: %w", topic, err)
	}

	return nil
}

type LightStateDTO struct {
	On     bool  `json:"on"`
	Online bool  `json:"online"`
	Ts     int64 `json:"ts"`
	Known  bool  `json:"known"`
}

type ControllerStateDTO struct {
	Online bool  `json:"online"`
	Ts     int64 `json:"ts"`
	Known  bool  `json:"known"`
}

// GetLightState returns the last state reported by a light over MQTT,
// persisted to the device_states table by handleDeviceStateUpdate (see
// docs/architucture.md §8). Known is false if no device_states row exists
// yet for this device.
func GetLightState(ctx context.Context, deviceID int64) (*LightStateDTO, error) {
	var target struct {
		GUID       uuid.UUID
		DeviceType int
	}

	err := dbutils.GetDB().WithContext(ctx).
		Table("devices").
		Select("guid, device_type").
		Where("id = ?", deviceID).
		Take(&target).Error
	if err != nil {
		return nil, fmt.Errorf("device %d not found: %w", deviceID, err)
	}

	if target.DeviceType != TypeLight {
		return nil, fmt.Errorf("device %d is not a light", deviceID)
	}

	var row struct {
		IsOn   bool
		Online bool
		Ts     int64
	}
	err = dbutils.GetDB().WithContext(ctx).
		Table("relay_states").
		Select("is_on, online, ts").
		Where("device_guid = ?", target.GUID).
		Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return &LightStateDTO{Known: false}, nil
	}
	if err != nil {
		return nil, err
	}

	return &LightStateDTO{On: row.IsOn, Online: row.Online, Ts: row.Ts, Known: true}, nil
}

// GetControllerState returns the last online/offline state reported by a
// controller over MQTT, persisted to the device_states table by
// handleDeviceStateUpdate (see docs/architucture.md §8). Known is false
// if no device_states row exists yet for this device. Controllers have no
// "on" concept — `is_on` is meaningless for them and intentionally omitted.
func GetControllerState(ctx context.Context, deviceID int64) (*ControllerStateDTO, error) {
	var target struct {
		GUID       uuid.UUID
		DeviceType int
	}

	err := dbutils.GetDB().WithContext(ctx).
		Table("devices").
		Select("guid, device_type").
		Where("id = ?", deviceID).
		Take(&target).Error
	if err != nil {
		return nil, fmt.Errorf("device %d not found: %w", deviceID, err)
	}

	if target.DeviceType != TypeController {
		return nil, fmt.Errorf("device %d is not a controller", deviceID)
	}

	var row struct {
		Online bool
		Ts     int64
	}
	err = dbutils.GetDB().WithContext(ctx).
		Table("device_states").
		Select("online, ts").
		Where("device_guid = ?", target.GUID).
		Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return &ControllerStateDTO{Known: false}, nil
	}
	if err != nil {
		return nil, err
	}

	return &ControllerStateDTO{Online: row.Online, Ts: row.Ts, Known: true}, nil
}
