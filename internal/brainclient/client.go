// Package brainclient is a minimal mTLS gRPC client for Brain's
// InternalAuthService, used to redeem short-lived registry credential
// references.
package brainclient

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net"
	"os"
	"strings"
	"time"

	v1 "github.com/Aegis-AI-Organizations/aegis-ai-worker-deployer/internal/brainclient/aegis/v2"
	"google.golang.org/grpc"
	"google.golang.org/grpc/backoff"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/keepalive"
)

type Client struct {
	conn    *grpc.ClientConn
	service v1.InternalAuthServiceClient
}

// TLSConfig holds the paths to the certificates for mTLS.
type TLSConfig struct {
	Enable     bool
	CAPath     string
	CertPath   string
	KeyPath    string
	ServerName string
}

// dnsTarget forces grpc's dns resolver for hostnames so a restarted backend
// with a new IP is picked up. IP literals and explicit schemes are untouched.
func dnsTarget(addr string) string {
	if strings.Contains(addr, "://") {
		return addr
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil || net.ParseIP(host) != nil {
		return addr
	}
	return "dns:///" + addr
}

func NewClient(addr string, conf TLSConfig) (*Client, error) {
	if !conf.Enable {
		return nil, fmt.Errorf("mTLS is required for Brain gRPC connections")
	}

	creds, err := loadTLSCredentials(conf)
	if err != nil {
		return nil, fmt.Errorf("failed to load TLS credentials: %w", err)
	}

	opts := []grpc.DialOption{
		grpc.WithTransportCredentials(creds),
		grpc.WithKeepaliveParams(keepalive.ClientParameters{
			Time:    60 * time.Second,
			Timeout: 20 * time.Second,
		}),
		grpc.WithDefaultCallOptions(
			grpc.MaxCallSendMsgSize(50*1024*1024),
			grpc.MaxCallRecvMsgSize(50*1024*1024),
		),
		grpc.WithConnectParams(grpc.ConnectParams{
			Backoff: backoff.Config{
				BaseDelay:  1 * time.Second,
				Multiplier: 1.6,
				Jitter:     0.2,
				MaxDelay:   10 * time.Second,
			},
			MinConnectTimeout: 5 * time.Second,
		}),
	}

	conn, err := grpc.NewClient(dnsTarget(addr), opts...)
	if err != nil {
		return nil, err
	}
	return &Client{conn: conn, service: v1.NewInternalAuthServiceClient(conn)}, nil
}

func loadTLSCredentials(conf TLSConfig) (credentials.TransportCredentials, error) {
	pemServerCA, err := os.ReadFile(conf.CAPath)
	if err != nil {
		return nil, err
	}
	certPool := x509.NewCertPool()
	if !certPool.AppendCertsFromPEM(pemServerCA) {
		return nil, fmt.Errorf("failed to add server CA's certificate")
	}
	clientCert, err := tls.LoadX509KeyPair(conf.CertPath, conf.KeyPath)
	if err != nil {
		return nil, err
	}
	tlsConfig := &tls.Config{
		Certificates: []tls.Certificate{clientCert},
		RootCAs:      certPool,
	}
	if conf.ServerName != "" {
		tlsConfig.ServerName = conf.ServerName
	}
	return credentials.NewTLS(tlsConfig), nil
}

// Close releases the underlying connection.
func (c *Client) Close() error {
	if c == nil || c.conn == nil {
		return nil
	}
	return c.conn.Close()
}

func (c *Client) RedeemRegistryCredential(ctx context.Context, ref string) (host, username, password string, found bool, err error) {
	if c == nil || c.service == nil {
		return "", "", "", false, fmt.Errorf("brain internal auth service not initialized")
	}
	resp, err := c.service.RedeemRegistryCredential(ctx, &v1.RedeemRegistryCredentialRequest{Ref: ref})
	if err != nil {
		return "", "", "", false, err
	}
	return resp.Host, resp.Username, resp.Password, resp.Found, nil
}
