package proxycheck

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
)

// upgradeTLS wraps an established TCP connection to the proxy in TLS. This is
// only used for https:// proxies, where the CONNECT request itself travels
// encrypted.
func upgradeTLS(ctx context.Context, conn net.Conn, serverName string) (net.Conn, error) {
	tlsConn := tls.Client(conn, &tls.Config{
		ServerName: serverName,
		MinVersion: tls.VersionTLS12,
	})
	if err := tlsConn.HandshakeContext(ctx); err != nil {
		return nil, fmt.Errorf("TLS: %w", err)
	}
	return tlsConn, nil
}
