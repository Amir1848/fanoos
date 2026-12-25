package tuya

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"time"

	"github.com/gin-gonic/gin"
)

func RegisterRoutes(r *gin.RouterGroup) {
	r.POST("/login", login)
	r.POST("/devices", poll)
}

// Keep the user code and QR token out of Fanoos URLs and access logs.
func authorize(c *gin.Context, polling bool) (envelope, bool) {
	c.Header("Cache-Control", "no-store")
	var in struct {
		Code  string `binding:"required,alphanum,max=64"`
		Token string `binding:"max=512"`
	}
	if c.ContentType() != "application/json" || c.ShouldBindJSON(&in) != nil || polling && (in.Token == "" || in.Token == "." || in.Token == "..") {
		c.JSON(400, gin.H{"error": "Invalid login details"})
		return envelope{}, false
	}
	target, method := loginURL, "POST"
	q := url.Values{"clientid": {clientID}, "usercode": {in.Code}}
	if polling {
		target += "/" + url.PathEscape(in.Token)
		method = "GET"
	} else {
		q.Set("schema", "haauthorize")
	}
	req, err := http.NewRequestWithContext(c.Request.Context(), method, target+"?"+q.Encode(), nil)
	if err == nil {
		if res, e := request(req); e == nil {
			return res, true
		}
	}
	c.JSON(502, gin.H{"error": "Tuya unavailable"})
	return envelope{}, false
}

func login(c *gin.Context) {
	res, ok := authorize(c, false)
	if !ok {
		return
	}
	var result struct{ QRCode string }
	if !res.Success || json.Unmarshal(res.Result, &result) != nil || result.QRCode == "" {
		c.JSON(422, gin.H{"error": "Unable to start login"})
		return
	}
	c.JSON(200, gin.H{"token": result.QRCode})
}

func poll(c *gin.Context) {
	res, ok := authorize(c, true)
	if !ok {
		return
	}
	if !res.Success {
		c.JSON(202, gin.H{"pending": true})
		return
	}
	var s session
	ctx, cancel := context.WithTimeout(c.Request.Context(), 40*time.Second)
	defer cancel()
	if json.Unmarshal(res.Result, &s) == nil {
		if devices, err := s.devices(ctx); err == nil {
			c.JSON(200, gin.H{"devices": devices})
			return
		}
	}
	c.JSON(502, gin.H{"error": "Unable to read Tuya devices"})
}
