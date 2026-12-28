package tunnel

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"
	"time"

	"tailscale.com/tailcfg"
)

func BenchmarkPerf20261229bDefaultDERPRegionProber_Local(b *testing.B) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	u, err := url.Parse(srv.URL)
	if err != nil {
		b.Fatal(err)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		b.Fatal(err)
	}
	reg := &tailcfg.DERPRegion{
		RegionID:   1,
		RegionCode: "tok",
		Nodes: []*tailcfg.DERPNode{
			{
				HostName:         u.Hostname(),
				DERPPort:         port,
				InsecureForTests: true,
			},
		},
	}
	ctx := context.Background()
	b.ReportAllocs()
	for b.Loop() {
		if _, err := defaultDERPRegionProber(ctx, reg); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPerf20261229bSelectDERPRegion_24(b *testing.B) {
	dm := &tailcfg.DERPMap{Regions: make(map[tailcfg.DERPRegionID]*tailcfg.DERPRegion, 24)}
	rtts := make(map[tailcfg.DERPRegionID]time.Duration, 24)
	for i := 1; i <= 24; i++ {
		rid := tailcfg.DERPRegionID(i)
		dm.Regions[rid] = &tailcfg.DERPRegion{
			RegionID:   rid,
			RegionCode: "r" + strconv.Itoa(i),
			Nodes:      []*tailcfg.DERPNode{{HostName: "derp.example.com"}},
		}
		rtts[rid] = time.Duration(10+i*5) * time.Millisecond
	}
	persisted := dm.Regions[5]
	b.ReportAllocs()
	for b.Loop() {
		_, _, _ = selectDERPRegion(dm, persisted, rtts)
	}
}
