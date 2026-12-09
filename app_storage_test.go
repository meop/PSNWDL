package main

import (
	"PSNWDL/internal/config"
	"PSNWDL/internal/jobs"
	"PSNWDL/internal/psn"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestConfiguredRootsUsedForDownloadsScanDeleteAndReconcile(t *testing.T) {
	server := newPKGServer(t)
	first := server.update("01.01", "first.pkg", payloadFor("first"))
	second := server.update("01.01", "second.pkg", payloadFor("second"))
	fake := &fakePSN{titles: map[string]*psn.Title{"BCUS98114": {ID: "BCUS98114", Name: "Sony name", Updates: []psn.Update{first, second}}}}
	app, cfgPath := startTestAppWith(t, "", fake)
	base := t.TempDir()
	next := app.GetConfig()
	next.Storage.Platforms["ps3"] = config.PlatformStorage{TitleUpdatesDir: filepath.Join(base, "updates"), FirmwareDir: filepath.Join(base, "firmware")}
	if err := app.SaveConfig(&next); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(reload(t, cfgPath).Storage, next.Storage) {
		t.Fatal("paths did not persist")
	}
	humanDir := filepath.Join(base, "updates", "Dump name [v2] [BCUS98114] [REV-02.00] [APP-01.00]")
	if err := os.MkdirAll(humanDir, 0o755); err != nil {
		t.Fatal(err)
	}
	ids, err := app.SyncTitlePS3("BCUS98114")
	if err != nil || len(ids) != 2 {
		t.Fatalf("%v, %v", ids, err)
	}
	for _, id := range ids {
		job := waitForJob(t, app, id, jobs.StateDone)
		if filepath.Dir(filepath.Dir(job.DestPath)) != humanDir {
			t.Fatalf("wrong root: %s", job.DestPath)
		}
	}
	titles, err := app.ListDownloadLibrary()
	if err != nil || len(titles) != 1 || len(titles[0].Files) != 2 {
		t.Fatalf("%+v, %v", titles, err)
	}
	ids, err = app.SyncTitlePS3("BCUS98114")
	if err != nil || len(ids) != 0 {
		t.Fatalf("repeated sync: %v, %v", ids, err)
	}
	firmware := server.update("4.93", "PS3UPDAT.PUP", []byte("firmware"))
	id, err := app.EnqueueDownload(jobs.Request{TitleID: "firmware", Mode: "ps3", Region: "us", Kind: jobs.KindFirmware, Update: firmware})
	if err != nil {
		t.Fatal(err)
	}
	job := waitForJob(t, app, id, jobs.StateDone)
	if job.DestPath != filepath.Join(base, "firmware", "us", "[FW-4.93]", "PS3UPDAT.PUP") {
		t.Fatal(job.DestPath)
	}
	protected := filepath.Join(base, "outside.pkg")
	writeFile(t, protected, []byte("keep"))
	if err := app.DeleteLibraryItems([]string{titles[0].Files[0].Path, protected}); err == nil {
		t.Fatal("invalid deletion accepted")
	}
	if !exists(titles[0].Files[0].Path) {
		t.Fatal("partial deletion before rejecting batch")
	}
	if err := app.DeleteLibraryItems([]string{titles[0].Path, job.DestPath}); err != nil {
		t.Fatal(err)
	}
	if !exists(protected) {
		t.Fatal("outside file removed")
	}
	if err := app.DeleteLibraryItems([]string{next.Storage.TitleRoot("ps3")}); err == nil {
		t.Fatal("storage root deletion accepted")
	}
}

func TestGetConfigDoesNotExposeRunningStorageMap(t *testing.T) {
	app, _ := startTestAppWith(t, "", &fakePSN{})
	copy := app.GetConfig()
	copy.Storage.Platforms["ps3"] = config.PlatformStorage{TitleUpdatesDir: filepath.Join(t.TempDir(), "changed")}
	if app.GetConfig().Storage.Platforms["ps3"].TitleUpdatesDir != "" {
		t.Fatal("map aliases running configuration")
	}
}
