package torrent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/anacrolix/log"
	"golang.org/x/time/rate"

	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
)

const swarmResultEnv = "TORRENT_SWARM_RESULT_FILE"

const (
	swarmProfileSynthetic        = "synthetic"
	swarmProfileBreezeProduction = "breeze-production"
)

type swarmScenario struct {
	Name                     string
	Profile                  string
	Seeds                    int
	Leechers                 int
	PieceLength              int64
	Pieces                   int
	LeecherPeerFanout        int
	EstablishedConns         int
	HalfOpenConns            int
	TotalHalfOpenConns       int
	DropCompletedPeerConns   bool
	SeedChoker               SeedChokerConfig
	UploadChoker             SeedChokerConfig
	Endgame                  EndgameConfig
	RequestPipeline          RequestPipelineConfig
	RequestStallTimeout      time.Duration
	SuperSeeding             bool
	SuperSeedingConfig       SuperSeedingConfig
	SeedUploadBytesPerSecond int64
	LeecherUploadBytesPerSec int64
	LeecherDownloadBytesSec  int64
	RoundTripLatency         time.Duration
	Timeout                  time.Duration
}

type swarmResult struct {
	Valid                  bool                  `json:"valid"`
	SchemaVersion          int                   `json:"schema_version"`
	Success                int                   `json:"success"`
	Failures               []string              `json:"failures"`
	ElapsedSeconds         float64               `json:"elapsed_seconds"`
	Topology               string                `json:"topology"`
	InfoHash               string                `json:"infohash"`
	P25Seconds             *float64              `json:"p25_seconds"`
	P50Seconds             *float64              `json:"p50_seconds"`
	P75Seconds             *float64              `json:"p75_seconds"`
	CompletionStdSeconds   *float64              `json:"completion_std_seconds"`
	Scenario               string                `json:"scenario"`
	Profile                string                `json:"profile"`
	GitRevision            string                `json:"git_revision"`
	GoVersion              string                `json:"go_version"`
	OS                     string                `json:"os"`
	Arch                   string                `json:"arch"`
	CPUCount               int                   `json:"cpu_count"`
	Seeds                  int                   `json:"seeds"`
	Leechers               int                   `json:"leechers"`
	PieceLength            int64                 `json:"piece_length"`
	Pieces                 int                   `json:"pieces"`
	PayloadBytes           int64                 `json:"payload_bytes"`
	EstablishedConns       int                   `json:"established_connections"`
	HalfOpenConns          int                   `json:"half_open_connections"`
	TotalHalfOpenConns     int                   `json:"total_half_open_connections"`
	LeecherPeerFanout      int                   `json:"leecher_peer_fanout"`
	DropCompletedPeers     bool                  `json:"drop_completed_peers"`
	SeedChokerEnabled      bool                  `json:"seed_choker_enabled"`
	SeedChokerMode         string                `json:"seed_choker_mode"`
	SeedChokerSlots        int                   `json:"seed_choker_slots"`
	UploadChokerEnabled    bool                  `json:"upload_choker_enabled"`
	UploadChokerMode       string                `json:"upload_choker_mode"`
	UploadChokerSlots      int                   `json:"upload_choker_slots"`
	EndgameEnabled         bool                  `json:"endgame_enabled"`
	EndgameThresholdBytes  int64                 `json:"endgame_threshold_bytes"`
	EndgameMaxPeers        int                   `json:"endgame_max_peers_per_block"`
	EndgameDuplicates      int                   `json:"endgame_duplicate_requests"`
	RequestPipelineEnabled bool                  `json:"request_pipeline_enabled"`
	RequestPipelineMin     int                   `json:"request_pipeline_min"`
	RequestPipelineMax     int                   `json:"request_pipeline_max"`
	RequestPipelineQueue   int64                 `json:"request_pipeline_queue_millis"`
	RequestStallTimeout    int64                 `json:"request_stall_timeout_millis"`
	RequestStallTimeouts   int                   `json:"request_stall_timeouts"`
	SuperSeedingEnabled    bool                  `json:"super_seeding_enabled"`
	SuperSeedingPieces     int                   `json:"super_seeding_pieces_per_peer"`
	SeedUploadLimit        int64                 `json:"seed_upload_limit_bytes_per_second"`
	LeecherUploadLimit     int64                 `json:"leecher_upload_limit_bytes_per_second"`
	LeecherDownloadLimit   int64                 `json:"leecher_download_limit_bytes_per_second"`
	RoundTripLatencyMillis int64                 `json:"round_trip_latency_millis"`
	T50Seconds             float64               `json:"t50_seconds"`
	T90Seconds             float64               `json:"t90_seconds"`
	T100Seconds            float64               `json:"t100_seconds"`
	CompletionSeconds      []float64             `json:"completion_seconds"`
	CompletionGini         float64               `json:"completion_gini"`
	SeedUploadBytes        int64                 `json:"seed_upload_bytes"`
	SeedUploadTop10Share   float64               `json:"seed_upload_top_10pct_share"`
	SwarmUploadBytes       int64                 `json:"swarm_upload_bytes"`
	SwarmUploadRatio       float64               `json:"swarm_upload_ratio"`
	SeedUploadCapacityBps  int64                 `json:"seed_upload_capacity_bytes_per_second"`
	SeedUtilization        *float64              `json:"seed_utilization,omitempty"`
	Peers                  []swarmPeerResult     `json:"peers"`
	Coverage               []swarmCoverageSample `json:"coverage"`
}

