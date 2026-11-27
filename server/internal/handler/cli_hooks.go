package handler

import (
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"atolla/server/internal/clihooks"
)

// CLIHookEvent 接收本机 Bridge 的统一完成事件；不向局域网开放。
func (h *Handler) CLIHookEvent(c *gin.Context) {
	if !requestIsLoopback(c.Request.RemoteAddr) || h.svc.CLIHooks == nil {
		c.JSON(http.StatusForbidden, gin.H{"error": "仅允许本机 CLI Hook"})
		return
	}
	token := strings.TrimSpace(strings.TrimPrefix(c.GetHeader("Authorization"), "Bearer "))
	if !h.svc.CLIHooks.ValidateToken(token) {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "CLI Hook 令牌无效"})
		return
	}
	var event clihooks.Event
	if err := c.ShouldBindJSON(&event); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "事件格式无效"})
		return
	}
	result, err := h.svc.HandleCLIHookEvent(c.Request.Context(), event)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "result": result})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true, "result": result})
}

// AdminCLIHooksList 返回 CLI 适配器状态。
func (h *Handler) AdminCLIHooksList(c *gin.Context) {
	items, err := h.svc.ListCLIHooks(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

// AdminCLIHooksDetect 重新检测本机 CLI。
func (h *Handler) AdminCLIHooksDetect(c *gin.Context) {
	items, err := h.svc.DetectCLIHooks(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

// AdminCLIHookPut 开启或关闭一个 provider。
func (h *Handler) AdminCLIHookPut(c *gin.Context) {
	var body struct {
		Enabled bool `json:"enabled"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "enabled 必填"})
		return
	}
	item, err := h.svc.SetCLIHookEnabled(c.Request.Context(), c.Param("provider"), body.Enabled)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "item": item})
		return
	}
	c.JSON(http.StatusOK, item)
}

// AdminCLIHookRepair 重新写入缺失的 Atolla 管理项。
func (h *Handler) AdminCLIHookRepair(c *gin.Context) {
	item, err := h.svc.RepairCLIHook(c.Request.Context(), c.Param("provider"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "item": item})
		return
	}
	c.JSON(http.StatusOK, item)
}

// AdminCLIHookTest 通过统一事件通道发送一条明确标记的真实测试通知。
func (h *Handler) AdminCLIHookTest(c *gin.Context) {
	provider := c.Param("provider")
	now := time.Now()
	result, err := h.svc.HandleCLIHookEvent(c.Request.Context(), clihooks.Event{
		EventID:  provider + ":test:" + now.Format("20060102150405.000000000"),
		Provider: provider, Event: "run.completed", Status: "success",
		Summary: "Atolla CLI 完成通知测试", CWD: h.svc.Cfg.WorkspaceRoot, OccurredAt: now,
	})
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "result": result})
		return
	}
	if result != "notified" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "测试通知未发送：" + result, "result": result})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true, "result": result})
}

func requestIsLoopback(remoteAddr string) bool {
	host, _, err := net.SplitHostPort(strings.TrimSpace(remoteAddr))
	if err != nil {
		host = strings.TrimSpace(remoteAddr)
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
