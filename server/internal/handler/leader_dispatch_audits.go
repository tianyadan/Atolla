package handler

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
)

// AdminLeaderDispatchAudits 返回持久的派发决策快照，候选人的分数保留派发当时的状态。
func (h *Handler) AdminLeaderDispatchAudits(c *gin.Context) {
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "50"))
	items, err := h.svc.Store.ListLeaderDispatchAudits(c.Request.Context(), limit)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	notifications, err := h.svc.Store.ListLeaderNotificationAudits(c.Request.Context(), limit)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	creations, err := h.svc.Store.ListLeaderAutoCreationAudits(c.Request.Context(), limit)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "creations": creations, "notifications": notifications})
}
