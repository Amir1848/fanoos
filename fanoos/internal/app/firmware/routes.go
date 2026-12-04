package firmware

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

// RegisterPublicRoutes mounts the source-serving endpoint outside the auth
// middleware: the sketch is generic open-source code with no secrets, so
// installers can grab it without logging in.
func RegisterPublicRoutes(r *gin.RouterGroup) {
	r.GET("/firmware/source", getSource)
}

func getSource(ctx *gin.Context) {
	src, err := GetSource()
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	ctx.JSON(http.StatusOK, src)
}
