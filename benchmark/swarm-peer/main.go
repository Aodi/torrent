// swarm-peer is a single-process peer for the shared libtorrent comparison runner.
// Control and result files belong to the runner's disposable run directory.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"time"

	"github.com/anacrolix/log"
	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/metainfo"
	"golang.org/x/time/rate"
)

type config struct {
	Index                       int     `json:"index"`
	Port                        int     `json:"port"`
	UploadBPS                   int64   `json:"upload_bps"`
	DownloadBPS                 int64   `json:"download_bps"`
	Connections                 int     `json:"connections"`
	Slots                       int     `json:"slots"`
	Torrent                     string  `json:"torrent"`
	Data                        string  `json:"data"`
	Control                     string  `json:"control"`
	Targets                     []int   `json:"targets"`
	Pipeline                    bool    `json:"pipeline"`
	PreferPartial               bool    `json:"prefer_partial"`
	InitialPickerThreshold      int     `json:"initial_picker_threshold"`
	InitialPickerThresholdRatio float64 `json:"initial_picker_threshold_ratio"`
	InitialPickerThresholdMax   int     `json:"initial_picker_threshold_max"`
	DropMutuallyCompletePeers   bool    `json:"drop_mutually_complete_peers"`
	ChokerMode                  string  `json:"choker_mode"`
	StallSeconds                int     `json:"stall_seconds"`
	StealGraceMillis            int     `json:"steal_grace_millis"`
}

func writeJSON(path string, value any) {
	b, err := json.Marshal(value)
	if err == nil {
		err = os.WriteFile(path+".tmp", b, 0600)
	}
	if err == nil {
		err = os.Rename(path+".tmp", path)
	}
	if err != nil {
		panic(err)
	}
}

func exists(path string) bool { _, err := os.Stat(path); return err == nil }

