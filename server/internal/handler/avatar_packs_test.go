package handler

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"atolla/server/internal/avatarpack"
	"atolla/server/internal/store"
)

func TestAvatarPackAdminRoutesRequireJWT(t *testing.T) {
	router, _, _ := newManagedAgentAPITest(t)
	for _, path := range []string{"/api/admin/avatar-packs", "/api/admin/avatar-packs/prompt", "/api/admin/avatar-packs/template"} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("%s status=%d want 401", path, w.Code)
		}
	}
}

func TestAvatarPackPromptContainsCompleteGenerationContract(t *testing.T) {
	router, _, token := newManagedAgentAPITest(t)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/admin/avatar-packs/prompt", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var body struct {
		Prompt string `json:"prompt"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	for _, required := range []string{"atolla.avatar-pack.v1", "manifest.json", "frames/coding/000.png", "72 张", "48×48", "RGBA"} {
		if !strings.Contains(body.Prompt, required) {
			t.Fatalf("prompt missing %q", required)
		}
	}
}

func TestAvatarPackTemplateContainsOnlyImportableStructure(t *testing.T) {
	router, _, token := newManagedAgentAPITest(t)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/admin/avatar-packs/template", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "application/zip" {
		t.Fatalf("status=%d content-type=%q body=%s", w.Code, w.Header().Get("Content-Type"), w.Body.String())
	}
	zr, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	entries := map[string]bool{}
	var manifest avatarpack.Manifest
	for _, file := range zr.File {
		entries[file.Name] = true
		if file.Name == "manifest.json" {
			r, _ := file.Open()
			raw, _ := io.ReadAll(r)
			_ = r.Close()
			if err := json.Unmarshal(raw, &manifest); err != nil {
				t.Fatal(err)
			}
		}
	}
	if manifest.Schema != avatarpack.SchemaV1 || len(manifest.Actions) != 9 {
		t.Fatalf("manifest=%+v", manifest)
	}
	if entries["README.txt"] {
		t.Fatal("模板不得包含会被导入器拒绝的 README")
	}
	for _, action := range avatarpack.Actions {
		if !entries["frames/"+action+"/"] {
			t.Fatalf("missing action dir %s", action)
		}
	}
}

func TestAvatarPackDeleteReferencedReturnsConflict(t *testing.T) {
	router, st, token := newManagedAgentAPITest(t)
	ctx := context.Background()
	packID := "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
	if err := st.CreateAvatarPack(ctx, store.AvatarPack{PackID: packID, Name: "引用头像"}, store.AvatarPackVersion{PackID: packID, Version: 1, PackageChecksum: "handler-sum"}); err != nil {
		t.Fatal(err)
	}
	version := 1
	if _, err := st.CreateManagedAgent(ctx, store.ManagedAgentInput{Name: "A", Engine: "codex", AvatarPackID: &packID, AvatarPackVersion: &version}); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodDelete, "/api/admin/avatar-packs/"+packID, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	router.ServeHTTP(w, req)
	if w.Code != http.StatusConflict {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestAvatarPackReplaceUnknownPackReturnsNotFound(t *testing.T) {
	router, _, token := newManagedAgentAPITest(t)
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", "avatar.zip")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write([]byte("not-read-for-unknown-pack"))
	_ = writer.WriteField("upgrade_agents", "true")
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/admin/avatar-packs/aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa/replace", &body)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	router.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestAvatarPackSpriteRouteParsesPNGScaleSuffix(t *testing.T) {
	router, st, token := newManagedAgentAPITest(t)
	packID := "cccccccc-cccc-4ccc-8ccc-cccccccccccc"
	err := st.CreateAvatarPack(context.Background(), store.AvatarPack{PackID: packID, Name: "路由头像"}, store.AvatarPackVersion{
		PackID: packID, Version: 1, PackageChecksum: "sprite-route-sum", StoragePath: filepath.Join(packID, "1"),
	})
	if err != nil {
		t.Fatal(err)
	}

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/admin/avatar-packs/"+packID+"/1/sprite@48.png", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	router.ServeHTTP(w, req)
	// 测试目录没有精灵文件，因此正确解析 scale 后应进入服务层并返回 404，不能在参数解析阶段返回 400。
	if w.Code != http.StatusNotFound {
		t.Fatalf("status=%d body=%s, want 404", w.Code, w.Body.String())
	}
}
