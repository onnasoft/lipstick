package admin

import (
	"net/http"
	"strconv"

	"github.com/OnnaSoft/lipstick/server/manager"
	"github.com/gin-gonic/gin"
)

// @Summary List the clients of a domain on this server
// @Description The tunnel clients of the domain that are connected to this server, each with its ID, address and the time it connected. Each server lists only its own clients; a client connected to another server of the cluster is not listed here.
// @Tags domains
// @Security BearerAuth
// @Produce json
// @Param domainName path string true "Domain name"
// @Success 200 {array} manager.ClientInfo
// @Failure 404 {object} errorResponse "The domain does not exist. Error: 'Domain not found'"
// @Failure 503 {object} errorResponse "The clients could not be read in time. Error: 'The clients could not be read in time'"
// @Router /domains/{domainName}/clients [get]
func (r *router) listClients(c *gin.Context) {
	domainName := c.Param("domainName")
	if _, err := r.admin.authManager.GetDomain(domainName); err != nil {
		writeLookupError(c, err)
		return
	}
	if r.admin.clients == nil {
		c.JSON(http.StatusOK, []manager.ClientInfo{})
		return
	}
	list, ok := r.admin.clients.ConnectedClients(domainName, clientTimeout)
	if !ok {
		c.JSON(http.StatusServiceUnavailable, errorResponse{Error: "The clients could not be read in time"})
		return
	}
	c.JSON(http.StatusOK, list)
}

// @Summary Disconnect one client of a domain
// @Description Closes the connection of one tunnel client of the domain, as seen in the client list. The client sees the connection end and tries again; it is refused only if the domain is disabled or its key changed. Only a client connected to this server can be disconnected here.
// @Tags domains
// @Security BearerAuth
// @Produce json
// @Param domainName path string true "Domain name"
// @Param id path int true "Client ID from the client list"
// @Success 200 {object} statusResponse
// @Failure 400 {object} errorResponse "The client ID is not a number. Error: 'client id must be a number'"
// @Failure 401 {object} errorResponse "Missing, expired or invalid session token. Error: 'Unauthorized'"
// @Failure 404 {object} errorResponse "The domain does not exist, or the client is not connected to this server. Error: 'Domain not found' or 'Client not connected to this server'"
// @Failure 503 {object} errorResponse "The change was not made: the audit log is not available"
// @Router /domains/{domainName}/clients/{id}/disconnect [post]
func (r *router) disconnectClient(c *gin.Context) {
	if !r.authorized(c) {
		return
	}
	domainName := c.Param("domainName")
	if _, err := r.admin.authManager.GetDomain(domainName); err != nil {
		writeLookupError(c, err)
		return
	}
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, errorResponse{Error: "client id must be a number"})
		return
	}
	if r.admin.clients == nil || !r.admin.clients.DisconnectClient(domainName, id, clientTimeout) {
		c.JSON(http.StatusNotFound, errorResponse{Error: "Client not connected to this server"})
		return
	}
	c.JSON(http.StatusOK, statusResponse{Status: "ok"})
}
