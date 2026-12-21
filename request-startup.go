package torrent

// initialPickerThreshold combines the absolute and proportional thresholds before capping.
func (t *Torrent) initialPickerThreshold() int {
	cfg := t.cl.config
	threshold := cfg.InitialPickerThreshold
	if ratio, n := cfg.InitialPickerThresholdRatio, t.numPieces(); ratio > 0 && n > 0 {
		scaled := int(float64(n) * ratio)
		// Compare fractions so 100 * 0.07 rounding just above 7 doesn't add a piece.
		if float64(scaled)/float64(n) < ratio {
			scaled++
		}
		threshold = max(threshold, scaled)
	}
	if limit := cfg.InitialPickerThresholdMax; limit > 0 {
		threshold = min(threshold, limit)
	}
	return threshold
}

func (t *Torrent) startupPickerActive() bool {
	threshold := t.initialPickerThreshold()
	return threshold > 0 && t.numPiecesCompleted() < threshold
}

// Completion can cross the boundary in either direction (resume or lost cached data).
// Only registered keys are refreshed: storage initialization may still be adding pieces.
func (t *Torrent) refreshStartupPieceOrder() {
	if t.storage == nil {
		return
	}
	pro, ok := t.cl.pieceRequestOrder[t.clientPieceRequestOrderKey()]
	if !ok {
		return
	}
	for i := range t.numPieces() {
		if pro.pieces.Get(t.pieceRequestOrderKey(i)).Ok {
			t.updatePieceRequestOrderPiece(i)
		}
	}
	t.onNeedUpdateRequests("startup picker transition")
}

// Called only when a unique block gains its first or loses its last holder.
// Counting through the normal phase allows re-entering startup after losing a piece.
func (t *Torrent) updateStartupPieceRequests(req RequestIndex, delta int) {
	if t.cl == nil || t.initialPickerThreshold() <= 0 {
		return
	}
	i := t.pieceIndexOfRequestIndex(req)
	old := t.startupPieceRequests[i]
	next := old + delta
	if next < 0 {
		panic("negative startup piece request count")
	}
	if next == 0 {
		delete(t.startupPieceRequests, i)
	} else {
		if t.startupPieceRequests == nil {
			t.startupPieceRequests = make(map[pieceIndex]int)
		}
		t.startupPieceRequests[i] = next
	}
	if (old == 0) != (next == 0) && t.startupPickerActive() {
		t.updatePieceRequestOrderPiece(i)
	}
}
