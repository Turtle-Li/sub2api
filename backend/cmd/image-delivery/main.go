package main

import (
	"context"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/signal"
	"path"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/shanghaidelivery"
)

// Only public virtual-hosted storage origins, never arbitrary relay destinations.
var storageHost = regexp.MustCompile(`^[a-z0-9.-]+\.(cos\.[a-z]{2}-[a-z0-9-]+\.myqcloud\.com|s3([.-][a-z]{2}(-gov)?-[a-z]+-[0-9]+)?\.amazonaws\.com(\.cn)?)$`)

func validCOSHost(host string) bool {
	return shanghaidelivery.ValidFetchHost(host) && storageHost.MatchString(host) && !strings.Contains(host, "-internal")
}

func main() {
	listen, err := netip.ParseAddr(os.Getenv("IMAGE_DELIVERY_LOCAL_TAILNET_IP"))
	if err != nil || !shanghaidelivery.IsTailnetIP(listen) {
		log.Fatal("invalid local Tailnet address")
	}
	controller, err := netip.ParseAddr(os.Getenv("IMAGE_DELIVERY_AWS_TAILNET_IP"))
	if err != nil || !shanghaidelivery.IsTailnetIP(controller) || controller == listen {
		log.Fatal("invalid AWS Tailnet address")
	}
	ingress := os.Getenv("IMAGE_DELIVERY_INGRESS_URL")
	if ingress != "" {
		u, parseErr := url.Parse(ingress)
		if parseErr != nil || u.Scheme != "https" || !strings.HasSuffix(u.Hostname(), ".ts.net") || u.Port() != shanghaidelivery.IngressPort ||
			u.Path != "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
			log.Fatal("invalid private Mini upload origin")
		}
	}
	host := os.Getenv("IMAGE_DELIVERY_COS_HOST")
	prefix := os.Getenv("IMAGE_DELIVERY_COS_PREFIX")
	if !validCOSHost(host) ||
		prefix == "" || strings.HasPrefix(prefix, "/") || prefix == "." || strings.Contains(prefix, "..") || prefix != path.Clean(prefix) {
		log.Fatal("invalid Shanghai COS host or prefix")
	}
	root := os.Getenv("STATE_DIRECTORY")
	if root == "" || !path.IsAbs(root) || strings.Contains(root, ":") {
		log.Fatal("missing private systemd state directory")
	}
	base, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		log.Fatal("default HTTP transport is not *http.Transport")
	}
	transport := base.Clone()
	transport.Proxy = nil
	transport.DisableCompression = true
	transport.DialContext = (&net.Dialer{Timeout: 4 * time.Second}).DialContext
	transport.TLSHandshakeTimeout = 4 * time.Second
	transport.ResponseHeaderTimeout = 12 * time.Second
	fetchSet, fetchEnabled, err := shanghaidelivery.ParseFetchEnabled(os.Getenv("IMAGE_DELIVERY_FETCH_ENABLED"))
	if err != nil {
		log.Fatal("invalid video fetch enabled flag")
	}
	hosts, err := shanghaidelivery.ParseFetchAllowedHosts(os.Getenv("IMAGE_DELIVERY_FETCH_ALLOWED_HOSTS"))
	if err != nil {
		log.Fatal("invalid video fetch host list")
	}
	if fetchSet && !fetchEnabled {
		hosts = nil
	}
	transfer := &shanghaidelivery.Server{Root: root, Controller: controller, IngressURL: ingress, COSHost: host, ObjectPrefix: prefix,
		FetchEnabled: fetchEnabled, FetchAllowedHosts: hosts, FetchHTTP: shanghaidelivery.NewFetchHTTP(),
		HTTP: &http.Client{Transport: transport, Timeout: shanghaidelivery.PutTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	control := server(net.JoinHostPort(listen.String(), shanghaidelivery.ControlPort), transfer.Control())
	servers := []*http.Server{control}
	if ingress != "" {
		servers = append(servers, server("127.0.0.1:18487", transfer.Ingress()))
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go transfer.ReapFetchObjects(ctx)
	go transfer.ReapImageSlots(ctx)
	fail := make(chan error, len(servers))
	for _, srv := range servers {
		ln, err := net.Listen("tcp4", srv.Addr)
		if err != nil {
			log.Fatal("delivery listener could not be opened")
		}
		go func() { fail <- srv.Serve(ln) }()
	}
	fmt.Println("Shanghai image delivery ready")
	select {
	case <-ctx.Done():
	case <-fail:
		log.Fatal("delivery listener stopped unexpectedly")
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	for _, srv := range servers {
		_ = srv.Shutdown(shutdown)
	}
}

func server(addr string, handler http.Handler) *http.Server {
	return &http.Server{Addr: addr, Handler: handler, MaxHeaderBytes: 16 << 10,
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 180 * time.Second, WriteTimeout: 300 * time.Second,
		IdleTimeout: 15 * time.Second, ErrorLog: log.New(io.Discard, "", 0)}
}
