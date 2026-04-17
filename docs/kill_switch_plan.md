# Kill Switch & Heartbeat Timeout Plan

## Objective
Detect and respond to devices blocking the Vidi API (e.g. via router/firewall rules).

## Logic: Heartbeat Timeout
- **Threshold**: `HEARTBEAT_TIMEOUT_MINUTES` (e.g. 30m).
- **Backend Monitor**: Background task iterates through devices with active schedules.
- **Trigger**: `now - last_checkin > threshold` DURING schedule hours.
- **Action**: 
    - Create `silence` alert.
    - Update device status to `silent` or `vpn_suspected`.
    - Send FCM push to teacher: "Device [Name] is offline during schedule."

## Logic: Client-Side Kill Switch
### Android
- **Local Monitor**: Android app tracks last successful `POST /api/mdm/checkin`.
- **Action**: If API unreachable > threshold, trigger local lock screen overlay.
- **Unlock**: Automatically remove overlay once API connectivity restored.

### iOS
- **Constraint**: iOS cannot run arbitrary background code or lock itself while offline.
- **MDM Action**: Queue `DeviceLock` or `EnableLostMode` command in NanoMDM. 
- **Effect**: Commands execute immediately if device unblocks IP or switches to cellular.

## Configuration
- Add `HEARTBEAT_TIMEOUT_MINUTES` to `app/config.py`.
- Add `SILENCE_GRACE_PERIOD` (ignore silence for first X mins of schedule).

## Implementation Path
1. **Backend**: Add `app/services/monitor_service.py` using `FastAPI` background tasks or `APScheduler`.
2. **Android**: Update `CheckinWorker` to handle offline state and UI lock.
3. **Dashboard**: Show "Last Seen" in red if timeout exceeded.
