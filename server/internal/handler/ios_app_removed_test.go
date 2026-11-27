package handler

import (
	"strings"
	"testing"

	"atolla/server/internal/service"
	"github.com/gin-gonic/gin"
)

func TestIOSAppBuildRoutesRemoved(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	New(&service.Service{}).Register(router)

	for _, route := range router.Routes() {
		if strings.HasPrefix(route.Path, "/api/admin/ios-app") {
			t.Fatalf("removed iOS App build route is still registered: %s %s", route.Method, route.Path)
		}
	}
}
