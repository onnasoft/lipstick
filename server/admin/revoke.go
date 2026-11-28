package admin

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

// @Summary Revoke a domain's client key
// @Description Removes the domain's key. Its client is disconnected and cannot connect again until a new key is set with a change of key. The domain, its visitors' settings and its traffic history are kept; while the key is revoked, visitors get 502.
// @Tags domains
// @Security BearerAuth
// @Produce json
// @Param domainName path string true "Domain name"
// @Success 200 {object} statusResponse
// @Failure 401 {object} errorResponse "Missing, expired or invalid session token. Error: 'Unauthorized'"
// @Failure 404 {object} errorResponse "The domain does not exist. Error: 'Domain not found'"
// @Failure 500 {object} errorResponse "The key could not be revoked. Error: 'Unable to update domain'"
// @Failure 503 {object} errorResponse "The change was not made: the audit log is not available"
// @Router /domains/{domainName}/key/revoke [post]
func (r *router) revokeKey(c *gin.Context) {
	if !r.authorized(c) {
		return
	}
	domainName := c.Param("domainName")
	record, err := r.admin.authManager.GetDomain(domainName)
	if err != nil {
		writeLookupError(c, err)
		return
	}
	// An empty key matches nothing: the manager refuses every client of the domain.
	record.ApiKey = ""
	if err := r.admin.authManager.UpdateDomain(record); err != nil {
		c.JSON(http.StatusInternalServerError, errorResponse{Error: "Unable to update domain"})
		return
	}
	r.admin.domainChanged(domainName)
	c.JSON(http.StatusOK, statusResponse{Status: "ok"})
}
