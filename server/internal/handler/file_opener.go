package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"atolla/server/internal/service"
)

func (h *Handler) AdminFileOpenersGet(c *gin.Context) {
	settings, err := h.svc.GetFileOpenerSettings(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, settings)
}

func (h *Handler) AdminFileOpenersPut(c *gin.Context) {
	var body struct {
		AppID string `json:"app_id"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	settings, err := h.svc.SaveFileOpenerSettings(c.Request.Context(), body.AppID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, settings)
}

func (h *Handler) AdminFileOpenersOpen(c *gin.Context) {
	var body service.LocalFileOpenRequest
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := h.svc.OpenLocalFile(c.Request.Context(), body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"opened": true})
}
