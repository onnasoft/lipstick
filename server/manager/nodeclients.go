package manager

import (
	"errors"
	"time"

	"github.com/OnnaSoft/lipstick/server/db"
	"gorm.io/gorm"
)

// ClusterClient is a tunnel client as another server of the cluster reported it.
type ClusterClient struct {
	Node        string    `json:"node" example:"server-a:5051"`
	Domain      string    `json:"domain" example:"robot.example.com"`
	ID          uint64    `json:"id" example:"3"`
	Address     string    `json:"address" example:"203.0.113.7:51422"`
	IP          string    `json:"ip" example:"203.0.113.7"`
	ConnectedAt time.Time `json:"connectedAt"`
}

// PublishNodeClients replaces the clients this server publishes with its current ones. An empty
// list removes them, so the others stop listing this server at once.
func PublishNodeClients(conn *gorm.DB, nodeID string, rows []db.NodeClient, now time.Time) error {
	return conn.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("node_id = ?", nodeID).Delete(&db.NodeClient{}).Error; err != nil {
			return err
		}
		if len(rows) == 0 {
			return nil
		}
		for i := range rows {
			rows[i].NodeID = nodeID
			rows[i].UpdatedAt = now
		}
		return tx.Create(&rows).Error
	})
}

// ReadClusterClients returns the clients of one domain (all domains when empty) on every server
// that reported recently. A silent server's clients drop out after NodeStatusFreshness.
func ReadClusterClients(conn *gorm.DB, domain string, now time.Time) ([]ClusterClient, error) {
	var rows []db.NodeClient
	q := conn.Where("updated_at >= ?", now.Add(-NodeStatusFreshness))
	if domain != "" {
		q = q.Where("domain = ?", domain)
	}
	if err := q.Order("domain, node_id, client_id").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]ClusterClient, 0, len(rows))
	for _, r := range rows {
		out = append(out, ClusterClient{
			Node: r.NodeID, Domain: r.Domain, ID: r.ClientID,
			Address: r.Address, IP: r.IP, ConnectedAt: r.ConnectedAt,
		})
	}
	return out, nil
}

// ClusterClients lists the clients of a domain across the cluster, from the database the status is
// published to. It needs StartNodeStatus to have run.
func (m *Manager) ClusterClients(domain string) ([]ClusterClient, error) {
	if m.statusDB == nil {
		return nil, errNoStatusDatabase
	}
	return ReadClusterClients(m.statusDB, domain, time.Now())
}

var errNoStatusDatabase = errors.New("the cluster status is not published")

// localClientRows lists the clients of every hub of this server, ready to publish.
func (m *Manager) localClientRows(now time.Time) []db.NodeClient {
	var names []string
	m.hubs.Range(func(key, _ any) bool {
		names = append(names, key.(string))
		return true
	})
	var rows []db.NodeClient
	for _, name := range names {
		list, ok := m.ConnectedClients(name, time.Second)
		if !ok {
			continue
		}
		for _, c := range list {
			rows = append(rows, db.NodeClient{
				Domain: name, ClientID: c.ID, Address: c.Address, IP: c.IP, ConnectedAt: c.ConnectedAt,
			})
		}
	}
	return rows
}
