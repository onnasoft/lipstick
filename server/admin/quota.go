package admin

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
)

// QuotaSource reports a domain's bytes used this calendar month and its monthly quota (0 means
// unlimited). The manager implements it.
type QuotaSource interface {
	MonthlyUsage(domain string) (used, quota int64, err error)
}

// SetQuotaSource sets the source of the monthly usage the admin panel shows.
func (a *Admin) SetQuotaSource(q QuotaSource) {
	a.quota = q
}

// quotaView is the monthly usage of a domain, as the panel shows it.
type quotaView struct {
	Month      string `json:"month" example:"2026-11"`
	UsedBytes  int64  `json:"usedBytes"`
	QuotaBytes int64  `json:"quotaBytes" example:"0"`
}

// @Summary The monthly traffic of a domain
// @Description Bytes the domain has used in the current calendar month, and its quota. quotaBytes is 0 when the domain has no quota.
// @Tags domains
// @Security BearerAuth
// @Produce json
// @Param domainName path string true "Domain name"
// @Success 200 {object} quotaView
// @Failure 401 {object} errorResponse "Missing, expired or invalid session token. Error: 'Unauthorized'"
// @Failure 404 {object} errorResponse "The domain does not exist. Error: 'Domain not found'"
// @Failure 503 {object} errorResponse "The usage could not be read. Error: 'The usage could not be read'"
// @Router /domains/{domainName}/quota [get]
func (r *router) getQuota(c *gin.Context) {
	domainName := c.Param("domainName")
	if _, err := r.admin.authManager.GetDomain(domainName); err != nil {
		writeLookupError(c, err)
		return
	}
	view := quotaView{Month: time.Now().Format("2006-01")}
	if r.admin.quota != nil {
		used, quota, err := r.admin.quota.MonthlyUsage(domainName)
		if err != nil {
			c.JSON(http.StatusServiceUnavailable, errorResponse{Error: "The usage could not be read"})
			return
		}
		view.UsedBytes, view.QuotaBytes = used, quota
	}
	c.JSON(http.StatusOK, view)
}
