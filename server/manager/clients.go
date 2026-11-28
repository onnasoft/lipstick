package manager

import (
	"net"
	"sync/atomic"
	"time"
)

// ClientInfo describes one tunnel client connected to this server.
type ClientInfo struct {
	ID          uint64    `json:"id" example:"3"`
	Address     string    `json:"address" example:"203.0.113.7:51422"`
	IP          string    `json:"ip" example:"203.0.113.7"`
	ConnectedAt time.Time `json:"connectedAt"`
}

// hostOf returns the host part of an address, without the port. An address without a port is
// returned as it is.
func hostOf(addr string) string {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	return host
}

// clientIDs numbers the tunnel clients of this server, so an admin can name one to disconnect.
var clientIDs atomic.Uint64

// nextClientID returns an ID no other client of this server has.
func nextClientID() uint64 { return clientIDs.Add(1) }

// kickRequest asks the hub loop to close one client's connection.
type kickRequest struct {
	id    uint64
	reply chan bool
}

// clientList runs in the hub loop, the only goroutine that reads the hub's maps.
func (hub *NetworkHub) clientList() []ClientInfo {
	list := make([]ClientInfo, 0, len(hub.ProxyNotificationConns))
	for conn := range hub.ProxyNotificationConns {
		address := conn.conn.RemoteAddr().String()
		list = append(list, ClientInfo{
			ID:          conn.ID,
			Address:     address,
			IP:          hostOf(address),
			ConnectedAt: conn.ConnectedAt,
		})
	}
	return list
}

// kick runs in the hub loop. It closes the connection of client id. The hub then sees the
// client leave, the same way it sees a client that drops its own connection.
func (hub *NetworkHub) kick(id uint64) bool {
	for conn := range hub.ProxyNotificationConns {
		if conn.ID == id {
			conn.conn.Close()
			return true
		}
	}
	return false
}

// ConnectedClients lists the tunnel clients of domain connected to this server. ok is false
// when the hub did not answer within timeout. A domain with no hub has no clients.
func (m *Manager) ConnectedClients(domain string, timeout time.Duration) (clients []ClientInfo, ok bool) {
	value, found := m.hubs.Load(domain)
	if !found {
		return []ClientInfo{}, true
	}
	hub := value.(*NetworkHub)
	reply := make(chan []ClientInfo, 1)
	select {
	case hub.clientsReq <- reply:
	case <-hub.done:
		return []ClientInfo{}, true
	case <-time.After(timeout):
		return nil, false
	}
	select {
	case list := <-reply:
		return list, true
	case <-time.After(timeout):
		return nil, false
	}
}

// DisconnectClient closes the connection of client id of domain, if that client is connected
// to this server. The client reconnects on its own unless the domain refuses it. It returns
// false when no such client is connected here.
func (m *Manager) DisconnectClient(domain string, id uint64, timeout time.Duration) bool {
	value, found := m.hubs.Load(domain)
	if !found {
		return false
	}
	hub := value.(*NetworkHub)
	reply := make(chan bool, 1)
	select {
	case hub.kickReq <- kickRequest{id: id, reply: reply}:
	case <-hub.done:
		return false
	case <-time.After(timeout):
		return false
	}
	select {
	case ok := <-reply:
		return ok
	case <-time.After(timeout):
		return false
	}
}
