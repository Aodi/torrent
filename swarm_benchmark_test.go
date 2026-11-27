package torrent

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"testing"
	"time"

	"github.com/anacrolix/log"
	"golang.org/x/time/rate"

	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
)

const swarmResultEnv = "TORRENT_SWARM_RESULT_FILE"

type swarmScenario struct {
	Name                     string
	Seeds                    int
	Leechers                 int
	PieceLength              int64
	Pieces                   int
	LeecherPeerFanout        int
	SeedUploadBytesPerSecond int64
	LeecherUploadBytesPerSec int64
	LeecherDownloadBytesSec  int64
	Timeout                  time.Duration
}

type swarmResult struct {
	Scenario              string    `json:"scenario"`
	Seeds                 int       `json:"seeds"`
	Leechers              int       `json:"leechers"`
	PieceLength           int64     `json:"piece_length"`
	Pieces                int       `json:"pieces"`
	PayloadBytes          int64     `json:"payload_bytes"`
	T50Seconds            float64   `json:"t50_seconds"`
	T90Seconds            float64   `json:"t90_seconds"`
	T100Seconds           float64   `json:"t100_seconds"`
	CompletionSeconds     []float64 `json:"completion_seconds"`
	SeedUploadBytes       int64     `json:"seed_upload_bytes"`
	SwarmUploadBytes      int64     `json:"swarm_upload_bytes"`
	SwarmUploadRatio      float64   `json:"swarm_upload_ratio"`
	SeedUploadCapacityBps int64     `json:"seed_upload_capacity_bytes_per_second"`
	SeedUtilization       *float64  `json:"seed_utilization,omitempty"`
}

type swarmFixture struct {
	metaInfo    metainfo.MetaInfo
	seedDataDir string
	payloadSize int64
}

func (me swarmScenario) validate(tb testing.TB) {
	tb.Helper()
	switch {
	case me.Seeds < 1:
		tb.Fatal("swarm benchmark requires at least one seed")
	case me.Leechers < 1:
		tb.Fatal("swarm benchmark requires at least one leecher")
	case me.PieceLength <= 0 || me.Pieces <= 0:
		tb.Fatal("swarm benchmark requires a positive piece length and count")
	case me.Timeout <= 0:
		tb.Fatal("swarm benchmark requires a positive timeout")
	}
}

func newSwarmFixture(tb testing.TB, scenario swarmScenario) swarmFixture {
	tb.Helper()
	dataDir := tb.TempDir()
	filePath := filepath.Join(dataDir, "payload.bin")
	size := scenario.PieceLength * int64(scenario.Pieces)
	if err := writeSwarmPayload(filePath, size); err != nil {
		tb.Fatal(err)
	}
	info := metainfo.Info{PieceLength: scenario.PieceLength}
	if err := info.BuildFromFilePath(filePath); err != nil {
		tb.Fatal(err)
	}
	infoBytes, err := bencode.Marshal(info)
	if err != nil {
		tb.Fatal(err)
	}
	return swarmFixture{
		metaInfo:    metainfo.MetaInfo{InfoBytes: infoBytes},
		seedDataDir: dataDir,
		payloadSize: size,
	}
}

func writeSwarmPayload(path string, size int64) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	block := make([]byte, 64<<10)
	for i := range block {
		block[i] = byte(i*31 + i/7)
	}
	for remaining := size; remaining > 0; {
		n := min(int64(len(block)), remaining)
		if _, err := f.Write(block[:n]); err != nil {
			return fmt.Errorf("writing swarm payload: %w", err)
		}
		remaining -= n
	}
	return nil
}

func newSwarmClient(
	tb testing.TB,
	dataDir string,
	seed bool,
	uploadBytesPerSecond int64,
	downloadBytesPerSecond int64,
	maxPeers int,
) *Client {
	tb.Helper()
	cfg := TestingConfig(tb)
	cfg.DataDir = dataDir
	cfg.Seed = seed
	cfg.DisableUTP = true
	cfg.DisableIPv6 = true
	cfg.DisablePEX = true
	cfg.DisableTrackers = true
	cfg.NoDHT = true
	cfg.KeepAliveTimeout = time.Minute
	cfg.MaxAllocPeerRequestDataPerConn = 1 << 20
	cfg.EstablishedConnsPerTorrent = max(2, maxPeers)
	cfg.Logger.SetHandlers(log.DiscardHandler)
	if uploadBytesPerSecond > 0 {
		cfg.UploadRateLimiter = newSwarmRateLimiter(uploadBytesPerSecond)
	}
	if downloadBytesPerSecond > 0 {
		cfg.DownloadRateLimiter = newSwarmRateLimiter(downloadBytesPerSecond)
	}
	cl, err := NewClient(cfg)
	if err != nil {
		tb.Fatal(err)
	}
	return cl
}

