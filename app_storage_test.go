package main

import (
	"PSNWDL/internal/checksums"
	"PSNWDL/internal/config"
	"PSNWDL/internal/jobs"
	"PSNWDL/internal/psn"
	"PSNWDL/internal/rpcs3"
	"crypto/sha1"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestConfiguredRootsUsedForDownloadsScanAndReconcile(t *testing.T) {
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
	ids, err := app.SyncTitlePS3(rpcs3.Entry{TitleID: "BCUS98114"})
	if err != nil || len(ids) != 2 {
		t.Fatalf("%v, %v", ids, err)
	}
	renamed := filepath.Join(base, "updates", "Sony name [BCUS98114]")
	for _, id := range ids {
		job := waitForJob(t, app, id, jobs.StateDone)
		if filepath.Dir(filepath.Dir(job.DestPath)) != renamed {
			t.Fatalf("wrong root: %s", job.DestPath)
		}
	}
	if _, err := os.Stat(humanDir); !os.IsNotExist(err) {
		t.Fatalf("out-of-date folder was not renamed: %v", err)
	}
	sums, err := os.ReadFile(filepath.Join(base, "updates", checksums.Name))
	for _, name := range []string{"first", "second"} {
		line := fmt.Sprintf("%x  Sony name [BCUS98114]/[TU-1.01]/%s.pkg\n", sha1.Sum(payloadFor(name)), name)
		if err != nil || !strings.Contains(string(sums), line) {
			t.Fatalf("%s missing %q: %q, %v", checksums.Name, line, sums, err)
		}
	}
	titles, err := app.ListDownloadLibrary()
	if err != nil || len(titles) != 1 || len(titles[0].Files) != 2 {
		t.Fatalf("%+v, %v", titles, err)
	}
	ids, err = app.SyncTitlePS3(rpcs3.Entry{TitleID: "BCUS98114"})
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

}

func TestGetConfigDoesNotExposeRunningStorageMap(t *testing.T) {
	app, _ := startTestAppWith(t, "", &fakePSN{})
	copy := app.GetConfig()
	copy.Storage.Platforms["ps3"] = config.PlatformStorage{TitleUpdatesDir: filepath.Join(t.TempDir(), "changed")}
	if app.GetConfig().Storage.Platforms["ps3"].TitleUpdatesDir != "" {
		t.Fatal("map aliases running configuration")
	}
}

func TestEmulatorStorageOverlapRejectedOnSaveAndExternalReload(t *testing.T) {
	app, configPath := startTestApp(t, "")
	before := app.GetConfig()
	_, gamePackages := makeRPCS3Paths(t)
	for _, root := range []string{gamePackages, filepath.Join(gamePackages, "updates"), filepath.Dir(gamePackages)} {
		next := app.GetConfig()
		next.RPCS3.HDD0Game = gamePackages
		next.Storage.Platforms["ps3"] = config.PlatformStorage{TitleUpdatesDir: root}
		if err := app.SaveConfig(&next); err == nil {
			t.Fatalf("save accepted overlap: %s", root)
		}
		if err := config.Save(configPath, &next); err != nil {
			t.Fatal(err)
		}
		app.reloadConfigFile()
		if !reflect.DeepEqual(app.GetConfig(), before) {
			t.Fatal("external edit applied unsafe storage")
		}
	}
}

func TestSaveConfigDoesNotKeepCallerConfiguration(t *testing.T) {
	app, _ := startTestApp(t, "")
	next := app.GetConfig()
	next.UI.Theme = "dark"
	if err := app.SaveConfig(&next); err != nil {
		t.Fatal(err)
	}
	next.UI.Theme = "light"
	next.Storage.Platforms["ps3"] = config.PlatformStorage{TitleUpdatesDir: "caller changed this"}
	got := app.GetConfig()
	if got.UI.Theme != "dark" || got.Storage.Platforms["ps3"].TitleUpdatesDir != "" {
		t.Fatal("caller changed the running configuration after SaveConfig")
	}
}

func TestFirmwareVariantsWithSameFilenameStaySeparate(t *testing.T) {
	server := newPKGServer(t)
	app, _ := startTestAppWith(t, "", &fakePSN{})
	for _, variant := range []string{"Firmware", "Recovery"} {
		update := server.update("13.52", variant+"/PS4UPDATE.PUP", []byte(variant))
		id, err := app.EnqueueDownload(jobs.Request{TitleID: "firmware", Mode: "ps4", Region: "us", Kind: jobs.KindFirmware, FirmwareType: variant, Update: update})
		if err != nil {
			t.Fatal(err)
		}
		waitForJob(t, app, id, jobs.StateDone)
	}
	titles, err := app.ListDownloadLibrary()
	if err != nil || len(titles) != 1 || len(titles[0].Files) != 2 {
		t.Fatalf("%+v, %v", titles, err)
	}
	seen := map[string]bool{}
	for _, file := range titles[0].Files {
		data, err := os.ReadFile(file.Path)
		if err != nil {
			t.Fatal(err)
		}
		if file.FirmwareType == "recovery" && string(data) != "Recovery" {
			t.Fatal("recovery overwritten")
		}
		if file.FirmwareType == "firmware" && string(data) != "Firmware" {
			t.Fatal("firmware overwritten")
		}
		seen[file.FirmwareType] = true
	}
	if !seen["firmware"] || !seen["recovery"] {
		t.Fatal("firmware types lost in scan")
	}
}
