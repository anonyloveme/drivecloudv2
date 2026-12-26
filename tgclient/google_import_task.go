package tgclient

import (
	"telecloud/ws"
	"time"
)

// UpdateGoogleImportTask stores owner-only, item-based remote import progress.
// Byte transfer, speed and ETA fields are deliberately unset: the Google read
// and Telegram write stages have different sizes and durations.
func UpdateGoogleImportTask(taskID, owner, status, msg string, progress ws.GoogleImportProgress) {
	if taskID == "" || owner == "" {
		return
	}
	TaskMutex.Lock()
	existing, ok := UploadTasks[taskID]
	if ok && (existing.Owner != owner || existing.GoogleImport == nil || existing.GoogleImport.AccountScope != progress.AccountScope) {
		TaskMutex.Unlock()
		return
	}
	if ok {
		if existing.Status == "done" && status != "done" {
			TaskMutex.Unlock()
			return
		}
		if (existing.Status == "done" || existing.Status == "error" || existing.Status == "cancelled") && (status != "done" && status != "error" && status != "cancelled") {
			TaskMutex.Unlock()
			return
		}
	}
	progress.CompletedItems = progress.ImportedFiles + progress.CreatedFolders + progress.SkippedItems + progress.FailedItems
	if status == "done" && (!progress.Finished || !progress.PlanReady || progress.PlannedItems <= 0 || progress.CompletedItems != progress.PlannedItems || progress.SkippedItems > 0 || progress.FailedItems > 0) {
		status = "error"
		msg = "Google Drive: incomplete import"
	}
	pct := 0
	if progress.PlanReady && progress.PlannedItems > 0 {
		pct = max(0, min(100, progress.CompletedItems*100/progress.PlannedItems))
	}
	if status == "cancelled" && pct >= 100 {
		pct = 99
	}
	force := !ok
	if !ok {
		existing = &UploadStatus{Owner: owner, startTime: time.Now()}
		UploadTasks[taskID] = existing
	}
	if existing.GoogleImport != nil {
		old := existing.GoogleImport
		progress.Revision = old.Revision + 1
		force = force || old.PlanReady != progress.PlanReady || old.DestinationReady != progress.DestinationReady || old.Finished != progress.Finished
	} else {
		progress.Revision = 1
	}
	filename := progress.SourceName
	if filename == "" {
		filename = "Google Drive"
	}
	existing.Status = status
	existing.Phase = status
	existing.Percent = pct
	existing.Progress = float64(pct)
	existing.Message = msg
	existing.Filename = filename
	existing.Size = 0
	existing.UploadedBytes = 0
	existing.OldSize = 0
	existing.OldUploadedBytes = 0
	existing.Speed = 0
	existing.ETA = 0
	snapshot := progress
	existing.GoogleImport = &snapshot
	terminal := status == "done" || status == "error" || status == "cancelled"
	send := force || terminal || time.Since(existing.lastBroadcast) > 500*time.Millisecond
	if send {
		existing.lastBroadcast = time.Now()
	}
	TaskMutex.Unlock()
	if send {
		ws.BroadcastTaskUpdate(owner, taskID, status, pct, msg, filename, 0, 0, 0, 0, &snapshot)
	}
	if terminal {
		scheduleTaskCleanup(taskID)
	}
}