func newSwarmRateLimiter(bytesPerSecond int64) *rate.Limiter {
	burst := max(int64(16<<10), min(bytesPerSecond, int64(1<<20)))
	return rate.NewLimiter(rate.Limit(bytesPerSecond), int(burst))
}

func addSwarmTorrent(tb testing.TB, cl *Client, fixture swarmFixture, seed bool) *Torrent {
	tb.Helper()
	t, _, err := cl.AddTorrentSpec(TorrentSpecFromMetaInfo(&fixture.metaInfo))
	if err != nil {
		tb.Fatal(err)
	}
	if seed {
		if err := t.VerifyDataContext(context.Background()); err != nil {
			tb.Fatal(err)
		}
		if !t.Seeding() {
			tb.Fatal("seed fixture did not complete verification")
		}
	} else {
		t.DownloadAll()
	}
	return t
}

func runSwarmScenario(tb testing.TB, scenario swarmScenario) swarmResult {
	tb.Helper()
	scenario.validate(tb)
	fixture := newSwarmFixture(tb, scenario)
	maxPeers := scenario.Seeds + scenario.Leechers
	clients := make([]*Client, 0, scenario.Seeds+scenario.Leechers)
	defer func() {
		for i := len(clients) - 1; i >= 0; i-- {
			clients[i].Close()
		}
	}()

	seeds := make([]*Torrent, 0, scenario.Seeds)
	for range scenario.Seeds {
		cl := newSwarmClient(tb, fixture.seedDataDir, true, scenario.SeedUploadBytesPerSecond, 0, maxPeers)
		clients = append(clients, cl)
		seeds = append(seeds, addSwarmTorrent(tb, cl, fixture, true))
	}
	leechers := make([]*Torrent, 0, scenario.Leechers)
	for range scenario.Leechers {
		cl := newSwarmClient(
			tb,
			tb.TempDir(),
			false,
			scenario.LeecherUploadBytesPerSec,
			scenario.LeecherDownloadBytesSec,
			maxPeers,
		)
		clients = append(clients, cl)
		leechers = append(leechers, addSwarmTorrent(tb, cl, fixture, false))
	}

	start := time.Now()
	for _, leecher := range leechers {
		for _, seed := range seeds {
			leecher.AddClientPeer(seed.cl)
		}
	}
	for i := range leechers {
		for d := 1; d <= scenario.LeecherPeerFanout && i+d < len(leechers); d++ {
			leechers[i].AddClientPeer(leechers[i+d].cl)
		}
	}
	completion := waitForSwarmCompletion(tb, leechers, scenario.Timeout)
	elapsed := time.Since(start)

	result := swarmResult{
		Scenario:              scenario.Name,
		Seeds:                 scenario.Seeds,
		Leechers:              scenario.Leechers,
		PieceLength:           scenario.PieceLength,
		Pieces:                scenario.Pieces,
		PayloadBytes:          fixture.payloadSize,
		T50Seconds:            percentileDuration(completion, 0.50).Seconds(),
		T90Seconds:            percentileDuration(completion, 0.90).Seconds(),
		T100Seconds:           completion[len(completion)-1].Seconds(),
		CompletionSeconds:     durationsToSeconds(completion),
		SeedUploadCapacityBps: scenario.SeedUploadBytesPerSecond * int64(scenario.Seeds),
	}
	for _, seed := range seeds {
		stats := seed.Stats()
		result.SeedUploadBytes += stats.BytesWrittenData.Int64()
	}
	result.SwarmUploadBytes = result.SeedUploadBytes
	for _, leecher := range leechers {
		stats := leecher.Stats()
		result.SwarmUploadBytes += stats.BytesWrittenData.Int64()
	}
	ideal := fixture.payloadSize * int64(scenario.Leechers)
	if ideal > 0 {
		result.SwarmUploadRatio = float64(result.SwarmUploadBytes) / float64(ideal)
	}
	if result.SeedUploadCapacityBps > 0 {
		utilization := float64(result.SeedUploadBytes) /
			(float64(result.SeedUploadCapacityBps) * elapsed.Seconds())
		result.SeedUtilization = &utilization
	}
	return result
}

func waitForSwarmCompletion(tb testing.TB, torrents []*Torrent, timeout time.Duration) []time.Duration {
	tb.Helper()
	type event struct {
		duration time.Duration
		err      error
	}
	start := time.Now()
	events := make(chan event, len(torrents))
	for i, t := range torrents {
		go func() {
			select {
			case <-t.Complete().On():
				events <- event{duration: time.Since(start)}
			case <-time.After(timeout):
				events <- event{
					err: fmt.Errorf(
						"leecher %d stalled at %d of %d bytes after %v",
						i,
						t.BytesCompleted(),
						t.Length(),
						timeout,
					),
				}
			}
		}()
	}
	completion := make([]time.Duration, 0, len(torrents))
	for range torrents {
		event := <-events
		if event.err != nil {
			tb.Fatal(event.err)
		}
		completion = append(completion, event.duration)
	}
	sort.Slice(completion, func(i, j int) bool { return completion[i] < completion[j] })
	return completion
}

