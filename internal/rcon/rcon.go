// Package rcon is a minimal Source RCON client, the protocol Minecraft exposes on port 25575.
package rcon

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"time"
)

const (
	typeResponse = 0
	typeCommand  = 2 // Also the auth response type from the server.
	typeAuth     = 3
	authID       = 1
	// maxPacket bounds reads from a misbehaving peer; Minecraft replies stay well below it.
	maxPacket = 1 << 16
	// timeout bounds each exchange when the context has no deadline.
	timeout = 10 * time.Second
)

var ErrAuth = errors.New("rcon authentication failed")

// Conn is not safe for concurrent use.
type Conn struct {
	conn   net.Conn
	nextID int32
	ctx    context.Context
}

// Dial connects and authenticates. The context deadline, if any, bounds every exchange on the connection.
func Dial(ctx context.Context, addr, password string) (*Conn, error) {
	d := net.Dialer{Timeout: timeout}
	nc, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	c := &Conn{conn: nc, nextID: authID + 1, ctx: ctx}
	if err := c.auth(password); err != nil {
		nc.Close()
		return nil, err
	}
	return c, nil
}

func (c *Conn) Close() error { return c.conn.Close() }

// Execute sends one command and returns the server's reply text.
func (c *Conn) Execute(ctx context.Context, command string) (string, error) {
	c.ctx = ctx
	id := c.nextID
	c.nextID++
	if err := c.write(id, typeCommand, command); err != nil {
		return "", err
	}
	for {
		replyID, _, body, err := c.read()
		if err != nil {
			return "", err
		}
		if replyID == id {
			return body, nil
		}
	}
}

func (c *Conn) auth(password string) error {
	if err := c.write(authID, typeAuth, password); err != nil {
		return err
	}
	for {
		id, typ, _, err := c.read()
		if err != nil {
			return err
		}
		// The server sends an empty response packet before the auth response.
		if typ != typeCommand {
			continue
		}
		if id == -1 {
			return ErrAuth
		}
		if id == authID {
			return nil
		}
	}
}

func (c *Conn) deadline() error {
	d, ok := c.ctx.Deadline()
	if !ok {
		d = time.Now().Add(timeout)
	}
	return c.conn.SetDeadline(d)
}

// write frames a packet: size, id, type, body and two null bytes; size counts everything after itself.
func (c *Conn) write(id, typ int32, body string) error {
	size := 4 + 4 + len(body) + 2
	buf := make([]byte, 4+size)
	binary.LittleEndian.PutUint32(buf[0:], uint32(size))
	binary.LittleEndian.PutUint32(buf[4:], uint32(id))
	binary.LittleEndian.PutUint32(buf[8:], uint32(typ))
	copy(buf[12:], body)
	if err := c.deadline(); err != nil {
		return err
	}
	_, err := c.conn.Write(buf)
	return err
}

func (c *Conn) read() (id, typ int32, body string, err error) {
	if err := c.deadline(); err != nil {
		return 0, 0, "", err
	}
	var header [4]byte
	if _, err := io.ReadFull(c.conn, header[:]); err != nil {
		return 0, 0, "", err
	}
	size := int(binary.LittleEndian.Uint32(header[:]))
	if size < 10 || size > maxPacket {
		return 0, 0, "", errors.New("rcon: malformed packet")
	}
	buf := make([]byte, size)
	if _, err := io.ReadFull(c.conn, buf); err != nil {
		return 0, 0, "", err
	}
	id = int32(binary.LittleEndian.Uint32(buf[0:]))
	typ = int32(binary.LittleEndian.Uint32(buf[4:]))
	return id, typ, string(buf[8 : size-2]), nil
}
