package orchestrator

import (
	"testing"

	mearsync "github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/mea/rsync"
)

func TestResolveRsyncConfigWholeServerAndFolderRules(t *testing.T) {
	ws := true
	src, dst, opts, rec, err := resolveRsyncConfig(RsyncStageRequest{
		SourceVMID:  "vm-1",
		Stage:       mearsync.StageInitialSync,
		Source:      &mearsync.HostEndpoint{IP: "10.0.0.2"},
		Destination: &mearsync.HostEndpoint{IP: "10.0.0.9"},
		WholeServer: &ws,
		Exclude:     []string{"/var/cache"},
		ExtraMounts: []string{"*"},
	}, rsyncMeta{RecoveryEnabled: true}, false)
	if err != nil {
		t.Fatalf("whole-server config failed: %v", err)
	}
	if src.Path != "/" || dst.Path != "/" || src.Port != 22 || dst.Port != 22 || !rec {
		t.Fatalf("unexpected endpoints: src=%+v dst=%+v rec=%v", src, dst, rec)
	}
	if opts == nil || opts.Direction != mearsync.DirectionPull || !opts.WholeServer || len(opts.ExtraMounts) != 1 {
		t.Fatalf("unexpected sync opts: %+v", opts)
	}

	// Folder copy rejects exclude outside source folder.
	folder := false
	_, _, _, _, err = resolveRsyncConfig(RsyncStageRequest{
		SourceVMID:  "vm-1",
		Stage:       mearsync.StageInitialSync,
		Source:      &mearsync.HostEndpoint{IP: "10.0.0.2", Path: "/srv/app"},
		Destination: &mearsync.HostEndpoint{IP: "10.0.0.9", Path: "/srv/app"},
		WholeServer: &folder,
		Exclude:     []string{"/var/log"},
	}, rsyncMeta{RecoveryEnabled: true}, false)
	if err == nil {
		t.Fatal("expected exclude outside /srv/app to fail")
	}

	// Saved config is carried forward when subsequent stages omit endpoints.
	saved := rsyncMeta{
		Source:          &src,
		Destination:     &dst,
		SyncOptions:     opts,
		RecoveryEnabled: true,
	}
	src2, dst2, opts2, _, err := resolveRsyncConfig(RsyncStageRequest{
		SourceVMID: "vm-1",
		Stage:      mearsync.StageDeltaSync,
	}, saved, true)
	if err != nil || src2.IP != "10.0.0.2" || dst2.IP != "10.0.0.9" || !opts2.WholeServer {
		t.Fatalf("saved carry-forward failed: src=%+v dst=%+v opts=%+v err=%v", src2, dst2, opts2, err)
	}
}
