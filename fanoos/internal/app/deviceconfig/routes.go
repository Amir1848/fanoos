package deviceconfig

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/amir1848/fanoos/internal/app/auth"
	"github.com/amir1848/fanoos/internal/app/environment"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// Test LAN only. Anyone with a registered MAC can read its relay keys.
func RegisterPublicRoutes(r *gin.RouterGroup) {
	r.GET("/device/config", getDeviceConfig)
}

// RegisterProtectedRoutes mounts the installer-facing wiring view.
func RegisterProtectedRoutes(r *gin.RouterGroup) {
	r.GET("/devices/:id/wiring", auth.RequireResource(environment.ResourceManage), getWiring)
	r.PUT("/devices/:id/wiring", auth.RequireResource(environment.ResourceManage), updateWiring)
}

func getDeviceConfig(ctx *gin.Context) {
	c := ctx.Request.Context()

	chip := ctx.Query("chip")
	if chip == "" {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "chip query parameter is required"})
		return
	}

	ctx.Header("Cache-Control", "no-store")
	cfg, err := GetConfigByChip(c, chip)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			ctx.AbortWithStatus(http.StatusNotFound)
		} else {
			ctx.AbortWithStatus(http.StatusInternalServerError)
		}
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
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "invalid relay settings or controller"})
		return
	}

	ctx.JSON(http.StatusOK, wiring)
}

func updateWiring(ctx *gin.Context) {
	id, err := strconv.ParseInt(ctx.Param("id"), 10, 64)
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "invalid device id"})
		return
	}

	var update WiringUpdate
	if err := ctx.ShouldBindJSON(&update); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "invalid relay settings or controller"})
		return
	}

	wiring, err := UpdateWiring(ctx.Request.Context(), id, update)
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "invalid relay settings or controller"})
		return
	}
	ctx.JSON(http.StatusOK, wiring)
}
