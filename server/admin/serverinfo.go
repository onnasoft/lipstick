package admin

import (
	"net/http"
	"runtime"
	"time"

	"github.com/gin-gonic/gin"
)

// SetServerInfo records the release version and the start time the server information shows.
func (a *Admin) SetServerInfo(version string, started time.Time) {
	a.version = version
	a.started = started
}

// SetConnectInfo records the tunnel host and the public port clients connect to. The panel and the
// console use them to write the commands a client needs.
func (a *Admin) SetConnectInfo(tunnelHost string, publicPort int) {
	a.connect = ConnectInfo{TunnelHost: tunnelHost, Port: publicPort}
}

// serverInfoView is what the panel shows about this process.
type serverInfoView struct {
	Version       string    `json:"version" example:"v0.1.0"`
	StartedAt     time.Time `json:"startedAt"`
	UptimeSeconds int64     `json:"uptimeSeconds" example:"3600"`
	GoVersion     string    `json:"goVersion" example:"go1.26.0"`
	TunnelHost    string    `json:"tunnelHost" example:"lipstick.example.com"`
	PublicPort    int       `json:"publicPort" example:"5050"`
}

// @Summary Server information
// @Description The release version this binary was built from, when the process started, how long it has been running, and the Go version it was built with. "dev" means a build made without a release version. Read-only; needs a session.
// @Tags server
// @Security BearerAuth
// @Produce json
// @Success 200 {object} serverInfoView
// @Failure 401 {object} errorResponse "Missing, expired or invalid session. Error: 'Unauthorized'"
// @Router /server [get]
func (r *router) serverInfo(c *gin.Context) {
	if !r.authorized(c) {
		return
	}
	version := r.admin.version
	if version == "" {
		version = "dev"
	}
	c.JSON(http.StatusOK, serverInfoView{
		Version:       version,
		StartedAt:     r.admin.started,
		UptimeSeconds: int64(time.Since(r.admin.started).Seconds()),
		GoVersion:     runtime.Version(),
		TunnelHost:    r.admin.connect.TunnelHost,
		PublicPort:    r.admin.connect.Port,
	})
}

// @Summary Close all my sessions
// @Description Ends every session of the signed-in account, on every device, including this one. The session cookie is cleared. Changes made with the panel's cookie need the X-Lipstick-CSRF header.
// @Tags account
// @Security BearerAuth
// @Produce json
// @Success 200 {object} statusResponse
// @Failure 401 {object} errorResponse "Missing, expired or invalid session. Error: 'Unauthorized'"
// @Failure 403 {object} errorResponse "The X-Lipstick-CSRF header is missing"
// @Failure 500 {object} errorResponse "The sessions could not be ended. Error: 'Unable to end the sessions'"
// @Router /account/sessions/revoke-all [post]
func (r *router) revokeOwnSessions(c *gin.Context) {
	if !r.authorized(c) {
		return
	}
	if err := r.admin.store.RevokeAllSessions(c.GetString("adminUser")); err != nil {
		c.JSON(http.StatusInternalServerError, errorResponse{Error: "Unable to end the sessions"})
		return
	}
	clearSessionCookie(c)
	c.JSON(http.StatusOK, statusResponse{Status: "ok"})
}
