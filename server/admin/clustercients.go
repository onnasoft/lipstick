package admin

import (
	"net/http"
	"time"

	"github.com/OnnaSoft/lipstick/server/manager"
	"github.com/gin-gonic/gin"
)

// SetClusterClients sets the function that lists the clients of a domain on every server of the
// cluster, and this server's name in it. Without it the panel shows this server's clients only.
func (a *Admin) SetClusterClients(fn func(domain string) ([]manager.ClusterClient, error), localNode string) {
	a.clusterClients = fn
	a.localNode = localNode
}

// clusterClientView is one client, with the server it is connected to.
type clusterClientView struct {
	Node        string    `json:"node" example:"server-a:5050"`
	ID          uint64    `json:"id" example:"3"`
	Address     string    `json:"address" example:"203.0.113.7:51422"`
	IP          string    `json:"ip" example:"203.0.113.7"`
	ConnectedAt time.Time `json:"connectedAt"`
	// Local is true for a client connected to this server, the only ones this server can disconnect.
	Local bool `json:"local"`
}

// clusterClientsView is the clients of a domain across the cluster. Clustered is false on a
// single server, where the list is this server's clients only.
type clusterClientsView struct {
	Clustered bool                `json:"clustered"`
	Clients   []clusterClientView `json:"clients"`
}

// @Summary The clients of a domain across the cluster
// @Description Every tunnel client of the domain, on every server that reported recently, with the server it is connected to. "local" marks the clients of this server. A server that stops reporting drops out within about 20 seconds. Read-only: a client is disconnected on the server it is connected to.
// @Tags domains
// @Security BearerAuth
// @Produce json
// @Param domainName path string true "Domain name"
// @Success 200 {object} clusterClientsView
// @Failure 401 {object} errorResponse "Missing, expired or invalid session token. Error: 'Unauthorized'"
// @Failure 404 {object} errorResponse "The domain does not exist. Error: 'Domain not found'"
// @Failure 503 {object} errorResponse "The clients of the cluster could not be read"
// @Router /domains/{domainName}/clients/cluster [get]
func (r *router) listClusterClients(c *gin.Context) {
	if !r.authorized(c) {
		return
	}
	domainName := c.Param("domainName")
	if _, err := r.admin.authManager.GetDomain(domainName); err != nil {
		writeLookupError(c, err)
		return
	}
	if r.admin.clusterClients == nil {
		c.JSON(http.StatusOK, clusterClientsView{Clustered: false, Clients: []clusterClientView{}})
		return
	}
	rows, err := r.admin.clusterClients(domainName)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, errorResponse{Error: "The clients of the cluster could not be read"})
		return
	}
	out := make([]clusterClientView, 0, len(rows))
	for _, row := range rows {
		out = append(out, clusterClientView{
			Node: row.Node, ID: row.ID, Address: row.Address, IP: row.IP,
			ConnectedAt: row.ConnectedAt, Local: row.Node == r.admin.localNode,
		})
	}
	c.JSON(http.StatusOK, clusterClientsView{Clustered: true, Clients: out})
}