type swarmPeerResult struct {
	Status               string  `json:"status"`
	UploadedAtCompletion int64   `json:"uploaded_at_completion"`
	PeerIndex            int     `json:"peer_index"`
	CompletionSeconds    float64 `json:"completion_seconds"`
	DownloadedBytes      int64   `json:"downloaded_bytes"`
	UploadedBytes        int64   `json:"uploaded_bytes"`
	SeedUploadBytes      int64   `json:"seed_upload_bytes"`
	SeedUploadShare      float64 `json:"seed_upload_share"`
	SeedConnections      int     `json:"seed_connections"`
	UnchokedBySeed       bool    `json:"unchoked_by_seed_at_end"`
}

type swarmCoverageSample struct {
	SeedUploadBytes    int64   `json:"seed_upload_bytes"`
	LeecherUploadBytes int64   `json:"leecher_upload_bytes"`
	UsefulBytes        int64   `json:"useful_bytes"`
	PartialPieces      int     `json:"partial_pieces"`
	PartialBytes       int64   `json:"partial_bytes"`
	HashingPieces      int     `json:"hashing_pieces"`
	QueuedHashPieces   int     `json:"queued_hash_pieces"`
	Requests           int     `json:"requests"`
	ElapsedSeconds     float64 `json:"elapsed_seconds"`
	CompletedLeechers  int     `json:"completed_leechers"`
	PeersWithPieces    int     `json:"peers_with_pieces"`
	UniquePieces       int     `json:"unique_pieces"`
	ReplicaPieces      int     `json:"replica_pieces"`
	RarePieces         int     `json:"rare_pieces"`
	UniquePieceRatio   float64 `json:"unique_piece_ratio"`
}

type swarmFixture struct {
	metaInfo    metainfo.MetaInfo
	seedDataDir string
	payloadSize int64
}

func swarmScenarioForProfile(tb testing.TB, profile string) swarmScenario {
	tb.Helper()
	switch profile {
	case swarmProfileSynthetic:
		return swarmScenario{
			Name:               profile,
			Profile:            profile,
			Seeds:              1,
			Leechers:           4,
			PieceLength:        256 << 10,
			Pieces:             8,
			LeecherPeerFanout:  1,
			SeedChoker:         DefaultSeedChokerConfig(),
			UploadChoker:       DefaultSeedChokerConfig(),
			Endgame:            DefaultEndgameConfig(),
			RequestPipeline:    DefaultRequestPipelineConfig(),
			SuperSeedingConfig: DefaultSuperSeedingConfig(),
			Timeout:            2 * time.Minute,
		}
	case swarmProfileBreezeProduction:
		return swarmScenario{
			Name:                   profile,
			Profile:                profile,
			Seeds:                  1,
			Leechers:               50,
			PieceLength:            4 << 20,
			Pieces:                 32,
			LeecherPeerFanout:      3,
			EstablishedConns:       30,
			HalfOpenConns:          8,
			TotalHalfOpenConns:     8,
			DropCompletedPeerConns: false,
			SeedChoker:             DefaultSeedChokerConfig(),
			UploadChoker:           DefaultSeedChokerConfig(),
			Endgame:                DefaultEndgameConfig(),
			RequestPipeline:        DefaultRequestPipelineConfig(),
			SuperSeedingConfig:     DefaultSuperSeedingConfig(),
			Timeout:                5 * time.Minute,
		}
	default:
		tb.Fatalf("unknown swarm profile %q", profile)
		panic("unreachable")
	}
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
	case me.LeecherPeerFanout < 0:
		tb.Fatal("swarm benchmark requires a non-negative leecher peer fanout")
	case me.EstablishedConns < 0 || me.HalfOpenConns < 0 || me.TotalHalfOpenConns < 0:
		tb.Fatal("swarm benchmark connection limits must be non-negative")
	case me.RoundTripLatency < 0:
		tb.Fatal("swarm benchmark RTT must be non-negative")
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
	scenario swarmScenario,
	maxPeers int,
	configure ...func(*ClientConfig),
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
	if scenario.RoundTripLatency > 0 {
		cfg.DialForPeerConns = false
	}
	cfg.KeepAliveTimeout = time.Minute
	cfg.MaxAllocPeerRequestDataPerConn = 1 << 20
	cfg.EstablishedConnsPerTorrent = maxPeers
	cfg.DropMutuallyCompletePeers = scenario.DropCompletedPeerConns
	cfg.SeedChoker = scenario.SeedChoker
	cfg.UploadChoker = scenario.UploadChoker
	cfg.Endgame = scenario.Endgame
	cfg.RequestPipeline = scenario.RequestPipeline
	cfg.RequestStallTimeout = scenario.RequestStallTimeout
	if scenario.HalfOpenConns > 0 {
		cfg.HalfOpenConnsPerTorrent = scenario.HalfOpenConns
	}
	if scenario.TotalHalfOpenConns > 0 {
		cfg.TotalHalfOpenConns = scenario.TotalHalfOpenConns
	}
	cfg.Logger.SetHandlers(log.DiscardHandler)
	uploadBytesPerSecond := scenario.LeecherUploadBytesPerSec
	downloadBytesPerSecond := scenario.LeecherDownloadBytesSec
	if seed {
		uploadBytesPerSecond = scenario.SeedUploadBytesPerSecond
		downloadBytesPerSecond = 0
	}
	if uploadBytesPerSecond > 0 {
		cfg.UploadRateLimiter = newSwarmRateLimiter(uploadBytesPerSecond)
	}
	if downloadBytesPerSecond > 0 {
		cfg.DownloadRateLimiter = newSwarmRateLimiter(downloadBytesPerSecond)
	}
	for _, apply := range configure {
		apply(cfg)
	}
	cl, err := NewClient(cfg)
	if err != nil {
		tb.Fatal(err)
	}
	if scenario.RoundTripLatency > 0 {
		cl.AddDialer(swarmDelayedDialer{
			base:        NetworkDialer{Network: "tcp", Dialer: &net.Dialer{}},
			oneWayDelay: scenario.RoundTripLatency / 2,
		})
	}
	return cl
}

