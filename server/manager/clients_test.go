package manager

import (
	"bufio"
	"io"
	"net"
	"testing"
	"time"
)

// A connected client is listed with its ID and address, and disconnecting it closes its
// connection: the client on the other end sees it end.
func TestConnectedClientsAreListedAndDisconnected(t *testing.T) {
	const name = "app.example.com"
	m := &Manager{}
	hub := NewNetworkHub(name, nil, 1<<40)
	m.hubs.Store(name, hub)
	go hub.listen()
	defer hub.stop()

	serverSide, clientSide := net.Pipe()
	defer clientSide.Close()
	conn := &ProxyNotificationConn{
		Domain:                   name,
		AllowMultipleConnections: true,
		ID:                       nextClientID(),
		ConnectedAt:              time.Now(),
		conn:                     serverSide,
		ReadWriter:               bufio.NewReadWriter(bufio.NewReader(serverSide), bufio.NewWriter(serverSide)),
	}
	if !hub.registerClient(conn) {
		t.Fatal("client not registered")
	}

	list, ok := m.ConnectedClients(name, time.Second)
	if !ok || len(list) != 1 {
		t.Fatalf("listed %v (ok=%v), want one client", list, ok)
	}
	if list[0].ID != conn.ID || list[0].Address != serverSide.RemoteAddr().String() || list[0].ConnectedAt.IsZero() {
		t.Fatalf("client listed wrongly: %+v", list[0])
	}

	// An ID that is not connected here changes nothing.
	if m.DisconnectClient(name, conn.ID+1000, time.Second) {
		t.Fatal("disconnected a client that is not connected")
	}
	if list, _ := m.ConnectedClients(name, time.Second); len(list) != 1 {
		t.Fatalf("a wrong ID removed a client: %v", list)
	}

	if !m.DisconnectClient(name, conn.ID, time.Second) {
		t.Fatal("connected client not disconnected")
	}
	clientSide.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := clientSide.Read(make([]byte, 1)); err != io.EOF && err != io.ErrClosedPipe {
		t.Fatalf("client did not see the connection end: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		if list, _ := m.ConnectedClients(name, time.Second); len(list) == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("client still listed after disconnect")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// A domain with no hub has no clients, and nothing to disconnect.
func TestDomainWithoutHubHasNoClients(t *testing.T) {
	m := &Manager{}
	list, ok := m.ConnectedClients("nobody.example.com", time.Second)
	if !ok || len(list) != 0 {
		t.Fatalf("list %v ok=%v, want empty", list, ok)
	}
	if m.DisconnectClient("nobody.example.com", 1, time.Second) {
		t.Fatal("disconnected a client of a domain with no hub")
	}
}
