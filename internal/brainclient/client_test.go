package brainclient

import (
	"context"
	"strings"
	"testing"
)

func TestNewClientRequiresMTLS(t *testing.T) {
	if _, err := NewClient("brain:50051", TLSConfig{}); err == nil || !strings.Contains(err.Error(), "mTLS is required") {
		t.Fatalf("expected mTLS-required error, got %v", err)
	}
}

func TestUnavailableClientRedeemFails(t *testing.T) {
	var c *Client
	if _, _, _, _, err := c.RedeemRegistryCredential(context.Background(), "x"); err == nil {
		t.Fatal("expected error from uninitialized client")
	}
}

func TestDNSTarget(t *testing.T) {
	cases := map[string]string{
		"brain:50051":    "dns:///brain:50051",
		"10.0.0.1:50051": "10.0.0.1:50051",
		"dns:///x:1":     "dns:///x:1",
		"nohostport":     "nohostport",
	}
	for in, want := range cases {
		if got := dnsTarget(in); got != want {
			t.Errorf("dnsTarget(%q)=%q want %q", in, got, want)
		}
	}
}
