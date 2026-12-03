package deviceconfig

import (
	"net/http"
	"strconv"

	"github.com/amir1848/fanoos/internal/app/auth"
	"github.com/amir1848/fanoos/internal/app/environment"
	"github.com/gin-gonic/gin"
)

// RegisterPublicRoutes mounts the device-facing config endpoint. It lives
// outside the auth middleware on purpose: an ESP32 board has no user session.
// The chip ID is an identifier, not a credential — accepted v1 risk, see
// docs/plans/config-driven-firmware.md (Security notes).
func RegisterPublicRoutes(r *gin.RouterGroup) {
	r.GET("/device/config", getDeviceConfig)
}

// RegisterProtectedRoutes mounts the installer-facing wiring view.
func RegisterProtectedRoutes(r *gin.RouterGroup) {
	r.GET("/devices/:id/wiring", auth.RequireResource(environment.ResourceManage), getWiring)
}

func getDeviceConfig(ctx *gin.Context) {
	c := ctx.Request.Context()

	chip := ctx.Query("chip")
	if chip == "" {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "chip query parameter is required"})
		return
	}

	cfg, err := GetConfigByChip(c, chip)
	if err != nil {
		// Unknown chip → 404 so firmware can tell "not registered yet"
		// (keep polling) apart from a server problem (5xx).
		ctx.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}

	ctx.JSON(http.StatusOK, cfg)
}

func getWiring(ctx *gin.Context) {
	c := ctx.Request.Context()

	id, err := strconv.ParseInt(ctx.Param("id"), 10, 64)
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "invalid device id"})
		return
	}

	wiring, err := GetWiring(c, id)
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	ctx.JSON(http.StatusOK, wiring)
}
