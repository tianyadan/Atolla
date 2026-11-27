package handler

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
)

// 确认卡始终从持久状态读取；不接受客户端传入的 actor 或动作参数。
func (h *Handler) AdminLeaderConfirmationGet(c *gin.Context) {
	a, err := h.svc.Store.GetLeaderAction(c.Request.Context(), c.Param("id"))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if a == nil || a.Actor != c.GetString("admin_user") {
		c.JSON(http.StatusNotFound, gin.H{"error": "confirmation not found"})
		return
	}
	leader, err := h.svc.Store.GetLeaderAgentID(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if leader != a.LeaderID {
		c.JSON(http.StatusConflict, gin.H{"error": "Leader 已切换"})
		return
	}
	belongs, err := h.svc.Store.LeaderConversationBelongsTo(c.Request.Context(), a.ConversationID, a.LeaderID)
	if err != nil || !belongs {
		c.JSON(http.StatusConflict, gin.H{"error": "Leader 会话已失效"})
		return
	}
	if _, err := h.svc.Store.LeaderUserMessageText(c.Request.Context(), a.MessageID, a.ConversationID); err != nil {
		c.JSON(http.StatusConflict, gin.H{"error": "原始用户消息已失效"})
		return
	}
	if a.Status == "pending" && time.Now().After(a.ExpiresAt) {
		_, _ = h.svc.Store.TransitionLeaderAction(c.Request.Context(), a.ID, "pending", "expired")
		a, err = h.svc.Store.GetLeaderAction(c.Request.Context(), a.ID)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
	}
	// 若写入结果气泡曾失败，读取持久确认卡时幂等补齐，避免刷新后丢失决定回执。
	if _, err := h.svc.Store.InsertLeaderDecisionStage(c.Request.Context(), a.ID); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, a)
}

// 聊天已回复与任务是否完成分别返回；只允许原消息所属账号读取。
func (h *Handler) AdminLeaderRequestProgress(c *gin.Context) {
	p, err := h.svc.Store.GetLeaderRequestProgress(c.Request.Context(), c.Param("id"))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if p == nil || p.Actor != c.GetString("admin_user") {
		c.JSON(http.StatusNotFound, gin.H{"error": "request not found"})
		return
	}
	if c.Query("diagnostics") == "1" {
		// 先核对原请求所有者，再读取诊断信息；不向前端泄露原始工具参数或返回值。
		d, err := h.svc.Store.GetLeaderRequestDiagnostics(c.Request.Context(), p.RequestID)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, d)
		return
	}
	c.JSON(http.StatusOK, p)
}

func (h *Handler) AdminLeaderConfirmationDecision(c *gin.Context) {
	var body struct {
		Decision string `json:"decision"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || (body.Decision != "approve" && body.Decision != "reject") {
		c.JSON(http.StatusBadRequest, gin.H{"error": "decision must be approve or reject"})
		return
	}
	a, err := h.svc.DecideLeaderAction(c.Request.Context(), c.Param("id"), c.GetString("admin_user"), body.Decision == "approve")
	if err != nil {
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		return
	}
	if a.Status == "expired" {
		c.JSON(http.StatusGone, a)
		return
	}
	if a.Status == "stale" || a.Status == "failed" || a.Status == "executing" || a.Status == "uncertain" {
		c.JSON(http.StatusConflict, a)
		return
	}
	c.JSON(http.StatusOK, a)
}
