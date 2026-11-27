package handler

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"

	"atolla/server/internal/avatarpack"
	"atolla/server/internal/service"
	"atolla/server/internal/store"
	"github.com/gin-gonic/gin"
)

const avatarPackPrompt = `请为 Atolla 生成一套可导入的像素角色头像素材包。

角色要求：
1. 设计一个完整、清晰、适合小尺寸显示的像素角色；透明背景，不要阴影底板、文字、水印或边框。
2. 全部帧必须保持同一角色、同一正面视角、同一画布位置、比例、轮廓、配色和光源，只改变动作与必要的肢体细节。
3. 每张图片必须是 48×48、RGBA、非动画 PNG；禁止 SVG、GIF、APNG、视频、外链和调色板 PNG。

动作与帧：
- 固定 9 个动作：idle、typing、sleep、eat、alert、error、celebrate、ponder、coding。
- 每个动作严格生成 8 帧，帧序号固定为 000.png 至 007.png，共 72 张 PNG。
- 相邻帧动作要连续，首尾衔接后可循环播放；角色主体不得超出画布。

请严格按以下目录交付，不要增加任何文件：
manifest.json
frames/idle/000.png ... 007.png
frames/typing/000.png ... 007.png
frames/sleep/000.png ... 007.png
frames/eat/000.png ... 007.png
frames/alert/000.png ... 007.png
frames/error/000.png ... 007.png
frames/celebrate/000.png ... 007.png
frames/ponder/000.png ... 007.png
frames/coding/000.png ... 007.png

manifest.json 必须使用以下结构，actions 的顺序不得改变：
{
  "schema": "atolla.avatar-pack.v1",
  "name": "请填写角色名称",
  "version": "1.0.0",
  "author": "请填写作者",
  "license": "personal-use",
  "frameSize": 48,
  "framesPerAction": 8,
  "actions": ["idle", "typing", "sleep", "eat", "alert", "error", "celebrate", "ponder", "coding"]
}

最终把 manifest.json 与 frames 目录放在 ZIP 根目录打包。不要在 ZIP 外再套一层目录，也不要放 README、缩略图或其他说明文件。若你不能直接生成 ZIP，请仍按上述路径逐一输出文件，供我下载后按原目录打包。`

func (h *Handler) AdminAvatarPacksList(c *gin.Context) {
	items, err := h.svc.ListAvatarPackViews(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if items == nil {
		items = []service.AvatarPackView{}
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

func (h *Handler) AdminAvatarPackPrompt(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"prompt": avatarPackPrompt})
}

func (h *Handler) AdminAvatarPackTemplate(c *gin.Context) {
	var out bytes.Buffer
	zw := zip.NewWriter(&out)
	manifest := avatarpack.Manifest{Schema: avatarpack.SchemaV1, Name: "我的像素角色", Version: "1.0.0", Author: "local-user", License: "personal-use", FrameSize: 48, FramesPerAction: avatarpack.FramesPerAction, Actions: avatarpack.Actions}
	raw, _ := json.MarshalIndent(manifest, "", "  ")
	w, _ := zw.Create("manifest.json")
	_, _ = w.Write(append(raw, '\n'))
	// 模板仅保留导入协议允许的目录，用户填入 PNG 后可直接上传，无需手动删除说明文件。
	for _, action := range avatarpack.Actions {
		_, _ = zw.Create(fmt.Sprintf("frames/%s/", action))
	}
	_ = zw.Close()
	c.Header("Content-Disposition", `attachment; filename="atolla-avatar-pack-template.zip"`)
	c.Data(http.StatusOK, "application/zip", out.Bytes())
}

func (h *Handler) AdminAvatarPackImport(c *gin.Context) {
	header, err := c.FormFile("file")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "ZIP file is required"})
		return
	}
	file, err := header.Open()
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	defer file.Close()
	preview, err := h.svc.PrepareAvatarPackImport(c.Request.Context(), file, header.Size)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, store.ErrAvatarPackDuplicate) {
			status = http.StatusConflict
		}
		c.JSON(status, gin.H{"error": err.Error(), "preview": preview})
		return
	}
	c.JSON(http.StatusOK, preview)
}

func (h *Handler) AdminAvatarPackConfirm(c *gin.Context) {
	item, err := h.svc.ConfirmAvatarPackImport(c.Request.Context(), c.Param("token"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusCreated, item)
}

func (h *Handler) AdminAvatarPackDiscard(c *gin.Context) {
	if err := h.svc.DiscardAvatarPackPreview(c.Param("token")); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (h *Handler) AdminAvatarPackReplace(c *gin.Context) {
	header, err := c.FormFile("file")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "ZIP file is required"})
		return
	}
	file, err := header.Open()
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	defer file.Close()
	upgradeAgents := true
	if raw := strings.TrimSpace(c.PostForm("upgrade_agents")); raw != "" {
		parsed, parseErr := strconv.ParseBool(raw)
		if parseErr != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "upgrade_agents must be boolean"})
			return
		}
		upgradeAgents = parsed
	}
	preview, err := h.svc.PrepareAvatarPackReplacement(c.Request.Context(), c.Param("packId"), file, header.Size, upgradeAgents)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, store.ErrAvatarPackNotFound) {
			status = http.StatusNotFound
		} else if errors.Is(err, store.ErrAvatarPackDuplicate) {
			status = http.StatusConflict
		}
		c.JSON(status, gin.H{"error": err.Error(), "preview": preview})
		return
	}
	c.JSON(http.StatusOK, preview)
}

func (h *Handler) AdminAvatarPackUpdate(c *gin.Context) {
	var body struct{ Name, Author, License string }
	if err := c.ShouldBindJSON(&body); err != nil || strings.TrimSpace(body.Name) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "name is required"})
		return
	}
	if err := h.svc.UpdateAvatarPackMetadata(c.Request.Context(), c.Param("packId"), body.Name, body.Author, body.License); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (h *Handler) AdminAvatarPackDelete(c *gin.Context) {
	err := h.svc.DeleteAvatarPack(c.Request.Context(), c.Param("packId"))
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, store.ErrAvatarPackInUse) {
			status = http.StatusConflict
		}
		if errors.Is(err, store.ErrAvatarPackNotFound) {
			status = http.StatusNotFound
		}
		c.JSON(status, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (h *Handler) AdminAvatarPackRetrySync(c *gin.Context) {
	if err := h.svc.RetryAvatarPackSync(c.Request.Context(), c.Param("packId")); err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, store.ErrAvatarPackNotFound) {
			status = http.StatusNotFound
		}
		c.JSON(status, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"ok": true})
}

func (h *Handler) AdminAvatarPackSprite(c *gin.Context) {
	version, err := strconv.Atoi(c.Param("version"))
	if err != nil || version < 1 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid version"})
		return
	}
	asset := c.Param("asset")
	if !strings.HasPrefix(asset, "sprite@") || !strings.HasSuffix(asset, ".png") {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid sprite asset"})
		return
	}
	scaleParam := strings.TrimSuffix(strings.TrimPrefix(asset, "sprite@"), ".png")
	scale, err := strconv.Atoi(scaleParam)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid scale"})
		return
	}
	filePath, checksum, err := h.svc.OpenAvatarPackFile(c.Request.Context(), c.Param("packId"), version, scale)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}
	if _, err := os.Stat(filePath); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "avatar sprite missing"})
		return
	}
	c.Header("ETag", fmt.Sprintf(`"%s"`, checksum))
	c.Header("Cache-Control", "private, max-age=31536000, immutable")
	c.File(filePath)
}
