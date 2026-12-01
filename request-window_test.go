package torrent

import (
	peerWire "github.com/anacrolix/torrent/internal/peer-wire"
	pp "github.com/anacrolix/torrent/peer_protocol"
	"testing"
	"time"
)

func TestAdaptiveRequestWindow(t *testing.T) {
	config := DefaultRequestPipelineConfig()
	config.MinRequests = 2
	config.MaxRequests = 10
	config.QueueTime = 2 * 1e9
	for _, tc := range []struct {
		name string
		rate float64
		want int
	}{
		{"no rate", 0, 2},
		{"small", 32 << 10, 4},
		{"large", 10 << 20, 10},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := adaptiveRequestWindow(tc.rate, 16<<10, config); got != tc.want {
				t.Fatalf("window = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestRequestPipelineFeatureOffPreservesPeakWindow(t *testing.T) {
	pc := &PeerConn{
		cl: &Client{config: &ClientConfig{
			RequestPipeline: DefaultRequestPipelineConfig(),
		}},
	}
	pc.PeerMaxRequests = 100
	pc.peakRequests = 4
	if got := pc.nominalMaxRequests(); got != 8 {
		t.Fatalf("feature-off window = %d", got)
	}
}

func TestRequestPipelineRefillWatermark(t *testing.T) {
	pc := &PeerConn{cl: &Client{config: &ClientConfig{RequestPipeline: RequestPipelineConfig{Enabled: true, MaxRequests: 64}}},
		wireState: new(peerWire.State), adaptiveRequestWindow: 64, PeerMaxRequests: 100}
	for i := 0; i < 64; i++ {
		pc.wireState.SentRequest(Request{Index: pp.Integer(i)})
	}
	if pc.isLowOnRequests() {
		t.Fatal("full window needs refill")
	}
	for i := 0; i < 32; i++ {
		pc.wireState.RecvReject(Request{Index: pp.Integer(i)})
	}
	if pc.isLowOnRequests() {
		t.Fatal("half-full window refilled prematurely")
	}
	pc.wireState.RecvReject(Request{Index: 32})
	if !pc.isLowOnRequests() {
		t.Fatal("pipeline waited for the entire queue to drain")
	}
	pc.requestSnubbed = true
	if pc.isLowOnRequests() {
		t.Fatal("snubbed peer refilled beyond its probe window")
	}
	pc.requestSnubbed = false
	pc.cl.config.RequestPipeline.Enabled = false
	if pc.isLowOnRequests() {
		t.Fatal("disabled pipeline changed legacy refill policy")
	}
}

func TestAdaptiveRequestWindowShrink(t *testing.T) {
	pc := &PeerConn{
		cl: &Client{config: &ClientConfig{
			RequestPipeline: RequestPipelineConfig{
				Enabled:     true,
				MinRequests: 2,
				MaxRequests: 32,
			},
		}},
		t: &Torrent{},
	}
	pc.PeerMaxRequests = 100
	pc.adaptiveRequestWindow = 20
	pc.shrinkAdaptiveRequestWindow()
	if got := pc.nominalMaxRequests(); got != 15 {
		t.Fatalf("shrunk window = %d", got)
	}
}

func TestAdaptiveRequestWindowUploadIntegration(t *testing.T) {
	config := DefaultRequestPipelineConfig()
	config.Enabled = true
	config.MinRequests = 2
	config.MaxRequests = 16
	config.QueueTime = 100 * time.Millisecond
	result := runSwarmScenario(t, swarmScenario{
		Name:                   "adaptive-window",
		Profile:                swarmProfileSynthetic,
		Seeds:                  1,
		Leechers:               1,
		PieceLength:            32 << 10,
		Pieces:                 8,
		DropCompletedPeerConns: false,
		RequestPipeline:        config,
		Timeout:                10 * time.Second,
	})
	if !result.RequestPipelineEnabled || len(result.CompletionSeconds) != 1 {
		t.Fatalf("adaptive request transfer incomplete: %+v", result)
	}
}
