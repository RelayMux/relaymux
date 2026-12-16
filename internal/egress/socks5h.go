package egress

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"strconv"
	"time"
)

// dialSOCKS5h establishes a pure-Go RFC 1928 SOCKS5h tunnel, always sending domain names
// as ATYP=0x03 so DNS resolution executes strictly on the remote proxy node.
func dialSOCKS5h(ctx context.Context, proxy ProxyInfo, targetAddr string, timeout time.Duration) (net.Conn, error) {
	targetHost, targetPortStr, err := net.SplitHostPort(targetAddr)
	if err != nil {
		return nil, newBlockedError("proxy_invalid_target", "invalid SOCKS5h target address", 400, false, err, proxy.Secrets...)
	}
	targetPort, err := strconv.Atoi(targetPortStr)
	if err != nil || targetPort < 1 || targetPort > 65535 {
		return nil, newBlockedError("proxy_invalid_target", "invalid SOCKS5h target port", 400, false, err, proxy.Secrets...)
	}

	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	dialer := &net.Dialer{Timeout: timeout, KeepAlive: 30 * time.Second}
	proxyAddr := net.JoinHostPort(proxy.Host, strconv.Itoa(proxy.Port))
	conn, err := dialer.DialContext(ctx, "tcp", proxyAddr)
	if err != nil {
		return nil, newBlockedError("proxy_unreachable", fmt.Sprintf("unable to connect to SOCKS5h proxy %s: %v", proxy.MaskedURL, err), 503, true, err, proxy.Secrets...)
	}

	deadline := time.Now().Add(timeout)
	if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}
	_ = conn.SetDeadline(deadline)

	if err := socks5hHandshake(conn, proxy, targetHost, uint16(targetPort)); err != nil {
		_ = conn.Close()
		return nil, err
	}
	_ = conn.SetDeadline(time.Time{})
	return conn, nil
}

func socks5hHandshake(conn net.Conn, proxy ProxyInfo, targetHost string, targetPort uint16) error {
	methods := []byte{0x05, 0x01, 0x00}
	if proxy.HasAuth {
		methods = []byte{0x05, 0x02, 0x00, 0x02}
	}
	if _, err := conn.Write(methods); err != nil {
		return newBlockedError("socks5_handshake_failed", fmt.Sprintf("SOCKS5h greeting write failed (%s): %v", proxy.MaskedURL, err), 503, true, err, proxy.Secrets...)
	}

	var greet [2]byte
	if _, err := io.ReadFull(conn, greet[:]); err != nil {
		return newBlockedError("socks5_handshake_failed", fmt.Sprintf("SOCKS5h greeting read failed (%s): %v", proxy.MaskedURL, err), 503, true, err, proxy.Secrets...)
	}
	if greet[0] != 0x05 {
		return newBlockedError("socks5_protocol_error", fmt.Sprintf("unexpected SOCKS version from %s", proxy.MaskedURL), 503, true, nil, proxy.Secrets...)
	}

	switch greet[1] {
	case 0x00:
		// No authentication required.
	case 0x02:
		if !proxy.HasAuth {
			return newBlockedError("proxy_auth_failed", fmt.Sprintf("SOCKS5h proxy %s requires authentication", proxy.MaskedURL), 503, false, nil, proxy.Secrets...)
		}
		if len(proxy.Username) > 255 || len(proxy.Password) > 255 {
			return newBlockedError("proxy_invalid_url", "SOCKS5h credentials exceed 255-byte limit", 400, false, nil, proxy.Secrets...)
		}
		buf := make([]byte, 0, 3+len(proxy.Username)+len(proxy.Password))
		buf = append(buf, 0x01, byte(len(proxy.Username)))
		buf = append(buf, proxy.Username...)
		buf = append(buf, byte(len(proxy.Password)))
		buf = append(buf, proxy.Password...)
		if _, err := conn.Write(buf); err != nil {
			return newBlockedError("proxy_auth_failed", fmt.Sprintf("SOCKS5h auth write failed (%s): %v", proxy.MaskedURL, err), 503, false, err, proxy.Secrets...)
		}
		var authResp [2]byte
		if _, err := io.ReadFull(conn, authResp[:]); err != nil {
			return newBlockedError("proxy_auth_failed", fmt.Sprintf("SOCKS5h auth read failed (%s): %v", proxy.MaskedURL, err), 503, false, err, proxy.Secrets...)
		}
		if authResp[1] != 0x00 {
			return newBlockedError("proxy_auth_failed", fmt.Sprintf("SOCKS5h proxy %s rejected credentials", proxy.MaskedURL), 503, false, nil, proxy.Secrets...)
		}
	default:
		return newBlockedError("proxy_auth_failed", fmt.Sprintf("SOCKS5h proxy %s rejected auth methods", proxy.MaskedURL), 503, false, nil, proxy.Secrets...)
	}

	req := make([]byte, 0, 7+len(targetHost))
	req = append(req, 0x05, 0x01, 0x00)
	if ip := net.ParseIP(targetHost); ip != nil {
		if v4 := ip.To4(); v4 != nil {
			req = append(req, 0x01)
			req = append(req, v4...)
		} else {
			req = append(req, 0x04)
			req = append(req, ip.To16()...)
		}
	} else {
		if len(targetHost) == 0 || len(targetHost) > 255 {
			return newBlockedError("proxy_invalid_target", "invalid SOCKS5h target hostname length", 400, false, nil)
		}
		req = append(req, 0x03, byte(len(targetHost)))
		req = append(req, targetHost...)
	}
	var portBytes [2]byte
	binary.BigEndian.PutUint16(portBytes[:], targetPort)
	req = append(req, portBytes[:]...)

	if _, err := conn.Write(req); err != nil {
		return newBlockedError("socks5_connect_failed", fmt.Sprintf("SOCKS5h connect write failed (%s): %v", proxy.MaskedURL, err), 503, true, err, proxy.Secrets...)
	}

	var head [4]byte
	if _, err := io.ReadFull(conn, head[:]); err != nil {
		return newBlockedError("socks5_connect_failed", fmt.Sprintf("SOCKS5h connect read failed (%s): %v", proxy.MaskedURL, err), 503, true, err, proxy.Secrets...)
	}
	if head[0] != 0x05 || head[1] != 0x00 {
		return newBlockedError("socks5_connect_failed", fmt.Sprintf("SOCKS5h proxy %s connect rejected (rep=0x%02x)", proxy.MaskedURL, head[1]), 503, true, nil, proxy.Secrets...)
	}

	var skip int
	switch head[3] {
	case 0x01:
		skip = 4 + 2
	case 0x04:
		skip = 16 + 2
	case 0x03:
		var l [1]byte
		if _, err := io.ReadFull(conn, l[:]); err != nil {
			return newBlockedError("socks5_protocol_error", "SOCKS5h failed reading bound domain length", 503, true, err, proxy.Secrets...)
		}
		skip = int(l[0]) + 2
	default:
		return newBlockedError("socks5_protocol_error", "SOCKS5h unknown bound address type", 503, true, nil, proxy.Secrets...)
	}
	if _, err := io.CopyN(io.Discard, conn, int64(skip)); err != nil {
		return newBlockedError("socks5_protocol_error", "SOCKS5h failed reading bound address", 503, true, err, proxy.Secrets...)
	}
	return nil
}
