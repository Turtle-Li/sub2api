package attachment_gateway

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestForbiddenRemoteIPSpecialPurposeRanges(t *testing.T) {
	forbidden := []string{
		// Previously covered by net.IP helpers.
		"127.0.0.1", "10.0.0.1", "172.16.0.1", "192.168.1.1", "169.254.169.254",
		"0.0.0.0", "224.0.0.1", "::1", "::", "fe80::1", "fc00::1", "fd00:ec2::254", "ff02::1",
		"::ffff:10.0.0.1", "::ffff:127.0.0.1",
		// Shared address space: Tailscale and cloud metadata services.
		"100.64.0.1", "100.100.100.200", "100.127.255.254", "::ffff:100.64.0.1",
		// Other IPv4 special-purpose ranges.
		"0.1.2.3", "192.0.0.8", "192.0.2.10", "192.88.99.1", "198.18.0.1", "198.19.255.255",
		"198.51.100.7", "203.0.113.9", "240.0.0.1", "255.255.255.255",
		// IPv6 forms that can carry or reach an internal IPv4 address.
		"64:ff9b::a9fe:a9fe", "64:ff9b::a00:1", "64:ff9b::6440:1", "64:ff9b:1::a00:1",
		"2002:a00:1::1", "2001:0:4136:e378::1", "::10.0.0.1", "100::1", "2001:db8::1", "fec0::1",
	}
	for _, raw := range forbidden {
		ip := net.ParseIP(raw)
		require.NotNil(t, ip, raw)
		require.True(t, forbiddenRemoteIP(ip), raw)
	}

	allowed := []string{
		"8.8.8.8", "1.1.1.1", "100.63.255.255", "100.128.0.1", "198.17.255.255", "198.20.0.1",
		"2606:4700::1111", "2a00:1450:4001::200e", "::ffff:8.8.8.8",
		// DNS64 synthesis of a public IPv4 address stays reachable.
		"64:ff9b::808:808",
	}
	for _, raw := range allowed {
		ip := net.ParseIP(raw)
		require.NotNil(t, ip, raw)
		require.False(t, forbiddenRemoteIP(ip), raw)
	}

	require.True(t, forbiddenRemoteIP(nil))
	require.True(t, forbiddenRemoteIP(net.IP{1, 2, 3}))
}

func TestRemoteImageURLRejectsSharedAndTranslatedAddresses(t *testing.T) {
	for _, raw := range []string{
		"https://100.64.0.1/a.png",
		"https://100.100.100.200/latest/meta-data",
		"https://[64:ff9b::a9fe:a9fe]/a.png",
		"https://[2002:a00:1::1]/a.png",
		"https://[::ffff:100.64.0.1]/a.png",
	} {
		require.False(t, isRemoteImageURL(raw), raw)
	}
	require.True(t, isRemoteImageURL("https://8.8.8.8/a.png"))
}

func TestSafeRemoteDialRefusesForbiddenLiteralWithoutConnecting(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	for _, address := range []string{"100.64.0.1:443", "[64:ff9b::a00:1]:443", "198.18.0.1:443"} {
		conn, err := safeRemoteDialContext(ctx, "tcp", address)
		require.Nil(t, conn, address)
		require.ErrorContains(t, err, "forbidden address", address)
	}
}
