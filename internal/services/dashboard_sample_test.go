package services

import (
	"sync"
	"testing"
	"time"

	"deploycp/internal/models"
)

func TestConcurrentDashboardSampling(t *testing.T) {
	s := NewDashboardService(nil, nil)
	var wg sync.WaitGroup
	points := make([]DashboardLiveMetrics, 12)
	for i := range points {
		wg.Add(1)
		go func() {
			defer wg.Done()
			m, err := s.Live()
			if err != nil {
				t.Error(err)
				return
			}
			points[i] = m
		}()
	}
	wg.Wait()
	for _, m := range points {
		if m.Timestamp != points[0].Timestamp || m.CPUUsage != points[0].CPUUsage {
			t.Fatal("concurrent requests did not share a sample")
		}
	}
	if len(points[0].CPUCoreUsage) > 0 {
		points[0].CPUCoreUsage[0] = -1
		if points[1].CPUCoreUsage[0] < 0 {
			t.Fatal("cached metrics leaked a mutable slice")
		}
	}
	// The previous reading must remain visible while the next sample is in progress.
	s.sampleMu.Lock()
	preview := s.Preview()
	s.sampleMu.Unlock()
	if preview.Live.Timestamp == 0 || preview.Live.Timestamp != points[0].Timestamp || preview.Live.CPUCoreUsage != nil {
		t.Fatal("preview did not preserve the last reading")
	}
	old := s.sampledAt
	s.sampledAt = time.Now().Add(-2 * time.Second)
	if _, err := s.Live(); err != nil || !s.sampledAt.After(old) {
		t.Fatal("expired samples not refreshed")
	}
}

func BenchmarkDashboardCachedLive(b *testing.B) {
	s := NewDashboardService(nil, nil)
	if _, err := s.Live(); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := s.Live(); err != nil {
			b.Fatal(err)
		}
	}
}

func TestDashboardSummaryBeforeDownsampling(t *testing.T) {
	rows := make([]models.SystemMetricSnapshot, 10)
	rows[2].CPUUsage = 100
	rows[3].NetworkTxBps = 57
	h := summarizeHistory(rows, 2)
	if len(h.Points) != 2 || h.Count != 10 || h.Average["cpu_usage"] != 10 || h.Peak["cpu_usage"] != 100 || h.Peak["network_tx_bps"] != 57 {
		t.Fatalf("aggregated chart lost the recorded peak: %+v", h)
	}
	empty := summarizeHistory(nil, 2)
	if empty.Points == nil || empty.Count != 0 || empty.Peak != nil {
		t.Fatal("missing data reported as zero")
	}
}
