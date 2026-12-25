package tgclient

import "testing"

func TestGetActiveTasksReturnsStableOwnerSnapshot(t *testing.T) {
	const owner = "qa-task-snapshot-owner"
	const activeID, terminalID, foreignID = "qa-active-snapshot", "qa-terminal-snapshot", "qa-foreign-snapshot"
	TaskMutex.Lock()
	UploadTasks[activeID] = &UploadStatus{Owner: owner, Status: "uploading", Percent: 30, UploadedBytes: 3}
	UploadTasks[terminalID] = &UploadStatus{Owner: owner, Status: "done", Percent: 100}
	UploadTasks[foreignID] = &UploadStatus{Owner: "other-qa", Status: "uploading", Percent: 70}
	TaskMutex.Unlock()
	t.Cleanup(func() {
		TaskMutex.Lock()
		delete(UploadTasks, activeID)
		delete(UploadTasks, terminalID)
		delete(UploadTasks, foreignID)
		TaskMutex.Unlock()
	})

	got := GetActiveTasks(owner)
	if len(got) != 1 || got[activeID] == nil {
		t.Fatalf("expected exactly one active task owned by the requested user")
	}
	TaskMutex.Lock()
	live := UploadTasks[activeID]
	live.Status, live.Percent, live.UploadedBytes = "done", 100, 10
	TaskMutex.Unlock()

	snapshot := got[activeID]
	if snapshot == live || snapshot.Status != "uploading" || snapshot.Percent != 30 || snapshot.UploadedBytes != 3 {
		t.Fatal("task snapshot changed after the live task was updated")
	}
	if updates := GetActiveTasks(owner); len(updates) != 0 {
		t.Fatal("completed tasks should not be returned as active")
	}
}

func TestGetTasksForOwnerRecoversOnlyExplicitOwnTerminalIDs(t *testing.T) {
	const owner = "qa-reconcile-owner"
	const ownDone, ownError, foreignDone, ownActive = "qa-reconcile-done", "qa-reconcile-error", "qa-reconcile-foreign", "qa-reconcile-active"
	TaskMutex.Lock()
	UploadTasks[ownDone] = &UploadStatus{Owner: owner, Status: "done", Phase: "telegram_upload", Percent: 100, FileID: 42}
	UploadTasks[ownError] = &UploadStatus{Owner: owner, Status: "error"}
	UploadTasks[foreignDone] = &UploadStatus{Owner: "other-qa", Status: "done"}
	UploadTasks[ownActive] = &UploadStatus{Owner: owner, Status: "telegram"}
	TaskMutex.Unlock()
	t.Cleanup(func() {
		TaskMutex.Lock()
		defer TaskMutex.Unlock()
		for _, id := range []string{ownDone, ownError, foreignDone, ownActive} {
			delete(UploadTasks, id)
		}
	})
	got := GetTasksForOwner(owner, map[string]struct{}{ownDone: {}, foreignDone: {}})
	if len(got) != 2 || got[ownDone] == nil || got[ownDone].FileID != 42 || got[ownDone].Status != "done" || got[ownActive] == nil || got[ownError] != nil || got[foreignDone] != nil {
		t.Fatalf("unexpected snapshot: %v", got)
	}
	if got := GetTasksForOwner(owner, nil); len(got) != 1 || got[ownActive] == nil {
		t.Fatal("default listing changed")
	}
}

func TestCommittedTaskSurvivesLateCancellationAndProgress(t *testing.T) {
	const id, owner = "qa-reconcile-terminal-precedence", "qa-reconcile-owner"
	TaskMutex.Lock()
	UploadTasks[id] = &UploadStatus{Owner: owner, Status: "done", Phase: "done", FileID: 41, Percent: 100}
	TaskMutex.Unlock()
	t.Cleanup(func() { TaskMutex.Lock(); delete(UploadTasks, id); TaskMutex.Unlock() })
	UpdateTask(id, "cancelled", 0, "", owner)
	UpdateTask(id, "telegram", 20, "", owner)
	UpdateTaskWithFileID(id, "error", 0, "", 0, "", owner)
	if got := GetTask(id); got == nil || got.Status != "done" || got.FileID != 41 || got.Percent != 100 {
		t.Fatalf("committed status changed: %+v", got)
	}
	if CancelTask(id, owner) {
		t.Fatal("committed task accepted cancellation")
	}
}