type swarmDelayedDialer struct {
	base        Dialer
	oneWayDelay time.Duration
}

func (me swarmDelayedDialer) DialerNetwork() string {
	return me.base.DialerNetwork()
}

func (me swarmDelayedDialer) Dial(ctx context.Context, addr string) (net.Conn, error) {
	conn, err := me.base.Dial(ctx, addr)
	if err != nil {
		return nil, err
	}
	return swarmDelayedConn{Conn: conn, delay: me.oneWayDelay}, nil
}

type swarmDelayedConn struct {
	net.Conn
	delay time.Duration
}

func (me swarmDelayedConn) Read(p []byte) (int, error) {
	time.Sleep(me.delay)
	return me.Conn.Read(p)
}

func (me swarmDelayedConn) Write(p []byte) (int, error) {
	time.Sleep(me.delay)
	return me.Conn.Write(p)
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
	scenario.SeedChoker = scenario.SeedChoker.normalized()
	scenario.UploadChoker = scenario.UploadChoker.normalized()
	scenario.Endgame = scenario.Endgame.normalized()
	scenario.RequestPipeline = scenario.RequestPipeline.normalized()
	scenario.SuperSeedingConfig = scenario.SuperSeedingConfig.normalized()
	fixture := newSwarmFixture(tb, scenario)
	maxPeers := scenario.EstablishedConns
	if maxPeers <= 0 {
		maxPeers = scenario.Seeds + scenario.Leechers
	}
	maxPeers = max(2, maxPeers)
	clients := make([]*Client, 0, scenario.Seeds+scenario.Leechers)
	defer func() {
		for i := len(clients) - 1; i >= 0; i-- {
			clients[i].Close()
		}
	}()

	seeds := make([]*Torrent, 0, scenario.Seeds)
	for range scenario.Seeds {
		cl := newSwarmClient(tb, fixture.seedDataDir, true, scenario, maxPeers)
		clients = append(clients, cl)
		seeds = append(seeds, addSwarmTorrent(tb, cl, fixture, true))
	}
	if scenario.SuperSeeding {
		for _, seed := range seeds {
			if err := seed.StartSuperSeeding(scenario.SuperSeedingConfig); err != nil {
				tb.Fatal(err)
			}
		}
	}
	leechers := make([]*Torrent, 0, scenario.Leechers)
	for range scenario.Leechers {
		cl := newSwarmClient(
			tb,
			tb.TempDir(),
			false,
			scenario,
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
		for d := 1; d <= min(scenario.LeecherPeerFanout, len(leechers)-1); d++ {
			leechers[i].AddClientPeer(leechers[(i+d)%len(leechers)].cl)
		}
	}
	completionEvents, coverage, failures := collectSwarmCompletion(
		seeds,
		leechers,
		scenario.Pieces,
		start,
		scenario.Timeout,
	)
	elapsed := time.Since(start)
	completion := completionDurations(completionEvents)

	result := swarmResult{
		Valid:                  len(completion) == scenario.Leechers,
		SchemaVersion:          2,
		Success:                len(completion),
		Failures:               failures,
		ElapsedSeconds:         elapsed.Seconds(),
		Topology:               "ring-once-v1",
		InfoHash:               fixture.metaInfo.HashInfoBytes().HexString(),
		Scenario:               scenario.Name,
		Profile:                scenario.Profile,
		GitRevision:            envString("TORRENT_SWARM_GIT_REVISION", swarmBuildRevision()),
		GoVersion:              runtime.Version(),
		OS:                     runtime.GOOS,
		Arch:                   runtime.GOARCH,
		CPUCount:               runtime.NumCPU(),
		Seeds:                  scenario.Seeds,
		Leechers:               scenario.Leechers,
		PieceLength:            scenario.PieceLength,
		Pieces:                 scenario.Pieces,
		PayloadBytes:           fixture.payloadSize,
		EstablishedConns:       maxPeers,
		HalfOpenConns:          scenario.HalfOpenConns,
		TotalHalfOpenConns:     scenario.TotalHalfOpenConns,
		LeecherPeerFanout:      scenario.LeecherPeerFanout,
		DropCompletedPeers:     scenario.DropCompletedPeerConns,
		SeedChokerEnabled:      scenario.SeedChoker.Enabled,
		SeedChokerMode:         scenario.SeedChoker.Mode.String(),
		SeedChokerSlots:        scenario.SeedChoker.UploadSlots,
		UploadChokerEnabled:    scenario.UploadChoker.Enabled,
		UploadChokerMode:       scenario.UploadChoker.Mode.String(),
		UploadChokerSlots:      scenario.UploadChoker.UploadSlots,
		EndgameEnabled:         scenario.Endgame.Enabled,
		EndgameThresholdBytes:  scenario.Endgame.ThresholdBytes,
		EndgameMaxPeers:        scenario.Endgame.MaxPeersPerBlock,
		RequestPipelineEnabled: scenario.RequestPipeline.Enabled,
		RequestPipelineMin:     scenario.RequestPipeline.MinRequests,
		RequestPipelineMax:     scenario.RequestPipeline.MaxRequests,
		RequestPipelineQueue:   scenario.RequestPipeline.QueueTime.Milliseconds(),
		RequestStallTimeout:    scenario.RequestStallTimeout.Milliseconds(),
		SuperSeedingEnabled:    scenario.SuperSeeding,
		SuperSeedingPieces:     scenario.SuperSeedingConfig.PiecesPerPeer,
		SeedUploadLimit:        scenario.SeedUploadBytesPerSecond,
		LeecherUploadLimit:     scenario.LeecherUploadBytesPerSec,
		LeecherDownloadLimit:   scenario.LeecherDownloadBytesSec,
		RoundTripLatencyMillis: scenario.RoundTripLatency.Milliseconds(),
		CompletionSeconds:      durationsToSeconds(completion),
		SeedUploadCapacityBps:  scenario.SeedUploadBytesPerSecond * int64(scenario.Seeds),
		Coverage:               coverage,
	}
	if len(completion) == scenario.Leechers {
		result.T50Seconds = percentileDuration(completion, 0.50).Seconds()
		result.T90Seconds = percentileDuration(completion, 0.90).Seconds()
		result.T100Seconds = completion[len(completion)-1].Seconds()
		result.P25Seconds = swarmPercentile(completion, .25, scenario.Leechers)
		result.P50Seconds = swarmPercentile(completion, .50, scenario.Leechers)
		result.P75Seconds = swarmPercentile(completion, .75, scenario.Leechers)
		std := swarmDurationStd(completion)
		result.CompletionStdSeconds = &std
	}
	for _, seed := range seeds {
		stats := seed.Stats()
		result.SeedUploadBytes += stats.BytesWrittenData.Int64()
	}
	result.SwarmUploadBytes = result.SeedUploadBytes
	for _, leecher := range leechers {
		stats := leecher.Stats()
		result.SwarmUploadBytes += stats.BytesWrittenData.Int64()
		leecher.cl.rLock()
		result.EndgameDuplicates += leecher.endgameDuplicateRequests
		result.RequestStallTimeouts += leecher.requestStallTimeouts
		leecher.cl.rUnlock()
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
	result.Peers = observeSwarmPeers(seeds, leechers, completionEvents)
	result.CompletionGini = giniCoefficient(result.CompletionSeconds)
	seedUploads := make([]int64, len(result.Peers))
	for i, peer := range result.Peers {
		seedUploads[i] = peer.SeedUploadBytes
	}
	result.SeedUploadTop10Share = topByteShare(seedUploads, 0.10)
	return result
}

type swarmCompletionEvent struct {
	LeecherIndex  int
	Duration      time.Duration
	UploadedBytes int64
}

func waitForSwarmCompletion(
	tb testing.TB,
	torrents []*Torrent,
	totalPieces int,
	start time.Time,
	timeout time.Duration,
) ([]swarmCompletionEvent, []swarmCoverageSample) {
	tb.Helper()
	completion, coverage, failures := collectSwarmCompletion(nil, torrents, totalPieces, start, timeout)
	for _, failure := range failures {
		tb.Error(failure)
	}
	return completion, coverage
}

func swarmTorrentDiagnostic(t *Torrent) string {
	t.cl.lock()
	defer t.cl.unlock()
	var b strings.Builder
	peers := 0
	for p := range t.conns {
		peers++
		fmt.Fprintf(&b, " peer=%d addr=%v useful=%d", peers-1, p.RemoteAddr, p._stats.BytesReadUsefulData.Int64())
		if p.wireState == nil {
			fmt.Fprint(&b, " no-wire-state")
			continue
		}
		fmt.Fprintf(
			&b,
			" interested=%v peer-choking=%v peer-interested=%v choking=%v requests=%d cancels=%d remote-pieces=%d last-useful=%v",
			p.wireState.Interested(),
			p.wireState.PeerChoking(),
			p.wireState.PeerInterested(),
			p.wireState.Choking(),
			p.wireState.NumRequests(),
			p.wireState.NumCancelled(),
			p.peerPieces().GetCardinality(),
			p.lastUsefulChunkReceived,
		)
	}
	fmt.Fprintf(&b, " peers=%d", peers)
	return b.String()
}

func completionDurations(events []swarmCompletionEvent) []time.Duration {
	ret := make([]time.Duration, len(events))
	for i, event := range events {
		ret[i] = event.Duration
	}
	return ret
}

func observeSwarmCoverage(
	torrents []*Torrent,
	totalPieces int,
	start time.Time,
	completedLeechers int,
) swarmCoverageSample {
	replicas := make([]int, totalPieces)
	peersWithPieces := 0
	for _, t := range torrents {
		piece := 0
		hasPieces := false
		for _, run := range t.PieceStateRuns() {
			if run.Complete {
				for i := 0; i < run.Length && piece+i < totalPieces; i++ {
					replicas[piece+i]++
					hasPieces = true
				}
			}
			piece += run.Length
		}
		if hasPieces {
			peersWithPieces++
		}
	}
	unique, replicaPieces, rare := 0, 0, 0
	for _, count := range replicas {
		switch {
		case count == 1:
			unique++
			rare++
			replicaPieces += count
		case count > 1:
			unique++
			replicaPieces += count
		}
	}
	ratio := 0.0
	if totalPieces > 0 {
		ratio = float64(unique) / float64(totalPieces)
	}
	return swarmCoverageSample{
		ElapsedSeconds:    time.Since(start).Seconds(),
		CompletedLeechers: completedLeechers,
		PeersWithPieces:   peersWithPieces,
		UniquePieces:      unique,
		ReplicaPieces:     replicaPieces,
		RarePieces:        rare,
		UniquePieceRatio:  ratio,
	}
}

func observeSwarmPeers(
	seeds []*Torrent,
	leechers []*Torrent,
	completion []swarmCompletionEvent,
) []swarmPeerResult {
	peerIndex := make(map[PeerID]int, len(leechers))
	peers := make([]swarmPeerResult, len(leechers))
	for i, t := range leechers {
		peerIndex[t.cl.peerID] = i
		stats := t.Stats()
		peers[i] = swarmPeerResult{
			Status:          "timeout",
			PeerIndex:       i,
			DownloadedBytes: stats.BytesReadUsefulData.Int64(),
			UploadedBytes:   stats.BytesWrittenData.Int64(),
		}
	}
	for _, event := range completion {
		peers[event.LeecherIndex].Status = "complete"
		peers[event.LeecherIndex].UploadedAtCompletion = event.UploadedBytes
		peers[event.LeecherIndex].CompletionSeconds = event.Duration.Seconds()
	}
	for _, seed := range seeds {
		seed.cl.lock()
		for conn := range seed.conns {
			index, ok := peerIndex[conn.PeerID]
			if !ok {
				continue
			}
			stats := conn._stats.Copy()
			peers[index].SeedUploadBytes += stats.BytesWrittenData.Int64()
			peers[index].SeedConnections++
			if conn.wireState != nil && !conn.wireState.Choking() {
				peers[index].UnchokedBySeed = true
			}
		}
		seed.cl.unlock()
	}
	totalSeedUpload := int64(0)
	for _, peer := range peers {
		totalSeedUpload += peer.SeedUploadBytes
	}
	if totalSeedUpload > 0 {
		for i := range peers {
			peers[i].SeedUploadShare = float64(peers[i].SeedUploadBytes) /
				float64(totalSeedUpload)
		}
	}
	return peers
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

func giniCoefficient(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	sorted := append([]float64(nil), values...)
	sort.Float64s(sorted)
	sum := 0.0
	weightedSum := 0.0
	for i, value := range sorted {
		sum += value
		weightedSum += float64(2*i+1-len(sorted)) * value
	}
	if sum == 0 {
		return 0
	}
	return weightedSum / (float64(len(sorted)) * sum)
}

func topByteShare(values []int64, fraction float64) float64 {
	if len(values) == 0 || fraction <= 0 {
		return 0
	}
	sorted := append([]int64(nil), values...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] > sorted[j] })
	total := int64(0)
	for _, value := range sorted {
		total += value
	}
	if total == 0 {
		return 0
	}
	count := min(len(sorted), max(1, int(math.Ceil(fraction*float64(len(sorted))))))
	top := int64(0)
	for _, value := range sorted[:count] {
		top += value
	}
	return float64(top) / float64(total)
}

func reportSwarmResult(tb testing.TB, result swarmResult) {
	tb.Helper()
	data, err := json.Marshal(result)
	if err != nil {
		tb.Fatal(err)
	}
	tb.Logf("SWARM_RESULT %s", data)
	if path := os.Getenv(swarmResultEnv); path != "" {
		var err error
		if strings.HasSuffix(strings.ToLower(path), ".jsonl") {
			var f *os.File
			f, err = os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
			if err == nil {
				_, err = f.Write(append(data, 10))
				err = errors.Join(err, f.Close())
			}
		} else {
			err = os.WriteFile(path, append(data, 10), 0o644)
		}
		if err != nil {
			tb.Fatal(err)
		}
	}
}

func swarmBuildRevision() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "unknown"
	}
	for _, setting := range info.Settings {
		if setting.Key == "vcs.revision" {
			return setting.Value
		}
	}
	return "unknown"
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
	if got := giniCoefficient([]float64{1, 2, 3, 4}); math.Abs(got-0.25) > 1e-9 {
		t.Fatalf("completion gini = %v", got)
	}
	if got := giniCoefficient([]float64{5, 5, 5, 5}); got != 0 {
		t.Fatalf("equal completion gini = %v", got)
	}
	if got := topByteShare([]int64{10, 20, 30, 40}, 0.25); math.Abs(got-0.4) > 1e-9 {
		t.Fatalf("top byte share = %v", got)
	}
	if got := topByteShare([]int64{0, 0}, 0.10); got != 0 {
		t.Fatalf("zero top byte share = %v", got)
	}
}

