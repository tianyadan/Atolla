package handler

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
)

// AdminAgentMCPsList 返回当前数字员工真实可见的 MCP 与 Agent 级状态。
func (h *Handler) AdminAgentMCPsList(c *gin.Context) {
	id, _ := strconv.ParseInt(c.Param("id"), 10, 64)
	if id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "bad id"})
		return
	}
	items, err := h.svc.ListAgentMCPs(c.Request.Context(), id)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	enabled := 0
	for _, item := range items {
		if item.Enabled {
			enabled++
		}
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "total": len(items), "enabled": enabled})
}

func (h *Handler) AdminAgentMCPUpdate(c *gin.Context) {
	id, _ := strconv.ParseInt(c.Param("id"), 10, 64)
	var body struct {
		Enabled *bool `json:"enabled"`
	}
	if id <= 0 || c.ShouldBindJSON(&body) != nil || body.Enabled == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
		return
	}
	if err := h.svc.SetAgentMCPEnabled(c.Request.Context(), id, c.Param("key"), *body.Enabled); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	h.AdminAgentMCPsList(c)
}

// AdminAgentMCPRemove 只解除当前 Agent 的 MCP 使用权，不删除 CLI 原始配置。
func (h *Handler) AdminAgentMCPRemove(c *gin.Context) {
	id, _ := strconv.ParseInt(c.Param("id"), 10, 64)
	if id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "bad id"})
		return
	}
	if err := h.svc.RemoveAgentMCP(c.Request.Context(), id, c.Param("key")); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	h.AdminAgentMCPsList(c)
}
