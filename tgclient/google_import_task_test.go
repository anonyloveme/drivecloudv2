package tgclient

import (
	"encoding/json"
	"strings"
	"telecloud/ws"
	"testing"
)

func TestGoogleImportTaskConfirmedMetadataOwnerAndNoETA(t *testing.T) {
	id := "fixture-google-task-metadata"
	defer func() { TaskMutex.Lock(); delete(UploadTasks, id); TaskMutex.Unlock() }()
	UpdateGoogleImportTask(id, "fixture-owner", "processing", "listing", ws.GoogleImportProgress{})
	start := GetTask(id)
	if start == nil || start.Filename != "Google Drive" || start.GoogleImport == nil || start.GoogleImport.PlanReady {
		t.Fatal("listing title missing")
	}
	meta := ws.GoogleImportProgress{PlanReady: true, SourceName: "Fixture folder", SourceKind: "folder", PlannedItems: 4, PlannedFiles: 2, PlannedFolders: 1, KnownBytes: 24 << 30, UnknownSizes: 1, ImportedFiles: 1, CreatedFolders: 1, SkippedItems: 1, DestinationReady: true, DestinationPath: "/QA/Fixture (1)", DestinationFolderID: 123}
	UpdateGoogleImportTask(id, "fixture-owner", "processing", "importing", meta)
	status := GetTask(id)
	if status.Filename != "Fixture folder" || status.Percent != 75 || status.GoogleImport.CompletedItems != 3 || status.Size != 0 || status.UploadedBytes != 0 || status.Speed != 0 || status.ETA != 0 || status.GoogleImport.KnownBytes != 24<<30 {
		t.Fatalf("incorrect metadata or fake progress: %+v", status)
	}
	if len(GetTasksForOwner("different-owner", nil)) != 0 {
		t.Fatal("cross-owner metadata projection")
	}
	data, _ := json.Marshal(status)
	if strings.Contains(string(data), "123") || strings.Contains(string(data), "destination_folder_id") {
		t.Fatal("internal destination identity exposed")
	}
	revision := status.GoogleImport.Revision
	status.GoogleImport.Revision = 999
	if GetTask(id).GoogleImport.Revision != revision {
		t.Fatal("mutable status snapshot")
	}
	UpdateGoogleImportTask(id, "different-owner", "processing", "attempt", ws.GoogleImportProgress{SourceName: "other"})
	if GetTask(id).Filename != "Fixture folder" {
		t.Fatal("foreign update overwrote task")
	}
	// General cancellation retains last confirmed metadata; final update provides final counts.
	UpdateTask(id, "cancelled", 0, "", "fixture-owner")
	if GetTask(id).GoogleImport.CompletedItems != 3 {
		t.Fatal("cancel lost confirmed metadata")
	}
	meta.Finished = true
	meta.ImportedFiles = 2
	UpdateGoogleImportTask(id, "fixture-owner", "cancelled", "cancelled", meta)
	end := GetTask(id)
	if !end.GoogleImport.Finished || end.GoogleImport.CompletedItems != 4 || end.Status != "cancelled" {
		t.Fatal("final count not preserved")
	}
}
func TestGoogleImportTaskNoMisreportedSuccess(t *testing.T) {
	id := "fixture-google-task-incomplete"
	defer func() { TaskMutex.Lock(); delete(UploadTasks, id); TaskMutex.Unlock() }()
	UpdateGoogleImportTask(id, "fixture-owner", "done", "not really", ws.GoogleImportProgress{PlanReady: true, Finished: true, SourceName: "X", SourceKind: "folder", PlannedItems: 2, PlannedFolders: 1, PlannedFiles: 1, CreatedFolders: 1})
	s := GetTask(id)
	if s.Status == "done" || s.Percent >= 100 {
		t.Fatal("incomplete import falsely complete")
	}
}
