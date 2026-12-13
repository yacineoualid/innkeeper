// SPDX-License-Identifier: AGPL-3.0-only

package setup

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strings"
	"time"

	setupv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/setup/v1"
)

// Resolver looks up DNS records; *net.Resolver is one.
type Resolver interface {
	LookupMX(ctx context.Context, name string) ([]*net.MX, error)
	LookupAddr(ctx context.Context, addr string) ([]string, error)
	LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error)
}

const (
	// mailProvider is the domain whose mail servers the port 25 check
	// tries: if they answer, most others do.
	mailProvider = "gmail.com"
	// mxTries is how many of its mail servers the check tries.
	mxTries = 2
	// checkTimeout bounds all the email checks together.
	checkTimeout = 20 * time.Second
	// dialTimeout bounds one connection, from dial to greeting.
	dialTimeout = 8 * time.Second
)

const (
	pass    = setupv1.CheckResult_CHECK_RESULT_PASS
	warning = setupv1.CheckResult_CHECK_RESULT_WARNING
	failure = setupv1.CheckResult_CHECK_RESULT_FAILURE
)

// emailChecks runs the email health checks for the answers' host name and
// addresses.
func (s *Service) emailChecks(ctx context.Context, a *setupv1.SetupAnswers, d *setupv1.DetectedServer) []*setupv1.Check {
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	checks := []*setupv1.Check{s.checkPort25(ctx)}
	hostname := a.GetIdentity().GetHostname()
	if hostname == "" {
		hostname = d.GetHostname()
	}
	addrs := publicAddresses(a, d)
	if len(addrs) == 0 {
		return append(checks, &setupv1.Check{
			Id:      "rdns",
			Result:  warning,
			Message: "There is no public address to check reverse DNS for.",
			Fix:     "Enter the server's public address in Server identity.",
		})
	}
	for _, ip := range addrs {
		checks = append(checks, s.checkReverseDNS(ctx, ip, hostname))
	}
	return checks
}

// checkPort25 opens port 25 on a large provider's mail servers, reads the
// greeting and quits.
func (s *Service) checkPort25(ctx context.Context) *setupv1.Check {
	c := &setupv1.Check{Id: "port25"}
	mx, err := s.cfg.Resolver.LookupMX(ctx, mailProvider)
	if err != nil || len(mx) == 0 {
		c.Result = warning
		c.Message = fmt.Sprintf("The mail servers of %s could not be looked up, so port 25 was not checked.", mailProvider)
		c.Fix = "Check that the server can resolve names (see /etc/resolv.conf), then check again."
		return c
	}
	var last error
	for _, m := range mx[:min(len(mx), mxTries)] {
		host := strings.TrimSuffix(m.Host, ".")
		greeting, err := s.greet(ctx, host)
		switch {
		case err != nil:
			last = err
			continue
		case strings.HasPrefix(greeting, "220"):
			c.Result = pass
			c.Message = fmt.Sprintf("Outbound port 25 is open: %s answered.", host)
		default:
			c.Result = warning
			c.Message = fmt.Sprintf("%s answered on port 25 but refused the connection: %q.", host, truncate(greeting, 120))
			c.Fix = "The server's address may be on a blocklist. Check it on a blocklist lookup site and ask for removal."
		}
		return c
	}
	c.Result = failure
	c.Message = fmt.Sprintf("Outbound port 25 seems blocked: %s's mail servers did not answer (%v).", mailProvider, last)
	c.Fix = "Many server providers block port 25 by default. Ask yours to open it, or plan to send mail through a relay."
	return c
}

// greet connects to host on port 25 and returns its greeting line.
func (s *Service) greet(ctx context.Context, host string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	conn, err := s.cfg.Dial(ctx, "tcp", net.JoinHostPort(host, "25"))
	if err != nil {
		return "", err
	}
	defer func() { _ = conn.Close() }()
	deadline, _ := ctx.Deadline()
	_ = conn.SetDeadline(deadline)
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil {
		return "", fmt.Errorf("no greeting: %w", err)
	}
	_, _ = conn.Write([]byte("QUIT\r\n"))
	return strings.TrimSpace(line), nil
}

// checkReverseDNS checks that ip has a reverse DNS name that points back
// to it, ideally the server's host name.
func (s *Service) checkReverseDNS(ctx context.Context, ip, hostname string) *setupv1.Check {
	c := &setupv1.Check{Id: "rdns-" + ip}
	want := hostname
	if want == "" {
		want = "the server's host name"
	}
	names, err := s.cfg.Resolver.LookupAddr(ctx, ip)
	if err != nil || len(names) == 0 {
		c.Result = failure
		c.Message = fmt.Sprintf("%s has no reverse DNS name.", ip)
		c.Fix = fmt.Sprintf("Ask your server provider to set the reverse DNS (PTR record) of %s to %s.", ip, want)
		return c
	}
	addr, _ := netip.ParseAddr(ip)
	var confirmed []string
	for _, n := range names {
		n = strings.ToLower(strings.TrimSuffix(n, "."))
		ips, err := s.cfg.Resolver.LookupIPAddr(ctx, n)
		if err != nil {
			continue
		}
		if slices.ContainsFunc(ips, func(a net.IPAddr) bool {
			got, ok := netip.AddrFromSlice(a.IP)
			return ok && got.Unmap() == addr
		}) {
			confirmed = append(confirmed, n)
		}
	}
	first := strings.ToLower(strings.TrimSuffix(names[0], "."))
	switch {
	case len(confirmed) == 0:
		c.Result = failure
		c.Message = fmt.Sprintf("%s has the reverse DNS name %s, but that name does not point back to %s.", ip, first, ip)
		c.Fix = fmt.Sprintf("Add a DNS record for %s that points to %s, or set the reverse DNS to %s.", first, ip, want)
	case hostname != "" && !slices.Contains(confirmed, hostname):
		c.Result = warning
		c.Message = fmt.Sprintf("%s has the reverse DNS name %s, not the host name %s.", ip, confirmed[0], hostname)
		c.Fix = fmt.Sprintf("Ask your server provider to set the reverse DNS of %s to %s.", ip, hostname)
	default:
		c.Result = pass
		c.Message = fmt.Sprintf("%s has the reverse DNS name %s, which points back to it.", ip, confirmed[0])
	}
	return c
}

func truncate(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
