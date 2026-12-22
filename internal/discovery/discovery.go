// Package discovery finds other seamwalk machines: in the home network via mDNS (Avahi, service _seamwalk._tcp), in
// Tailscale mode from `tailscale status --json`. An address by hand always works; that does not need this package.
package discovery

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/datlippi/seamwalk/internal/ui"
)

// Service is the mDNS service name.
const Service = "_seamwalk._tcp"

// Found is a machine that was found.
type Found struct {
	Name     string
	Addr     string
	PairPort int // 0 when unknown (Tailscale)
	Source   string
	Online   bool
}

// ParseAvahi reads `avahi-browse -rpt _seamwalk._tcp`. Resolved lines start with "=" and have the fields interface,
// protocol, name, type, domain, host, address, port, TXT.
func ParseAvahi(out string) []Found {
	seen := map[string]bool{}
	var res []Found
	for _, line := range strings.Split(out, "\n") {
		f := strings.Split(line, ";")
		if len(f) < 9 || f[0] != "=" || f[4] != Service {
			continue
		}
		if !usableAddr(f[7]) || virtualIface(f[1]) {
			continue
		}
		port, _ := strconv.Atoi(f[8])
		name := ui.Clean(unescapeAvahi(f[3])) // anyone on the network sets mDNS names
		key := name + "|" + f[7]
		if seen[key] {
			continue
		}
		seen[key] = true
		res = append(res, Found{Name: name, Addr: f[7], PairPort: port, Source: "mdns", Online: true})
	}
	sort.Slice(res, func(i, j int) bool { return res[i].Name < res[j].Name })
	return res
}

// usableAddr leaves out addresses one cannot pair with: loopback, unspecified and link-local IPv6 addresses (not
// dialable without naming the interface).
func usableAddr(a string) bool {
	ip := net.ParseIP(a)
	if ip == nil {
		return a != ""
	}
	return !ip.IsLoopback() && !ip.IsUnspecified() && !ip.IsLinkLocalUnicast()
}

// virtualIface recognizes interfaces that exist only on the own machine (Docker, virtual bridges).
func virtualIface(name string) bool {
	for _, p := range []string{"docker", "br-", "veth", "virbr", "lo"} {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// BestPerName keeps the best address per machine: private LAN addresses before other IPv4, those before IPv6; the
// order of the machines stays.
func BestPerName(found []Found) []Found {
	rank := func(a string) int {
		ip := net.ParseIP(a)
		switch {
		case ip == nil:
			return 3
		case ip.To4() != nil && (ip.To4()[0] == 192 && ip.To4()[1] == 168 || ip.To4()[0] == 10):
			return 0
		case ip.To4() != nil:
			return 1
		}
		return 2
	}
	var out []Found
	idx := map[string]int{}
	for _, f := range found {
		i, ok := idx[f.Name]
		if !ok {
			idx[f.Name] = len(out)
			out = append(out, f)
		} else if rank(f.Addr) < rank(out[i].Addr) {
			out[i] = f
		}
	}
	return out
}

// Avahi encodes special characters as \DDD (decimal).
func unescapeAvahi(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+4 <= len(s) {
			if n, err := strconv.Atoi(s[i+1 : i+4]); err == nil && n < 256 {
				b.WriteByte(byte(n))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// ParseTailscale reads `tailscale status --json` and returns the devices of the tailnet (without this one).
func ParseTailscale(data []byte) ([]Found, error) {
	var st struct {
		Peer map[string]struct {
			HostName     string
			DNSName      string
			TailscaleIPs []string
			Online       bool
			OS           string
		}
	}
	if err := json.Unmarshal(data, &st); err != nil {
		return nil, fmt.Errorf("tailscale status unreadable: %w", err)
	}
	var res []Found
	for _, p := range st.Peer {
		if len(p.TailscaleIPs) == 0 || (p.OS != "" && p.OS != "linux") {
			continue
		}
		addr := p.TailscaleIPs[0]
		for _, ip := range p.TailscaleIPs {
			if !strings.Contains(ip, ":") {
				addr = ip
				break
			}
		}
		res = append(res, Found{Name: ui.Clean(strings.ToLower(p.HostName)), Addr: addr, Source: "tailscale", Online: p.Online})
	}
	sort.Slice(res, func(i, j int) bool { return res[i].Name < res[j].Name })
	return res, nil
}

// Browse searches in the chosen network mode.
func Browse(ctx context.Context, mode string) ([]Found, error) {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	if mode == "tailscale" {
		out, err := exec.CommandContext(ctx, "tailscale", "status", "--json").Output()
		if err != nil {
			return nil, fmt.Errorf("tailscale status: %w", err)
		}
		return ParseTailscale(out)
	}
	if _, err := exec.LookPath("avahi-browse"); err != nil {
		return nil, errors.New("avahi-browse is missing – install Avahi or give the address by hand")
	}
	out, err := exec.CommandContext(ctx, "avahi-browse", "-rpt", Service).Output()
	if err != nil && len(out) == 0 {
		return nil, fmt.Errorf("avahi-browse: %w (is avahi-daemon running?)", err)
	}
	return ParseAvahi(string(out)), nil
}

// Publish announces this machine via mDNS while ctx runs (LAN mode only). Without Avahi it returns an error;
// seamwalk runs anyway, and the address is then given by hand.
func Publish(ctx context.Context, name string, pairPort int) error {
	if _, err := exec.LookPath("avahi-publish"); err != nil {
		return errors.New("avahi-publish is missing – other machines find this one only by its address")
	}
	cmd := exec.CommandContext(ctx, "avahi-publish", "-s", name, Service, strconv.Itoa(pairPort))
	stderr, _ := cmd.StderrPipe()
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() {
		sc := bufio.NewScanner(stderr)
		for sc.Scan() {
		}
	}()
	return cmd.Wait()
}
