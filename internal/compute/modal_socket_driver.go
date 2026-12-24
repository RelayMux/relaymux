package compute

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
)

const maxTaskFrame = 2 << 20

var errTaskNotDispatched = errors.New("compute task was not dispatched")

func (m *ModalDriver) exchangeSocket(ctx context.Context, data []byte) ([]byte, error) {
	if len(data) > maxTaskFrame {
		return nil, fmt.Errorf("%w: request exceeds %d bytes", errTaskNotDispatched, maxTaskFrame)
	}
	var dialer net.Dialer
	c, err := dialer.DialContext(ctx, "unix", m.cfg.SocketPath)
	if err != nil {
		return nil, fmt.Errorf("%w: launcher unavailable: %w", errTaskNotDispatched, err)
	}
	defer c.Close()
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer stop()
	if t, ok := ctx.Deadline(); ok {
		if err := c.SetDeadline(t); err != nil {
			return nil, err
		}
	}
	var size [4]byte
	binary.BigEndian.PutUint32(size[:], uint32(len(data)))
	if _, err = c.Write(size[:]); err != nil {
		return nil, err
	}
	if _, err = c.Write(data); err != nil {
		return nil, err
	}
	if _, err = io.ReadFull(c, size[:]); err != nil {
		return nil, fmt.Errorf("lost launcher reply: %w", err)
	}
	n := binary.BigEndian.Uint32(size[:])
	if n == 0 || n > maxTaskFrame {
		return nil, fmt.Errorf("invalid launcher frame size %d", n)
	}
	body := make([]byte, n)
	_, err = io.ReadFull(c, body)
	return body, err
}
