package onlinesource

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/nianzhibai/91/backend/internal/netpolicy"
)

type relayResolver interface {
	LookupNetIP(context.Context, string, string) ([]netip.Addr, error)
}

type relayNetworkPolicy struct {
	resolver relayResolver
	dial     func(context.Context, string, string) (net.Conn, error)
}

func newRelayNetworkPolicy() *relayNetworkPolicy {
	dialer := &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}
	return &relayNetworkPolicy{resolver: net.DefaultResolver, dial: dialer.DialContext}
}

func validateRelayURL(u *url.URL) error {
	if u == nil || !u.IsAbs() || u.Opaque != "" || (u.Scheme != "http" && u.Scheme != "https") ||
		u.User != nil || strings.TrimSpace(u.Hostname()) == "" || len(u.String()) > 8192 {
		return errors.New("在线源返回的播放地址无效")
	}
	if port := u.Port(); port != "" {
		number, err := strconv.Atoi(port)
		if err != nil || number < 1 || number > 65535 {
			return errors.New("在线源返回的播放端口无效")
		}
	}
	if ip, err := netip.ParseAddr(u.Hostname()); err == nil && !netpolicy.IsPublicRemoteIP(ip.Unmap()) {
		return errors.New("在线源播放地址指向非公网主机")
	}
	return nil
}

func (p *relayNetworkPolicy) publicIPs(ctx context.Context, host string) ([]netip.Addr, error) {
	if ip, err := netip.ParseAddr(host); err == nil {
		ip = ip.Unmap()
		if !netpolicy.IsPublicRemoteIP(ip) {
			return nil, errors.New("在线源播放地址指向非公网主机")
		}
		return []netip.Addr{ip}, nil
	}
	resolveCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	ips, err := p.resolver.LookupNetIP(resolveCtx, "ip", host)
	if err != nil || len(ips) == 0 {
		return nil, errors.New("在线源播放域名解析失败")
	}
	for i, ip := range ips {
		ips[i] = ip.Unmap()
		if !netpolicy.IsPublicRemoteIP(ips[i]) {
			return nil, errors.New("在线源播放域名包含非公网地址")
		}
	}
	return ips, nil
}

func (p *relayNetworkPolicy) validate(ctx context.Context, u *url.URL) error {
	if err := validateRelayURL(u); err != nil {
		return err
	}
	_, err := p.publicIPs(ctx, u.Hostname())
	return err
}

func (p *relayNetworkPolicy) dialPublic(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, errors.New("在线源播放拨号地址无效")
	}
	ips, err := p.publicIPs(ctx, host)
	if err != nil {
		return nil, err
	}
	var lastErr error
	for _, ip := range ips {
		conn, err := p.dial(ctx, network, net.JoinHostPort(ip.String(), port))
		if err == nil {
			return conn, nil
		}
		lastErr = err
	}
	if lastErr != nil {
		return nil, errors.New("在线源播放上游连接失败")
	}
	return nil, errors.New("在线源播放域名解析失败")
}
