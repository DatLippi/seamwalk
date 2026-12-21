package discovery

import "testing"

func TestParseAvahi(t *testing.T) {
	out := "+;eth0;IPv4;machine-b;_seamwalk._tcp;local\n" +
		"=;eth0;IPv4;machine-b;_seamwalk._tcp;local;machine-b.local;192.0.2.20;4244;\n" +
		"=;wlan0;IPv4;machine-b;_seamwalk._tcp;local;machine-b.local;192.0.2.20;4244;\n" +
		"=;eth0;IPv4;any\\032machine;_seamwalk._tcp;local;x.local;192.0.2.30;4244;\n" +
		"=;eth0;IPv4;printer;_ipp._tcp;local;d.local;192.0.2.40;631;\n"
	got := ParseAvahi(out)
	if len(got) != 2 || got[0].Name != "any machine" || got[1].Addr != "192.0.2.20" || got[1].PairPort != 4244 {
		t.Fatalf("%+v", got)
	}
}

func TestParseTailscale(t *testing.T) {
	data := []byte(`{"Self":{"HostName":"me"},"Peer":{
	 "k1":{"HostName":"Machine-B","TailscaleIPs":["fd7a:115c::1","100.64.0.2"],"Online":true,"OS":"linux"},
	 "k2":{"HostName":"phone","TailscaleIPs":["100.64.0.3"],"Online":true,"OS":"android"},
	 "k3":{"HostName":"machine-c","TailscaleIPs":["100.64.0.4"],"Online":false,"OS":"linux"}}}`)
	got, err := ParseTailscale(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Name != "machine-b" || got[0].Addr != "100.64.0.2" || got[1].Online {
		t.Fatalf("%+v", got)
	}
}

func TestFilterAndBestAddress(t *testing.T) {
	out := `=;docker0;IPv4;b;_seamwalk._tcp;local;b.local;172.17.0.1;4244;
=;eth0;IPv6;b;_seamwalk._tcp;local;b.local;fe80::1;4244;
=;lo;IPv4;b;_seamwalk._tcp;local;b.local;127.0.0.1;4244;
=;tailscale0;IPv4;b;_seamwalk._tcp;local;b.local;100.64.0.2;4244;
=;eth0;IPv4;b;_seamwalk._tcp;local;b.local;192.168.1.20;4244;
`
	got := ParseAvahi(out)
	for _, f := range got {
		if f.Addr == "172.17.0.1" || f.Addr == "fe80::1" || f.Addr == "127.0.0.1" {
			t.Fatalf("unusable address stays: %v", f)
		}
	}
	best := BestPerName(got)
	if len(best) != 1 || best[0].Addr != "192.168.1.20" {
		t.Fatalf("best address: %+v", best)
	}
}

// Anyone sets names on the network: they arrive without control characters, otherwise a device on the network could
// control the terminal or the notification of whoever searches for machines.
func TestFoundNamesAreCleaned(t *testing.T) {
	got := ParseAvahi("=;eth0;IPv4;b\x1b[2Jse\u202eb;_seamwalk._tcp;local;x.local;192.0.2.30;4244;\n")
	if len(got) != 1 || got[0].Name != "b[2Jseb" {
		t.Fatalf("mDNS: %+v", got)
	}
	ts, err := ParseTailscale([]byte(`{"Peer":{"k":{"HostName":"b\u001b[2Jse","TailscaleIPs":["100.64.0.2"],"OS":"linux"}}}`))
	if err != nil || len(ts) != 1 || ts[0].Name != "b[2jse" {
		t.Fatalf("Tailscale: %+v %v", ts, err)
	}
}
