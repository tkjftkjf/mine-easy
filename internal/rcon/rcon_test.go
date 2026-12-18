package rcon

import (
	"context"
	"encoding/binary"
	"io"
	"net"
	"testing"
)

// fakeServer speaks just enough RCON: it checks the password and answers commands from replies.
func fakeServer(t *testing.T, password string, replies map[string]string) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		for {
			id, typ, body, err := readPacket(conn)
			if err != nil {
				return
			}
			switch typ {
			case typeAuth:
				writePacket(conn, 0, typeResponse, "") // Empty response first, as Minecraft does.
				if body == password {
					writePacket(conn, id, typeCommand, "")
				} else {
					writePacket(conn, -1, typeCommand, "")
				}
			case typeCommand:
				writePacket(conn, id, typeResponse, replies[body])
			}
		}
	}()
	return ln.Addr().String()
}

func readPacket(r io.Reader) (int32, int32, string, error) {
	var size [4]byte
	if _, err := io.ReadFull(r, size[:]); err != nil {
		return 0, 0, "", err
	}
	buf := make([]byte, binary.LittleEndian.Uint32(size[:]))
	if _, err := io.ReadFull(r, buf); err != nil {
		return 0, 0, "", err
	}
	return int32(binary.LittleEndian.Uint32(buf[0:])), int32(binary.LittleEndian.Uint32(buf[4:])), string(buf[8 : len(buf)-2]), nil
}

func writePacket(w io.Writer, id, typ int32, body string) {
	buf := make([]byte, 4+4+4+len(body)+2)
	binary.LittleEndian.PutUint32(buf[0:], uint32(len(buf)-4))
	binary.LittleEndian.PutUint32(buf[4:], uint32(id))
	binary.LittleEndian.PutUint32(buf[8:], uint32(typ))
	copy(buf[12:], body)
	w.Write(buf)
}

func TestExecuteAfterAuth(t *testing.T) {
	addr := fakeServer(t, "secret", map[string]string{"whitelist list": "There are no whitelisted players"})
	c, err := Dial(context.Background(), addr, "secret")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	got, err := c.Execute(context.Background(), "whitelist list")
	if err != nil || got != "There are no whitelisted players" {
		t.Fatalf("Execute = %q, %v", got, err)
	}
	// Commands keep the connection usable, with fresh packet IDs.
	if got, err := c.Execute(context.Background(), "whitelist list"); err != nil || got == "" {
		t.Fatalf("second Execute = %q, %v", got, err)
	}
}

func TestDialRejectsWrongPassword(t *testing.T) {
	addr := fakeServer(t, "secret", nil)
	if _, err := Dial(context.Background(), addr, "wrong"); err != ErrAuth {
		t.Fatalf("Dial error = %v, want ErrAuth", err)
	}
}
