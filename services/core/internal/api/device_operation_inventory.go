package api

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// Persist the full result and acknowledgement together before returning the
// webhook response. A retry after process death either sees this receipt or
// commits the same command's result, including a valid empty full inventory.
func acceptOperationInventory(ctx context.Context, cmd mdmCommandRow, report commandReport) error {
	if (cmd.RequestType != "InstalledApplicationList" || cmd.Purpose != CommandPurposeInstalledAppList) && (cmd.RequestType != "DeviceInformation" || cmd.Purpose != CommandPurposeDeviceInformation) {
		return fmt.Errorf("not a full inventory command")
	}
	if err := validateCommandReport(cmd.RequestType, report); err != nil {
		return err
	}
	return withDBTransaction(ctx, func(tx sqlExecutor) error {
		var current, accepted *uuid.UUID
		var removed *time.Time
		var enrollment, state string
		err := tx.QueryRow(ctx, `SELECT d.ios_enrollment_generation,o.enrollment_generation,d.removed_at,d.udid,c.state
   FROM mdm_commands c JOIN devices d ON d.id=c.device_id JOIN device_operations o ON o.mdm_command_id=c.command_uuid
   WHERE c.command_uuid=$1 AND c.device_id=$2 AND c.request_type=$3 AND c.purpose=$4 FOR UPDATE OF d,c`, cmd.CommandUUID, cmd.DeviceID, cmd.RequestType, cmd.Purpose).Scan(&current, &accepted, &removed, &enrollment, &state)
		if err != nil {
			return err
		}
		nested := withDBPool(ctx, incidentTxDB{tx})
		if current == nil || accepted == nil || *current != *accepted || removed != nil || normalizeNanoEnrollmentID(enrollment) != normalizeNanoEnrollmentID(cmd.EnrollmentID) {
			return updateCommandState(nested, cmd.CommandUUID, CommandStateFailed, "inventory_enrollment_ended")
		}
		if state == CommandStateFailed {
			return nil
		}
		var exists bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM mdm_inventory_receipts WHERE command_uuid=$1)`, cmd.CommandUUID).Scan(&exists); err != nil {
			return err
		}
		if exists {
			return nil
		}
		var newer bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM mdm_inventory_receipts receipt JOIN mdm_commands previous ON previous.command_uuid=receipt.command_uuid JOIN mdm_commands incoming ON incoming.command_uuid=$1 WHERE receipt.device_id=$2 AND receipt.generation=$3 AND previous.purpose=incoming.purpose AND (previous.created_at,previous.command_uuid)>(incoming.created_at,incoming.command_uuid))`, cmd.CommandUUID, cmd.DeviceID, *current).Scan(&newer); err != nil {
			return err
		}
		if newer {
			return updateCommandState(nested, cmd.CommandUUID, CommandStateFailed, "inventory_superseded")
		}
		resource := "device_information"
		if cmd.RequestType == "InstalledApplicationList" {
			resource = "installed_apps"
			if err = replaceInstalledApps(nested, cmd.DeviceID, report.InstalledApps); err != nil {
				return err
			}
			_, err = tx.Exec(ctx, `UPDATE mdm_installed_app_inventory SET command_uuid=$2,generation=$3 WHERE device_id=$1`, cmd.DeviceID, cmd.CommandUUID, *current)
		} else {
			if err = persistDeviceInventory(nested, cmd.DeviceID, report.QueryResponses); err != nil {
				return err
			}
			_, err = tx.Exec(ctx, `UPDATE mdm_inventory SET command_uuid=$2,generation=$3 WHERE device_id=$1`, cmd.DeviceID, cmd.CommandUUID, *current)
		}
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO mdm_inventory_receipts(command_uuid,device_id,generation,resource) VALUES($1,$2,$3,$4)`, cmd.CommandUUID, cmd.DeviceID, *current, resource); err != nil {
			return err
		}
		return completeCommand(nested, cmd, "Acknowledged", "")
	})
}
