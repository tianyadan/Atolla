package service

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"atolla/server/internal/avatarpack"
	"atolla/server/internal/store"
)

func newAvatarPackServiceTest(t *testing.T) *Service {
	t.Helper()
	st, err := store.NewWithDriver(store.DriverSQLite, filepath.Join(t.TempDir(), "service.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.SQLDB().Close() })
	return &Service{Store: st, avatarPackStorageRoot: filepath.Join(t.TempDir(), "avatar-packs")}
}

func avatarPackArchive(t *testing.T) []byte {
	return avatarPackArchiveVariant(t, "服务测试头像", "1.0.0", 180)
}

func avatarPackArchiveVariant(t *testing.T, name, version string, blue uint8) []byte {
	t.Helper()
	manifest := avatarpack.Manifest{
		Schema: avatarpack.SchemaV1, Name: name, Version: version,
		Author: "test", License: "personal-use", FrameSize: 16,
		FramesPerAction: avatarpack.FramesPerAction, Actions: append([]string(nil), avatarpack.Actions...),
	}
	var out bytes.Buffer
	zw := zip.NewWriter(&out)
	raw, _ := json.Marshal(manifest)
	w, _ := zw.Create("manifest.json")
	_, _ = w.Write(raw)
	for actionIndex, action := range avatarpack.Actions {
		for frame := 0; frame < avatarpack.FramesPerAction; frame++ {
			img := image.NewNRGBA(image.Rect(0, 0, 16, 16))
			img.SetNRGBA(0, 0, color.NRGBA{R: uint8(actionIndex + 1), G: uint8(frame + 1), B: blue, A: 255})
			var frameRaw bytes.Buffer
			if err := png.Encode(&frameRaw, img); err != nil {
				t.Fatal(err)
			}
			w, _ = zw.Create("frames/" + action + "/00" + string(rune('0'+frame)) + ".png")
			_, _ = w.Write(frameRaw.Bytes())
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestAvatarPackReplacementCreatesVersionAndOptionallyUpgradesAgents(t *testing.T) {
	ctx := context.Background()
	svc := newAvatarPackServiceTest(t)
	raw := avatarPackArchive(t)
	preview, err := svc.PrepareAvatarPackImport(ctx, bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	installed, err := svc.ConfirmAvatarPackImport(ctx, preview.Token)
	if err != nil {
		t.Fatal(err)
	}
	packID := installed.PackID
	version := 1
	agentID, err := svc.Store.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "替换测试", Engine: "codex", AvatarPackID: &packID, AvatarPackVersion: &version})
	if err != nil {
		t.Fatal(err)
	}

	replacement := avatarPackArchiveVariant(t, "新素材名称不会覆盖元数据", "2.0.0", 220)
	replacePreview, err := svc.PrepareAvatarPackReplacement(ctx, packID, bytes.NewReader(replacement), int64(len(replacement)), true)
	if err != nil {
		t.Fatalf("prepare replacement: %v", err)
	}
	if replacePreview.TargetPackID != packID || replacePreview.TargetVersion != 2 || !replacePreview.UpgradeAgents {
		t.Fatalf("preview=%+v", replacePreview)
	}
	replaced, err := svc.ConfirmAvatarPackImport(ctx, replacePreview.Token)
	if err != nil {
		t.Fatalf("confirm replacement: %v", err)
	}
	if replaced.LatestVersion == nil || replaced.LatestVersion.Version != 2 || replaced.Name != installed.Name {
		t.Fatalf("replaced=%+v", replaced)
	}
	agent, err := svc.Store.GetManagedAgent(ctx, agentID)
	if err != nil || agent == nil || agent.AvatarPackVersion != 2 {
		t.Fatalf("agent=%+v err=%v", agent, err)
	}
	if _, err := os.Stat(filepath.Join(svc.avatarPackRoot(), packID, "1", "sprite@48.png")); err != nil {
		t.Fatalf("旧版本必须保留: %v", err)
	}
	if _, err := os.Stat(filepath.Join(svc.avatarPackRoot(), packID, "2", "sprite@48.png")); err != nil {
		t.Fatalf("新版本缺失: %v", err)
	}

	third := avatarPackArchiveVariant(t, "第三版", "3.0.0", 240)
	thirdPreview, err := svc.PrepareAvatarPackReplacement(ctx, packID, bytes.NewReader(third), int64(len(third)), false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ConfirmAvatarPackImport(ctx, thirdPreview.Token); err != nil {
		t.Fatal(err)
	}
	agent, err = svc.Store.GetManagedAgent(ctx, agentID)
	if err != nil || agent == nil || agent.AvatarPackVersion != 2 {
		t.Fatalf("不升级时应保留旧引用: agent=%+v err=%v", agent, err)
	}
}

func TestAvatarPackPreviewConfirmIsSingleUse(t *testing.T) {
	svc := newAvatarPackServiceTest(t)
	raw := avatarPackArchive(t)
	preview, err := svc.PrepareAvatarPackImport(context.Background(), bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	items, _ := svc.Store.ListAvatarPacks(context.Background())
	if len(items) != 0 {
		t.Fatalf("预览阶段不应落库: %+v", items)
	}
	installed, err := svc.ConfirmAvatarPackImport(context.Background(), preview.Token)
	if err != nil {
		t.Fatalf("confirm: %v", err)
	}
	if installed.LatestVersion == nil || installed.LatestVersion.Version != 1 {
		t.Fatalf("installed=%+v", installed)
	}
	for _, name := range []string{"manifest.json", "preview.png", "sprite@16.png", "sprite@32.png", "sprite@48.png"} {
		if _, err := os.Stat(filepath.Join(svc.avatarPackRoot(), installed.PackID, "1", name)); err != nil {
			t.Fatalf("missing %s: %v", name, err)
		}
	}
	if _, err := svc.ConfirmAvatarPackImport(context.Background(), preview.Token); err == nil {
		t.Fatal("预览 token 不得重复使用")
	}
}

func TestAvatarPackExpiredTokenAndDuplicateChecksum(t *testing.T) {
	svc := newAvatarPackServiceTest(t)
	raw := avatarPackArchive(t)
	preview, err := svc.PrepareAvatarPackImport(context.Background(), bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	svc.avatarPackPreviewMu.Lock()
	pending := svc.avatarPackPreviews[preview.Token]
	pending.ExpiresAt = time.Now().Add(-time.Second)
	svc.avatarPackPreviews[preview.Token] = pending
	svc.avatarPackPreviewMu.Unlock()
	if _, err := svc.ConfirmAvatarPackImport(context.Background(), preview.Token); err == nil {
		t.Fatal("过期 token 应被拒绝")
	}
	if _, err := os.Stat(pending.Build.OutputDir); !os.IsNotExist(err) {
		t.Fatalf("过期预览临时目录应清理: %v", err)
	}

	preview, err = svc.PrepareAvatarPackImport(context.Background(), bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ConfirmAvatarPackImport(context.Background(), preview.Token); err != nil {
		t.Fatal(err)
	}
	duplicate, err := svc.PrepareAvatarPackImport(context.Background(), bytes.NewReader(raw), int64(len(raw)))
	if err != store.ErrAvatarPackDuplicate || duplicate.ExistingPackID == "" {
		t.Fatalf("duplicate=%+v err=%v", duplicate, err)
	}
}

func TestDiscardAvatarPackPreviewRemovesOnlyManagedStagingDirectory(t *testing.T) {
	svc := newAvatarPackServiceTest(t)
	raw := avatarPackArchive(t)
	preview, err := svc.PrepareAvatarPackImport(context.Background(), bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	svc.avatarPackPreviewMu.Lock()
	dir := svc.avatarPackPreviews[preview.Token].Build.OutputDir
	svc.avatarPackPreviewMu.Unlock()
	if err := svc.DiscardAvatarPackPreview(preview.Token); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("取消后临时目录应不存在: %v", err)
	}
	if err := svc.DiscardAvatarPackPreview(preview.Token); err == nil {
		t.Fatal("取消 token 必须单次使用")
	}
	outside := filepath.Join(t.TempDir(), "avatar-pack-outside")
	if err := os.MkdirAll(outside, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := removeAvatarPackStagingDir(filepath.Join(svc.avatarPackRoot(), ".staging"), outside); err == nil {
		t.Fatal("不得清理非托管目录")
	}
}
