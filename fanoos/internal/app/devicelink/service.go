package devicelink

import (
	"context"
	"fmt"

	"github.com/amir1848/fanoos/internal/app/device"
	"github.com/amir1848/fanoos/utils/dbutils"
	"gorm.io/gorm"
)

func CreateDeviceLink(ctx context.Context, dto *DeviceLinkSaveDTO) (int64, error) {
	var linkID int64

	err := dbutils.GetDB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var pair struct{ SourceType, TargetType int }
		if err := tx.Raw(`SELECT a.device_type AS source_type,b.device_type AS target_type
 FROM devices a JOIN devices b ON a.environment_id=b.environment_id
 WHERE a.id=? AND b.id=? FOR UPDATE OF a,b`, dto.SourceDeviceID, dto.TargetDeviceID).Scan(&pair).Error; err != nil {
			return err
		}
		if !isLightControllerPair(pair.SourceType, pair.TargetType) {
			return fmt.Errorf("a link must connect a relay and controller in the same environment")
		}

		linkType := dto.LinkType
		if linkType == 0 {
			linkType = LinkTypeToggle
		}
		if !IsValidLinkType(linkType) {
			return fmt.Errorf("invalid link type: %d", linkType)
		}

		link := DeviceLink{
			SourceDeviceID: dto.SourceDeviceID,
			TargetDeviceID: dto.TargetDeviceID,
			LinkType:       linkType,
		}

		if pair.SourceType != device.TypeController {
			link.SourceDeviceID, link.TargetDeviceID = link.TargetDeviceID, link.SourceDeviceID
		}
		if err := tx.Create(&link).Error; err != nil {
			return err
		}

		linkID = link.ID

		return nil
	})
	if err != nil {
		return 0, err
	}

	device.NotifyStateChange(0)
	return linkID, nil
}

func DeleteDeviceLinks(ctx context.Context, ids []int64) error {
	err := dbutils.Transaction(func(tx *gorm.DB) error {
		return tx.Exec(`DELETE FROM device_links WHERE id IN (?)`, ids).Error
	})
	if err == nil {
		device.NotifyStateChange(0)
	}
	return err
}

func isLightControllerPair(a, b int) bool {
	return (a == device.TypeLight && b == device.TypeController) || (a == device.TypeController && b == device.TypeLight)
}