func percentileDuration(sorted []time.Duration, percentile float64) time.Duration {
	if len(sorted) == 0 {
		return 0
	}
	index := int(math.Ceil(percentile*float64(len(sorted)))) - 1
	return sorted[min(max(index, 0), len(sorted)-1)]
}

func durationsToSeconds(durations []time.Duration) []float64 {
	ret := make([]float64, len(durations))
	for i, duration := range durations {
		ret[i] = duration.Seconds()
	}
	return ret
}

func reportSwarmResult(tb testing.TB, result swarmResult) {
	tb.Helper()
	data, err := json.Marshal(result)
	if err != nil {
		tb.Fatal(err)
	}
	tb.Logf("SWARM_RESULT %s", data)
	if path := os.Getenv(swarmResultEnv); path != "" {
		if err := os.WriteFile(path, append(data, 10), 0o644); err != nil {
			tb.Fatal(err)
		}
	}
}

func TestSwarmBenchmarkMetrics(t *testing.T) {
	completion := []time.Duration{time.Second, 2 * time.Second, 3 * time.Second, 4 * time.Second}
	if got := percentileDuration(completion, 0.50); got != 2*time.Second {
		t.Fatalf("p50 = %v", got)
	}
	if got := percentileDuration(completion, 0.90); got != 4*time.Second {
		t.Fatalf("p90 = %v", got)
	}
	if got := durationsToSeconds(completion); len(got) != 4 || got[3] != 4 {
		t.Fatalf("duration conversion = %v", got)
	}
}

func TestSwarmHarnessSmoke(t *testing.T) {
	result := runSwarmScenario(t, swarmScenario{
		Name:              "smoke",
		Seeds:             1,
		Leechers:          3,
		PieceLength:       32 << 10,
		Pieces:            4,
		LeecherPeerFanout: 1,
		Timeout:           20 * time.Second,
	})
	if len(result.CompletionSeconds) != 3 {
		t.Fatalf("completed leechers = %d", len(result.CompletionSeconds))
	}
	if result.T100Seconds <= 0 || result.SeedUploadBytes <= 0 {
		t.Fatalf("incomplete result: %+v", result)
	}
	reportSwarmResult(t, result)
}

func BenchmarkSwarmTransfer(b *testing.B) {
	scenario := swarmScenario{
		Name:                     envString("TORRENT_SWARM_SCENARIO", "target"),
		Seeds:                    envInt(b, "TORRENT_SWARM_SEEDS", 1),
		Leechers:                 envInt(b, "TORRENT_SWARM_LEECHERS", 4),
		PieceLength:              int64(envInt(b, "TORRENT_SWARM_PIECE_LENGTH", 256<<10)),
		Pieces:                   envInt(b, "TORRENT_SWARM_PIECES", 8),
		LeecherPeerFanout:        envInt(b, "TORRENT_SWARM_PEER_FANOUT", 1),
		SeedUploadBytesPerSecond: int64(envInt(b, "TORRENT_SWARM_SEED_UPLOAD_BPS", 0)),
		LeecherUploadBytesPerSec: int64(envInt(b, "TORRENT_SWARM_LEECHER_UPLOAD_BPS", 0)),
		LeecherDownloadBytesSec:  int64(envInt(b, "TORRENT_SWARM_LEECHER_DOWNLOAD_BPS", 0)),
		Timeout:                  time.Duration(envInt(b, "TORRENT_SWARM_TIMEOUT_SECONDS", 120)) * time.Second,
	}
	b.SetBytes(scenario.PieceLength * int64(scenario.Pieces))
	b.ResetTimer()
	for range b.N {
		result := runSwarmScenario(b, scenario)
		b.ReportMetric(result.T50Seconds, "t50-seconds")
		b.ReportMetric(result.T90Seconds, "t90-seconds")
		b.ReportMetric(result.T100Seconds, "t100-seconds")
		b.ReportMetric(result.SwarmUploadRatio, "swarm-upload-ratio")
		reportSwarmResult(b, result)
	}
}

func envString(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}

func envInt(tb testing.TB, name string, fallback int) int {
	tb.Helper()
	value := os.Getenv(name)
	if value == "" {
		return fallback
	}
	n, err := strconv.Atoi(value)
	if err != nil {
		tb.Fatalf("%s: %v", name, err)
	}
	return n
}