func TestSwarmHarnessSmoke(t *testing.T) {
	result := runSwarmScenario(t, swarmScenario{
		Name:                   "smoke",
		Profile:                swarmProfileSynthetic,
		Seeds:                  1,
		Leechers:               1,
		PieceLength:            32 << 10,
		Pieces:                 4,
		LeecherPeerFanout:      1,
		DropCompletedPeerConns: false,
		Timeout:                10 * time.Second,
	})
	if len(result.CompletionSeconds) != 1 {
		t.Fatalf("completed leechers = %d", len(result.CompletionSeconds))
	}
	if result.T100Seconds <= 0 || result.SeedUploadBytes <= 0 {
		t.Fatalf("incomplete result: %+v", result)
	}
	if len(result.Peers) != 1 || len(result.Coverage) < 2 {
		t.Fatalf("missing observations: %+v", result)
	}
	if got := result.Coverage[len(result.Coverage)-1].UniquePieceRatio; got != 1 {
		t.Fatalf("final unique piece ratio = %v", got)
	}
	if result.CompletionGini != 0 || result.SeedUploadTop10Share != 1 {
		t.Fatalf("unexpected single-peer fairness: gini=%v top10=%v",
			result.CompletionGini,
			result.SeedUploadTop10Share,
		)
	}
	var peerSeedUpload int64
	for _, peer := range result.Peers {
		peerSeedUpload += peer.SeedUploadBytes
	}
	if peerSeedUpload != result.SeedUploadBytes {
		t.Fatalf("peer seed upload sum = %d, seed total = %d", peerSeedUpload, result.SeedUploadBytes)
	}
	reportSwarmResult(t, result)
}

