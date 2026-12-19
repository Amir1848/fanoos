package deviceconfig

import (
	"context"
	"errors"
	"net/netip"
	"time"

	"github.com/amir1848/fanoos/internal/app/device"
	"github.com/amir1848/fanoos/utils/dbutils"
	"gorm.io/gorm"
)

type Circuit struct {
	LinkID   int64  `json:"linkId"`
	RelayID  int64  `json:"-"`
	GUID     string `json:"guid"`
	Name     string `json:"name"`
	IP       string `json:"ip"`
	KeySet   bool   `json:"keySet"`
	LocalKey string `json:"localKey,omitempty"`
}

type WiringDTO struct {
	DeviceID       int64     `json:"deviceId"`
	EnvironmentID  int64     `json:"environmentId"`
	ControllerGUID string    `json:"controllerGuid"`
	Circuits       []Circuit `gorm:"-" json:"circuits"`
	ServerTime     int64     `gorm:"-" json:"serverTime,omitempty"`
}

type WiringUpdate struct {
	Circuits []Circuit `json:"circuits"`
}

func printable(s string) bool {
	for _, r := range s {
		if r < 33 || r > 126 {
			return false
		}
	}
	return true
}

func load(tx *gorm.DB, id int64, chip string) (*WiringDTO, error) {
	var w WiringDTO
	q := tx.Table("devices d").Select("d.id AS device_id,d.environment_id,d.guid AS controller_guid").
		Where("d.device_type=?", device.TypeController)
	keyColumn := ""
	if chip != "" {
		q = q.Where("d.chip_id=?", chip)
		keyColumn = ",r.local_key"
		w.ServerTime = time.Now().Unix()
	} else {
		q = q.Where("d.id=?", id)
	}
	if err := q.Take(&w).Error; err != nil {
		return nil, err
	}
	w.Circuits = []Circuit{}
	err := tx.Table("device_links l").Select("l.id AS link_id,d.id AS relay_id,d.guid,d.name,coalesce(host(r.ip),'') AS ip,r.relay_id IS NOT NULL AS key_set"+keyColumn).
		Joins("JOIN devices d ON d.id=l.target_device_id LEFT JOIN relay_settings r ON r.relay_id=d.id").
		Where("l.source_device_id=? AND d.environment_id=? AND d.device_type=? AND l.link_type=1", w.DeviceID, w.EnvironmentID, device.TypeLight).Order("l.id").Scan(&w.Circuits).Error
	return &w, err
}

func GetConfigByChip(ctx context.Context, raw string) (*WiringDTO, error) {
	return configByChip(dbutils.GetDB().WithContext(ctx), raw)
}

func configByChip(db *gorm.DB, raw string) (*WiringDTO, error) {
	chip, err := device.NormalizeChipID(raw)
	if err != nil {
		return nil, gorm.ErrRecordNotFound
	}
	return load(db, 0, chip)
}

func GetWiring(ctx context.Context, id int64) (*WiringDTO, error) {
	return load(dbutils.GetDB().WithContext(ctx), id, "")
}

var invalid = errors.New("invalid relay settings")

func validate(w *WiringDTO, u WiringUpdate) error {
	if len(w.Circuits) != len(u.Circuits) {
		return invalid
	}
	seen := map[string]bool{}
	for i, c := range u.Circuits {
		old := w.Circuits[i]
		if c.LinkID != old.LinkID {
			return invalid
		}
		if c.IP == "" && c.LocalKey == "" && !old.KeySet {
			continue
		}
		ip, err := netip.ParseAddr(c.IP)
		if err != nil || !ip.Is4() || !ip.IsPrivate() || seen[c.IP] {
			return invalid
		}
		seen[c.IP] = true
		if (!old.KeySet || c.LocalKey != "") && (len(c.LocalKey) != 16 || !printable(c.LocalKey)) {
			return invalid
		}
	}
	return nil
}

func UpdateWiring(ctx context.Context, id int64, u WiringUpdate) (*WiringDTO, error) {
	w, err := updateWiringDB(dbutils.GetDB().WithContext(ctx), id, u)
	if err == nil {
		device.NotifyStateChange(w.EnvironmentID)
	}
	return w, err
}

func updateWiringDB(db *gorm.DB, id int64, u WiringUpdate) (*WiringDTO, error) {
	var result *WiringDTO
	err := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SELECT id FROM devices WHERE id=? FOR UPDATE", id).Error; err != nil {
			return err
		}
		if err := tx.Exec("SELECT id FROM device_links WHERE source_device_id=? FOR UPDATE", id).Error; err != nil {
			return err
		}
		w, err := load(tx, id, "")
		if err != nil {
			return err
		}
		if err = validate(w, u); err != nil {
			return err
		}
		for i, c := range u.Circuits {
			relayID := w.Circuits[i].RelayID
			if c.IP == "" {
				continue
			}
			if c.LocalKey == "" {
				err = tx.Exec("UPDATE relay_settings SET ip=? WHERE relay_id=?", c.IP, relayID).Error
			} else {
				err = tx.Exec("INSERT INTO relay_settings VALUES (?,?,?) ON CONFLICT(relay_id) DO UPDATE SET ip=excluded.ip,local_key=excluded.local_key", relayID, c.IP, c.LocalKey).Error
			}
			if err != nil {
				return err
			}
		}
		result, err = load(tx, id, "")
		return err
	})
	return result, err
}
