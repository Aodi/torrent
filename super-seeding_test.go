package torrent

import (
	"reflect"
	"testing"
	"time"
)

func TestSelectSuperSeedPieces(t *testing.T) {
	availability := []int{2, 1, 1, 3, 2}
	peerHas := []bool{false, true, false, false, false}
	assigned := map[pieceIndex]struct{}{2: {}}
	got := selectSuperSeedPieces(availability, peerHas, assigned, 2)
	if want := []pieceIndex{0, 4}; !reflect.DeepEqual(got, want) {
		t.Fatalf("selected pieces = %v, want %v", got, want)
	}
}

func TestSuperSeedingUploadIntegration(t *testing.T) {
	config := DefaultSuperSeedingConfig()
	config.ExitReplicaPeers = 1
	result := runSwarmScenario(t, swarmScenario{
		Name:                   "super-seeding",
		Profile:                swarmProfileSynthetic,
		Seeds:                  1,
		Leechers:               1,
		PieceLength:            32 << 10,
		Pieces:                 8,
		DropCompletedPeerConns: false,
		SuperSeeding:           true,
		SuperSeedingConfig:     config,
		Timeout:                20 * time.Second,
	})
	if !result.SuperSeedingEnabled || len(result.CompletionSeconds) != 1 {
		t.Fatalf("super seeded transfer incomplete: %+v", result)
	}
}