func BenchmarkSwarmTransfer(b *testing.B) {
	scenario := swarmScenarioFromEnv(b)
	b.SetBytes(scenario.PieceLength * int64(scenario.Pieces))
	b.ResetTimer()
	for range b.N {
		result := runSwarmScenario(b, scenario)
		b.ReportMetric(result.T50Seconds, "t50-seconds")
		b.ReportMetric(result.T90Seconds, "t90-seconds")
		b.ReportMetric(result.T100Seconds, "t100-seconds")
		b.ReportMetric(result.CompletionGini, "completion-gini")
		b.ReportMetric(result.SeedUploadTop10Share, "seed-upload-top10-share")
		b.ReportMetric(result.SwarmUploadRatio, "swarm-upload-ratio")
		reportSwarmResult(b, result)
		if result.Success != scenario.Leechers {
			b.Fatalf("swarm failed after saving result: %v", result.Failures)
		}
	}
}

func swarmScenarioFromEnv(tb testing.TB) swarmScenario {
	tb.Helper()
	profile := envString("TORRENT_SWARM_PROFILE", swarmProfileSynthetic)
	scenario := swarmScenarioForProfile(tb, profile)
	scenario.Name = envString("TORRENT_SWARM_SCENARIO", scenario.Name)
	scenario.Seeds = envInt(tb, "TORRENT_SWARM_SEEDS", scenario.Seeds)
	scenario.Leechers = envInt(tb, "TORRENT_SWARM_LEECHERS", scenario.Leechers)
	scenario.PieceLength = int64(envInt(tb, "TORRENT_SWARM_PIECE_LENGTH", int(scenario.PieceLength)))
	scenario.Pieces = envInt(tb, "TORRENT_SWARM_PIECES", scenario.Pieces)
	scenario.LeecherPeerFanout = envInt(tb, "TORRENT_SWARM_PEER_FANOUT", scenario.LeecherPeerFanout)
	scenario.EstablishedConns = envInt(tb, "TORRENT_SWARM_ESTABLISHED_CONNS", scenario.EstablishedConns)
	scenario.HalfOpenConns = envInt(tb, "TORRENT_SWARM_HALF_OPEN_CONNS", scenario.HalfOpenConns)
	scenario.TotalHalfOpenConns = envInt(
		tb,
		"TORRENT_SWARM_TOTAL_HALF_OPEN_CONNS",
		scenario.TotalHalfOpenConns,
	)
	scenario.DropCompletedPeerConns = envBool(
		tb,
		"TORRENT_SWARM_DROP_COMPLETED_PEERS",
		scenario.DropCompletedPeerConns,
	)
	scenario.SeedChoker.Enabled = envBool(
		tb,
		"TORRENT_SWARM_SEED_CHOKER",
		scenario.SeedChoker.Enabled,
	)
	scenario.SeedChoker.Mode = envSeedChokerMode(
		tb,
		"TORRENT_SWARM_SEED_CHOKER_MODE",
		scenario.SeedChoker.Mode,
	)
	scenario.SeedChoker.UploadSlots = envInt(
		tb,
		"TORRENT_SWARM_SEED_CHOKER_SLOTS",
		scenario.SeedChoker.UploadSlots,
	)
	scenario.SeedChoker.OptimisticSlots = envInt(
		tb,
		"TORRENT_SWARM_SEED_CHOKER_OPTIMISTIC_SLOTS",
		scenario.SeedChoker.OptimisticSlots,
	)
	scenario.SeedChoker.RoundInterval = time.Duration(envInt(
		tb,
		"TORRENT_SWARM_SEED_CHOKER_ROUND_SECONDS",
		int(scenario.SeedChoker.RoundInterval/time.Second),
	)) * time.Second
	scenario.SeedChoker.MinimumServiceTime = time.Duration(envInt(
		tb,
		"TORRENT_SWARM_SEED_CHOKER_MIN_SERVICE_SECONDS",
		int(scenario.SeedChoker.MinimumServiceTime/time.Second),
	)) * time.Second
	scenario.SeedChoker.PieceQuota = envInt(
		tb,
		"TORRENT_SWARM_SEED_CHOKER_PIECE_QUOTA",
		scenario.SeedChoker.PieceQuota,
	)
	scenario.UploadChoker.Enabled = envBool(
		tb,
		"TORRENT_SWARM_UPLOAD_CHOKER",
		scenario.UploadChoker.Enabled,
	)
	scenario.UploadChoker.Mode = envSeedChokerMode(
		tb,
		"TORRENT_SWARM_UPLOAD_CHOKER_MODE",
		scenario.UploadChoker.Mode,
	)
	scenario.UploadChoker.UploadSlots = envInt(
		tb,
		"TORRENT_SWARM_UPLOAD_CHOKER_SLOTS",
		scenario.UploadChoker.UploadSlots,
	)
	scenario.UploadChoker.OptimisticSlots = envInt(
		tb,
		"TORRENT_SWARM_UPLOAD_CHOKER_OPTIMISTIC_SLOTS",
		scenario.UploadChoker.OptimisticSlots,
	)
	scenario.UploadChoker.RoundInterval = time.Duration(envInt(
		tb,
		"TORRENT_SWARM_UPLOAD_CHOKER_ROUND_SECONDS",
		int(scenario.UploadChoker.RoundInterval/time.Second),
	)) * time.Second
	scenario.UploadChoker.MinimumServiceTime = time.Duration(envInt(
		tb,
		"TORRENT_SWARM_UPLOAD_CHOKER_MIN_SERVICE_SECONDS",
		int(scenario.UploadChoker.MinimumServiceTime/time.Second),
	)) * time.Second
	scenario.UploadChoker.PieceQuota = envInt(
		tb,
		"TORRENT_SWARM_UPLOAD_CHOKER_PIECE_QUOTA",
		scenario.UploadChoker.PieceQuota,
	)
	scenario.Endgame.Enabled = envBool(tb, "TORRENT_SWARM_ENDGAME", scenario.Endgame.Enabled)
	scenario.Endgame.ThresholdBytes = int64(envInt(
		tb,
		"TORRENT_SWARM_ENDGAME_THRESHOLD_BYTES",
		int(scenario.Endgame.ThresholdBytes),
	))
	scenario.Endgame.MaxPeersPerBlock = envInt(
		tb,
		"TORRENT_SWARM_ENDGAME_MAX_PEERS",
		scenario.Endgame.MaxPeersPerBlock,
	)
	scenario.Endgame.DuplicateGrace = time.Duration(envInt(
		tb,
		"TORRENT_SWARM_ENDGAME_GRACE_MILLISECONDS",
		int(scenario.Endgame.DuplicateGrace/time.Millisecond),
	)) * time.Millisecond
	scenario.RequestPipeline.Enabled = envBool(
		tb,
		"TORRENT_SWARM_REQUEST_PIPELINE",
		scenario.RequestPipeline.Enabled,
	)
	scenario.RequestPipeline.MinRequests = envInt(
		tb,
		"TORRENT_SWARM_REQUEST_PIPELINE_MIN",
		scenario.RequestPipeline.MinRequests,
	)
	scenario.RequestPipeline.MaxRequests = envInt(
		tb,
		"TORRENT_SWARM_REQUEST_PIPELINE_MAX",
		scenario.RequestPipeline.MaxRequests,
	)
	scenario.RequestPipeline.QueueTime = time.Duration(envInt(
		tb,
		"TORRENT_SWARM_REQUEST_PIPELINE_QUEUE_MILLISECONDS",
		int(scenario.RequestPipeline.QueueTime/time.Millisecond),
	)) * time.Millisecond
	scenario.RequestStallTimeout = time.Duration(envInt(
		tb,
		"TORRENT_SWARM_REQUEST_STALL_TIMEOUT_MILLISECONDS",
		int(scenario.RequestStallTimeout/time.Millisecond),
	)) * time.Millisecond
	scenario.SuperSeeding = envBool(tb, "TORRENT_SWARM_SUPER_SEEDING", scenario.SuperSeeding)
	scenario.SuperSeedingConfig.PiecesPerPeer = envInt(
		tb,
		"TORRENT_SWARM_SUPER_SEEDING_PIECES_PER_PEER",
		scenario.SuperSeedingConfig.PiecesPerPeer,
	)
	scenario.SuperSeedingConfig.ExitReplicaPeers = envInt(
		tb,
		"TORRENT_SWARM_SUPER_SEEDING_EXIT_REPLICAS",
		scenario.SuperSeedingConfig.ExitReplicaPeers,
	)
	scenario.SeedUploadBytesPerSecond = int64(
		envInt(tb, "TORRENT_SWARM_SEED_UPLOAD_BPS", int(scenario.SeedUploadBytesPerSecond)),
	)
	scenario.LeecherUploadBytesPerSec = int64(
		envInt(tb, "TORRENT_SWARM_LEECHER_UPLOAD_BPS", int(scenario.LeecherUploadBytesPerSec)),
	)
	scenario.LeecherDownloadBytesSec = int64(
		envInt(tb, "TORRENT_SWARM_LEECHER_DOWNLOAD_BPS", int(scenario.LeecherDownloadBytesSec)),
	)
	scenario.RoundTripLatency = time.Duration(
		envInt(tb, "TORRENT_SWARM_RTT_MILLISECONDS", int(scenario.RoundTripLatency/time.Millisecond)),
	) * time.Millisecond
	scenario.Timeout = time.Duration(
		envInt(tb, "TORRENT_SWARM_TIMEOUT_SECONDS", int(scenario.Timeout/time.Second)),
	) * time.Second
	return scenario
}

