package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

// AdminSiriAgentGet GET /api/admin/siri-agent
func (h *Handler) AdminSiriAgentGet(c *gin.Context) {
	settings, err := h.svc.Store.GetSiriAgentSettings(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, settings)
}

// AdminSiriAgentPut PUT /api/admin/siri-agent；agent_id=0 表示清空。
func (h *Handler) AdminSiriAgentPut(c *gin.Context) {
	var body struct {
		AgentID int64 `json:"agent_id"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || body.AgentID < 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid agent_id"})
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
	if err := h.svc.Store.SetSiriDefaultAgent(c.Request.Context(), body.AgentID); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	settings, _ := h.svc.Store.GetSiriAgentSettings(c.Request.Context())
	c.JSON(http.StatusOK, settings)
}
