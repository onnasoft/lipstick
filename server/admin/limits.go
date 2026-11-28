package admin

import (
	"net/http"

	"github.com/OnnaSoft/lipstick/server/limits"
	"github.com/gin-gonic/gin"
)

// LimitsSource gives the server-wide limit settings in effect. The manager implements it.
type LimitsSource interface {
	Limits() limits.Settings
}

// SetLimitsSource sets where the admin API reads the server-wide limits from.
func (a *Admin) SetLimitsSource(s LimitsSource) {
	a.limits = s
}

// limitsView is the server-wide limits: what applies to every domain unless a domain sets its own.
// A value of 0 means unlimited, except visitorIdleSeconds, where 0 is the default.
type limitsView struct {
	VisitorIPRate                 float64 `json:"visitorIpRate"`
	VisitorIPBurst                int     `json:"visitorIpBurst"`
	DomainRate                    float64 `json:"domainRate"`
	DomainBurst                   int     `json:"domainBurst"`
	ConnectionsPerIP              int     `json:"connectionsPerIp"`
	ConnectionsPerDomain          int     `json:"connectionsPerDomain"`
	DomainBandwidthBytesPerSecond int64   `json:"domainBandwidthBytesPerSecond"`
	DomainMonthlyQuotaBytes       int64   `json:"domainMonthlyQuotaBytes"`
	VisitorIdleSeconds            int     `json:"visitorIdleSeconds"`
}

// @Summary The server-wide limits
// @Description The limits that apply to every domain unless a domain sets its own: connection rates and open connections per address and per domain, the default bandwidth and monthly quota, and the idle timeout of visitor connections.
// @Tags system
// @Security BearerAuth
// @Produce json
// @Success 200 {object} limitsView
// @Failure 401 {object} errorResponse "Missing, expired or invalid session token. Error: 'Unauthorized'"
// @Router /limits [get]
func (r *router) getLimits(c *gin.Context) {
	if r.admin.limits == nil {
		c.JSON(http.StatusOK, limitsView{})
		return
	}
	s := r.admin.limits.Limits()
	c.JSON(http.StatusOK, limitsView{
		VisitorIPRate:                 s.VisitorIPRate,
		VisitorIPBurst:                s.VisitorIPBurst,
		DomainRate:                    s.DomainRate,
		DomainBurst:                   s.DomainBurst,
		ConnectionsPerIP:              s.ConnsPerIP,
		ConnectionsPerDomain:          s.ConnsPerDomain,
		DomainBandwidthBytesPerSecond: s.DomainBandwidth,
		DomainMonthlyQuotaBytes:       s.DomainMonthlyQuota,
		VisitorIdleSeconds:            s.VisitorIdleSeconds,
	})
}
