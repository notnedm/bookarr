package library

import (
	"context"
	"time"
)

const unmappedScanTimeout = 10 * time.Minute

// UnmatchedCount is the number of folders Unmapped listed when it last ran; 0
// before it has.
func (s *Service) UnmatchedCount() int { return int(s.unmatched.Load()) }

// RefreshUnmapped updates UnmatchedCount in the background. Calls made while a
// scan is waiting to start are served by that scan.
func (s *Service) RefreshUnmapped() {
	if s.unmappedPending.Swap(true) {
		return
	}
	go func() {
		s.unmappedMu.Lock()
		defer s.unmappedMu.Unlock()
		s.unmappedPending.Store(false)
		ctx, cancel := context.WithTimeout(context.Background(), unmappedScanTimeout)
		defer cancel()
		if _, err := s.Unmapped(ctx); err != nil {
			s.logger.Warn("library: listing unmapped folders", "error", err)
		}
	}()
}
