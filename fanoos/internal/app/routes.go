package app

import (
	assistanttools "github.com/amir1848/fanoos/internal/app/assistant/tools"
	"github.com/amir1848/fanoos/internal/app/auth"
	"github.com/amir1848/fanoos/internal/app/device"
	"github.com/amir1848/fanoos/internal/app/deviceconfig"
	"github.com/amir1848/fanoos/internal/app/devicelink"
	"github.com/amir1848/fanoos/internal/app/environment"
	"github.com/amir1848/fanoos/internal/app/patoken"
	"github.com/amir1848/fanoos/internal/app/role"
	"github.com/amir1848/fanoos/internal/app/roleresource"
	"github.com/amir1848/fanoos/internal/app/tuya"
	"github.com/amir1848/fanoos/internal/app/userrole"
	"github.com/amir1848/fanoos/internal/app/users"
	"github.com/gin-gonic/gin"
)

func RegisterRoutes(r *gin.RouterGroup) {
	auth.RegisterRoutes(r)

	// Config uses the registered chip ID for LAN testing.
	deviceconfig.RegisterPublicRoutes(r)

	protected := r.Group("")
	protected.Use(auth.AuthMiddleware())

	patoken.RegisterRoutes(protected)
	auth.RegisterProtectedRoutes(protected)
	role.RegisterRoutes(protected)
	roleresource.RegisterRoutes(protected)
	users.RegisterRoutes(protected)
	userrole.RegisterRoutes(protected)
	environment.RegisterRoutes(protected)
	device.RegisterRoutes(protected)
	tuya.RegisterRoutes(protected.Group("/tuya", auth.RequireResource(environment.ResourceManage)))
	devicelink.RegisterRoutes(protected)
	deviceconfig.RegisterProtectedRoutes(protected)
	assistanttools.RegisterRoutes(protected)
}

func RegisterDataviews(r *gin.RouterGroup) {
	protected := r.Group("")
	protected.Use(auth.AuthMiddleware())

	role.RegisterDataviews(protected)
	roleresource.RegisterDataviews(protected)
	users.RegisterDataviews(protected)
	environment.RegisterDataviews(protected)
	device.RegisterDataviews(protected)
	devicelink.RegisterDataviews(protected)
}
