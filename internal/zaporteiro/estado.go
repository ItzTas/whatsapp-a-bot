package zaporteiro

import (
	"sync"
	"time"
)

type connection struct {
	mu sync.Mutex
	up chan struct{}
}

func newConnection() *connection {
	up := make(chan struct{})
	close(up)
	return &connection{up: up}
}

func (c *connection) set(connected bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if connected == isClosed(c.up) {
		return
	}
	if connected {
		close(c.up)
		return
	}
	c.up = make(chan struct{})
}

func (c *connection) current() <-chan struct{} {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.up
}

func isClosed(up <-chan struct{}) bool {
	select {
	case <-up:
		return true
	default:
		return false
	}
}

func (c *Client) SetConnected(connected bool) {
	c.connection.set(connected)
}

func (c *Client) IsLoggedIn() bool {
	return isClosed(c.connection.current())
}

func (c *Client) WaitForConnection(timeout time.Duration) bool {
	select {
	case <-c.connection.current():
		return true
	case <-time.After(timeout):
		return false
	}
}
