package handler

import (
	"errors"
	"net/http"

	"atolla/server/internal/store"
	"github.com/gin-gonic/gin"
)

// AdminLeaderAgentGet 返回实例全局唯一的 Leader 身份。
func (h *Handler) AdminLeaderAgentGet(c *gin.Context) {
	id, err := h.svc.Store.GetLeaderAgentID(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"agent_id": id})
}

// AdminLeaderAgentPut 使用旧身份作为并发前置条件；更换 Leader 的确认由 UI 发起，服务端再复核。
func (h *Handler) AdminLeaderAgentPut(c *gin.Context) {
	var body struct {
		AgentID         int64 `json:"agent_id"`
		ExpectedAgentID int64 `json:"expected_agent_id"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || body.AgentID < 0 || body.ExpectedAgentID < 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid leader agent id"})
		return
	}
	if body.AgentID > 0 {
		agent, err := h.svc.Store.GetManagedAgent(c.Request.Context(), body.AgentID)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		if agent == nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "agent not found"})
			return
		}
	}
	if err := h.svc.Store.SetLeaderAgentID(c.Request.Context(), body.ExpectedAgentID, body.AgentID); err != nil {
		if errors.Is(err, store.ErrLeaderChanged) {
			c.JSON(http.StatusConflict, gin.H{"error": "Leader 已变更，请刷新后重试"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"agent_id": body.AgentID})
}