func run(c config) error {
	cfg := torrent.NewDefaultClientConfig()
	cfg.DataDir = c.Data
	cfg.ListenHost = func(string) string { return "127.0.0.1" }
	cfg.ListenPort = c.Port
	cfg.Seed = true // Completed leechers keep relaying until the common stop.
	cfg.NoDHT = true
	cfg.DisablePEX = true
	cfg.DisableTrackers = true
	cfg.DisableUTP = true
	cfg.DisableIPv6 = true
	cfg.NoDefaultPortForwarding = true
	cfg.DisableAcceptRateLimiting = true
	cfg.DropMutuallyCompletePeers = c.DropMutuallyCompletePeers
	cfg.EstablishedConnsPerTorrent = c.Connections
	cfg.HalfOpenConnsPerTorrent = 8
	cfg.TotalHalfOpenConns = 8
	cfg.MaxAllocPeerRequestDataPerConn = 1 << 20
	cfg.Logger.SetHandlers(log.DiscardHandler)
	cfg.PeerID = fmt.Sprintf("-GO0001-%012d", c.Index)
	cfg.UploadChoker = torrent.SeedChokerConfig{Enabled: true, UploadSlots: c.Slots,
		OptimisticSlots: 2, RoundInterval: time.Second, MinimumServiceTime: time.Second, PieceQuota: 4}
	if c.ChokerMode == "role-aware" {
		cfg.UploadChoker.Mode = torrent.SeedChokerRoleAware
	}
	cfg.RequestPipeline = torrent.DefaultRequestPipelineConfig()
	cfg.RequestPipeline.Enabled = c.Pipeline
	cfg.PreferPartialPieces = c.PreferPartial
	cfg.InitialPickerThreshold = c.InitialPickerThreshold
	cfg.InitialPickerThresholdRatio = c.InitialPickerThresholdRatio
	cfg.InitialPickerThresholdMax = c.InitialPickerThresholdMax
	cfg.RequestStallTimeout = time.Duration(c.StallSeconds) * time.Second
	cfg.StealRequestGrace = time.Duration(c.StealGraceMillis) * time.Millisecond
	if c.UploadBPS > 0 {
		cfg.UploadRateLimiter = rate.NewLimiter(rate.Limit(c.UploadBPS), int(max(16<<10, min(c.UploadBPS, 1<<20))))
	}
	if c.DownloadBPS > 0 {
		cfg.DownloadRateLimiter = rate.NewLimiter(rate.Limit(c.DownloadBPS), int(max(16<<10, min(c.DownloadBPS, 1<<20))))
	}
	cl, err := torrent.NewClient(cfg)
	if err != nil {
		return err
	}
	defer cl.Close()
	mi, err := metainfo.LoadFromFile(c.Torrent)
	if err != nil {
		return err
	}
	t, err := cl.AddTorrent(mi)
	if err != nil {
		return err
	}
	if c.Index == 0 {
		if err := t.VerifyDataContext(context.Background()); err != nil {
			return err
		}
		if !t.Complete().Bool() {
			return fmt.Errorf("seed failed verification")
		}
	}
	prefix := filepath.Join(c.Control, fmt.Sprintf("peer-%d", c.Index))
	buildInfo, _ := debug.ReadBuildInfo()
	writeJSON(prefix+".ready", map[string]any{"ready": true, "go_version": runtime.Version(), "build_info": buildInfo})
	startFile := filepath.Join(c.Control, "start")
	stopFile := filepath.Join(c.Control, "stop")
	for !exists(startFile) {
		if exists(stopFile) {
			return fmt.Errorf("stopped before start")
		}
		time.Sleep(20 * time.Millisecond)
	}
	var start int64
	b, err := os.ReadFile(startFile)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, &start); err != nil {
		return err
	}
	if c.Index != 0 {
		t.DownloadAll()
	}
	samples, err := os.Create(prefix + ".samples")
	if err != nil {
		return err
	}
	defer samples.Close()
	encoder := json.NewEncoder(samples)
	completed := false
	var completion any
	var uploadedAtCompletion int64
	nextConnect := time.Time{}
	nextSample := time.Time{}
	var last map[string]any
	for {
		now := time.Now()
		stop := exists(stopFile)
		if !completed && c.Index != 0 && t.Complete().Bool() {
			completed = true
			completion = float64(now.UnixNano()-start) / 1e9
			stats := t.Stats()
			uploadedAtCompletion = stats.BytesWrittenData.Int64()
			writeJSON(prefix+".complete", map[string]any{"completion_seconds": completion})
		}
		if now.After(nextConnect) && c.Index != 0 && !completed && !stop {
			for _, port := range c.Targets {
				t.AddPeers([]torrent.PeerInfo{{Addr: &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: port}}})
			}
			nextConnect = now.Add(2 * time.Second)
		}
		if now.After(nextSample) || stop {
			stats := t.Stats()
			complete, partial := 0, 0
			pieces := make([]int, 0)
			index := 0
			for _, run := range t.PieceStateRuns() {
				if run.Complete {
					complete += run.Length
					for j := 0; j < run.Length; j++ {
						pieces = append(pieces, index+j)
					}
				}
				if run.Partial && !run.Complete {
					partial += run.Length
				}
				index += run.Length
			}
			neighbors := make([]string, 0)
			activeUpload, activeDownload := 0, 0
			for _, p := range t.PeerConns() {
				neighbors = append(neighbors, p.RemoteAddr.String())
				ps := p.Stats()
				if ps.LastWriteUploadRate > 0 {
					activeUpload++
				}
				if ps.DownloadRate > 0 {
					activeDownload++
				}
			}
			last = map[string]any{"elapsed_seconds": float64(now.UnixNano()-start) / 1e9,
				"uploaded_bytes": stats.BytesWrittenData.Int64(), "downloaded_bytes": stats.BytesReadData.Int64(),
				"useful_bytes": stats.BytesReadUsefulData.Int64(), "bytes_completed": t.BytesCompleted(),
				"complete_pieces": complete, "partial_pieces": partial, "pieces": pieces,
				"hash_queue": stats.PiecesQueuedForHash, "hashing": stats.PiecesHashing,
				"connections": stats.ActivePeers, "neighbors": neighbors,
				"active_upload_peers": activeUpload, "active_download_peers": activeDownload,
				"wasted_chunks": stats.ChunksReadWasted.Int64()}
			if err := encoder.Encode(last); err != nil {
				return err
			}
			nextSample = now.Add(time.Second)
		}
		if stop {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	errorText := ""
	if c.Index != 0 && !completed {
		errorText = "incomplete at common stop"
	}
	writeJSON(prefix+".final", map[string]any{"peer_index": c.Index, "completion_seconds": completion,
		"uploaded_at_completion": uploadedAtCompletion, "final": last, "error": errorText})
	return nil
}

func main() {
	if len(os.Args) != 2 {
		panic("usage: swarm-peer config.json")
	}
	b, err := os.ReadFile(os.Args[1])
	if err != nil {
		panic(err)
	}
	var c config
	if err = json.Unmarshal(b, &c); err != nil {
		panic(err)
	}
	if err = run(c); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