func envSeedChokerMode(tb testing.TB, envName string, fallback SeedChokerMode) SeedChokerMode {
	tb.Helper()
	value := os.Getenv(envName)
	if value == "" {
		return fallback
	}
	switch strings.ToLower(value) {
	case "round-robin", "round_robin", "roundrobin":
		return SeedChokerRoundRobin
	case "anti-leech", "anti_leech", "antileech":
		return SeedChokerAntiLeech
	case "fastest-upload", "fastest_upload", "fastest":
		return SeedChokerFastestUpload
	case "reciprocal":
		return SeedChokerReciprocal
	case "role-aware", "role_aware":
		return SeedChokerRoleAware
	default:
		tb.Fatalf("unknown seed choker mode %q", value)
		panic("unreachable")
	}
}

func TestSwarmProductionProfile(t *testing.T) {
	scenario := swarmScenarioForProfile(t, swarmProfileBreezeProduction)
	if scenario.Leechers != 50 || scenario.EstablishedConns != 30 || scenario.HalfOpenConns != 8 {
		t.Fatalf("unexpected production profile: %+v", scenario)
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

func envBool(tb testing.TB, name string, fallback bool) bool {
	tb.Helper()
	value := os.Getenv(name)
	if value == "" {
		return fallback
	}
	parsed, err := strconv.ParseBool(value)
	if err != nil {
		tb.Fatalf("%s: %v", name, err)
	}
	return parsed
}
