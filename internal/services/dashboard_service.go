package services

import (
	"context"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/disk"
	"github.com/shirou/gopsutil/v4/host"
	"github.com/shirou/gopsutil/v4/load"
	"github.com/shirou/gopsutil/v4/mem"
	gnet "github.com/shirou/gopsutil/v4/net"

	"deploycp/internal/models"
	"deploycp/internal/repositories"
)

type DashboardMetrics struct {
	WebsitesCount       int64
	AppsCount           int64
	ServicesCount       int
	ServicesUnavailable bool
	DatabasesCount      int64
	RedisCount          int64
	SiteUsersCount      int64
	OperatingSystem     string
	Hostname            string
	PublicIPv4          string
	Size                string
	SizeCPU             string
	SizeRAM             string
	SizeDisk            string
	DiskTotal           string
	DiskAvailable       string
	CPUUsage            float64
	MemoryUsedPct       float64
	DiskUsedPct         float64
	Load1               float64
	Uptime              string
}

type DashboardLiveMetrics struct {
	Uptime      string `json:"uptime"`
	MemoryBytes uint64 `json:"memory_bytes"`
	MemoryTotal uint64 `json:"memory_total"`
	DiskBytes   uint64 `json:"disk_bytes"`
	DiskFree    uint64 `json:"disk_free"`
	DiskTotal   uint64 `json:"disk_total"`

	Timestamp    int64     `json:"timestamp"`
	CPUUsage     float64   `json:"cpu_usage"`
	CPUCoreUsage []float64 `json:"cpu_core_usage"`
	MemoryUsed   float64   `json:"memory_used"`
	DiskUsed     float64   `json:"disk_used"`
	Load1        float64   `json:"load_1"`
	Load5        float64   `json:"load_5"`
	Load15       float64   `json:"load_15"`
	NetworkRxBps float64   `json:"network_rx_bps"`
	NetworkTxBps float64   `json:"network_tx_bps"`
}

type DashboardHistoryPoint struct {
	Timestamp    int64   `json:"timestamp"`
	CPUUsage     float64 `json:"cpu_usage"`
	MemoryUsed   float64 `json:"memory_used"`
	DiskUsed     float64 `json:"disk_used"`
	Load1        float64 `json:"load_1"`
	Load5        float64 `json:"load_5"`
	Load15       float64 `json:"load_15"`
	NetworkRxBps float64 `json:"network_rx_bps"`
	NetworkTxBps float64 `json:"network_tx_bps"`
}

type DashboardService struct {
	historyMu      sync.Mutex
	history        map[time.Duration]cachedHistory
	healthMu       sync.Mutex
	health         DashboardHealth
	Firewall       *FirewallService
	WebsiteService *WebsiteService

	DockerMonitor func(<-chan struct{})
	monitor       sync.WaitGroup
	services      *ServiceService
	repos         *repositories.Repositories
	once          sync.Once
	stop          chan struct{}
	done          chan struct{}
	mu            sync.Mutex

	sampleMu  sync.Mutex
	sampledAt time.Time
	latest    DashboardLiveMetrics

	lastNetAt time.Time
	lastRx    uint64
	lastTx    uint64

	lastCleanupAt time.Time

	lastPublicIP        string
	lastPublicIPCheckAt time.Time
}

func NewDashboardService(repos *repositories.Repositories, services *ServiceService) *DashboardService {
	return &DashboardService{repos: repos, services: services, stop: make(chan struct{}), done: make(chan struct{})}
}

func (s *DashboardService) StartCollector() {
	s.once.Do(func() {
		if s.DockerMonitor != nil {
			s.monitor.Go(func() { s.DockerMonitor(s.stop) })
		}
		go s.collectorLoop()
	})
}

// Reuse the last inventory without blocking page renders behind a host check.
func (s *DashboardService) serviceCount(ctx context.Context) (int, error) {
	if !s.healthMu.TryLock() {
		return 0, context.DeadlineExceeded
	}
	h := s.health
	s.healthMu.Unlock()
	if h.Services != nil && time.Since(time.Unix(h.Checked, 0)) < time.Minute {
		return h.inventoryCount, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	inventory, err := s.services.systemInventory(ctx, false, false)
	return len(inventory), err
}

func (s *DashboardService) Build(ctx context.Context, admin bool) (DashboardMetrics, error) {
	var websites, apps, db, redis, siteUsers int64
	var serviceCount int
	var inventoryErr error
	if admin {
		websites, _ = s.repos.Websites.Count()
		apps, _ = s.repos.GoApps.Count()
		serviceCount, inventoryErr = s.serviceCount(ctx)
		db, _ = s.repos.Databases.Count()
		redis, _ = s.repos.Redis.Count()
		siteUsers, _ = s.repos.SiteUsers.Count()
	}
	live, _ := s.Live()
	uptime := live.Uptime
	osName := "unknown"
	hostname := "unknown"
	if h, err := host.Info(); err == nil {
		uptime = humanUptime(h.Uptime)
		hostname = h.Hostname
		osName = stringsTrim(fmt.Sprintf("%s %s", h.Platform, h.PlatformVersion))
	}
	sizeCPU := fmt.Sprintf("%d", runtime.NumCPU())
	sizeRAM := compactHumanBytes(live.MemoryTotal)
	sizeDisk := compactHumanBytes(live.DiskTotal)
	size := strings.Join([]string{
		fmt.Sprintf("%s vCPU", sizeCPU),
		fmt.Sprintf("%s RAM", sizeRAM),
		fmt.Sprintf("%s Disk", sizeDisk),
	}, " / ")
	if sizeCPU == "" || sizeRAM == "" || sizeDisk == "" {
		size = "unknown"
		sizeCPU = "unknown"
		sizeRAM = "unknown"
		sizeDisk = "unknown"
	}

	return DashboardMetrics{
		WebsitesCount:       websites,
		AppsCount:           apps,
		ServicesCount:       serviceCount,
		ServicesUnavailable: inventoryErr != nil,
		DatabasesCount:      db,
		RedisCount:          redis,
		SiteUsersCount:      siteUsers,
		OperatingSystem:     osName,
		Hostname:            hostname,
		PublicIPv4:          s.resolvePublicIPv4(),
		Size:                size,
		SizeCPU:             sizeCPU,
		SizeRAM:             sizeRAM,
		SizeDisk:            sizeDisk,
		DiskTotal:           humanBytes(live.DiskTotal),
		DiskAvailable:       humanBytes(live.DiskFree),
		CPUUsage:            live.CPUUsage,
		MemoryUsedPct:       live.MemoryUsed,
		DiskUsedPct:         live.DiskUsed,
		Load1:               live.Load1,
		Uptime:              uptime,
	}, nil
}

func (s *DashboardService) Live() (DashboardLiveMetrics, error) {
	// Multiple browsers and simultaneous chart requests share one CPU interval.
	s.sampleMu.Lock()
	defer s.sampleMu.Unlock()
	if time.Since(s.sampledAt) >= time.Second {
		metrics, err := s.sampleLive()
		if err != nil {
			return DashboardLiveMetrics{}, err
		}
		s.latest = metrics
		s.sampledAt = time.Now()
	}
	result := s.latest
	result.CPUCoreUsage = append([]float64{}, result.CPUCoreUsage...)
	return result, nil
}

// Summary values come from the stored minute samples before the chart is
// reduced to a few hundred points. Older records have no per-core history.
type DashboardHistory struct {
	Points  []DashboardHistoryPoint `json:"points"`
	Count   int                     `json:"count"`
	Average map[string]float64      `json:"average,omitempty"`
	Peak    map[string]float64      `json:"peak,omitempty"`
}

type cachedHistory struct {
	at     time.Time
	result DashboardHistory
}

func (s *DashboardService) History(rangeKey string) (DashboardHistory, error) {
	window, maxPoints := resolveHistoryRange(rangeKey)
	// Up to 129,600 rows per 90-day query. Share the reduced, read-only
	// result across tabs for one sampling interval. Short reads stay independent.
	long := window > 24*time.Hour
	if long {
		s.historyMu.Lock()
		defer s.historyMu.Unlock()
		if entry, ok := s.history[window]; ok && time.Since(entry.at) < time.Minute {
			return entry.result, nil
		}
	}
	now := time.Now()
	rows, err := s.repos.SystemData.ListSince(now.Add(-window), 0)
	if err != nil {
		return DashboardHistory{}, err
	}
	// Ignore future rows after a server clock correction.
	for len(rows) > 0 && rows[len(rows)-1].CreatedAt.After(now) {
		rows = rows[:len(rows)-1]
	}
	result := summarizeHistory(rows, maxPoints)
	if long {
		if s.history == nil {
			s.history = make(map[time.Duration]cachedHistory)
		}
		s.history[window] = cachedHistory{now, result}
	}
	return result, nil
}

func summarizeHistory(rows []models.SystemMetricSnapshot, limit int) DashboardHistory {
	out := DashboardHistory{Points: downsampleHistory(rows, limit), Count: len(rows)}
	if len(rows) == 0 {
		return out
	}
	keys := [...]string{"cpu_usage", "memory_used", "disk_used", "load_1", "load_5", "load_15", "network_rx_bps", "network_tx_bps"}
	var totals, peaks [len(keys)]float64
	for _, r := range rows {
		for i, v := range [...]float64{r.CPUUsage, r.MemoryUsed, r.DiskUsed, r.Load1, r.Load5, r.Load15, r.NetworkRxBps, r.NetworkTxBps} {
			totals[i] += v
			peaks[i] = max(peaks[i], v)
		}
	}
	out.Average = make(map[string]float64, len(keys))
	out.Peak = make(map[string]float64, len(keys))
	for i, k := range keys {
		out.Average[k] = totals[i] / float64(len(rows))
		out.Peak[k] = peaks[i]
	}
	return out
}

func (s *DashboardService) StopCollector() { close(s.stop); <-s.done; s.monitor.Wait() }
func (s *DashboardService) collectorLoop() {
	defer close(s.done)
	ticker := time.NewTicker(1 * time.Minute)
	defer ticker.Stop()

	initial, err := s.Live()
	if err == nil {
		_ = s.persistSnapshot(initial)
	}
	_ = s.cleanupSnapshots(false)

	for {
		select {
		case <-s.stop:
			return
		case <-ticker.C:
		}
		metrics, mErr := s.Live()
		if mErr == nil {
			_ = s.persistSnapshot(metrics)
		}
		_ = s.cleanupSnapshots(false)
	}
}

func (s *DashboardService) sampleLive() (DashboardLiveMetrics, error) {
	now := time.Now()
	perCore := []float64{}
	total := 0.0
	if values, err := cpu.Percent(200*time.Millisecond, true); err == nil {
		perCore = values
		total = avg(values)
	}
	var memoryBytes, memoryTotal, diskBytes, diskFree, diskTotal uint64
	uptime := ""
	if up, err := host.Uptime(); err == nil {
		uptime = humanUptime(up)
	}
	memoryPct := 0.0
	if m, err := mem.VirtualMemory(); err == nil {
		memoryPct = m.UsedPercent
		memoryBytes, memoryTotal = m.Used, m.Total
	}
	diskPct := 0.0
	if d, err := disk.Usage("/"); err == nil {
		diskPct = d.UsedPercent
		diskBytes, diskFree, diskTotal = d.Used, d.Free, d.Total
	}
	load1 := 0.0
	load5 := 0.0
	load15 := 0.0
	if l, err := load.Avg(); err == nil {
		load1 = l.Load1
		load5 = l.Load5
		load15 = l.Load15
	}

	rxRate := 0.0
	txRate := 0.0
	if counters, err := safeIOCounters(); err == nil && len(counters) > 0 {
		curr := counters[0]
		s.mu.Lock()
		if !s.lastNetAt.IsZero() {
			seconds := now.Sub(s.lastNetAt).Seconds()
			if seconds > 0 {
				if curr.BytesRecv >= s.lastRx {
					rxRate = float64(curr.BytesRecv-s.lastRx) / seconds
				}
				if curr.BytesSent >= s.lastTx {
					txRate = float64(curr.BytesSent-s.lastTx) / seconds
				}
			}
		}
		s.lastNetAt = now
		s.lastRx = curr.BytesRecv
		s.lastTx = curr.BytesSent
		s.mu.Unlock()
	}

	return DashboardLiveMetrics{
		Uptime: uptime, MemoryBytes: memoryBytes, MemoryTotal: memoryTotal,
		DiskBytes: diskBytes, DiskFree: diskFree, DiskTotal: diskTotal,
		Timestamp:    now.Unix(),
		CPUUsage:     total,
		CPUCoreUsage: perCore,
		MemoryUsed:   memoryPct,
		DiskUsed:     diskPct,
		Load1:        load1,
		Load5:        load5,
		Load15:       load15,
		NetworkRxBps: rxRate,
		NetworkTxBps: txRate,
	}, nil
}

func (s *DashboardService) persistSnapshot(metrics DashboardLiveMetrics) error {
	if s.repos.SystemData == nil {
		return nil
	}
	return s.repos.SystemData.Create(&models.SystemMetricSnapshot{
		CPUUsage:     metrics.CPUUsage,
		MemoryUsed:   metrics.MemoryUsed,
		DiskUsed:     metrics.DiskUsed,
		Load1:        metrics.Load1,
		Load5:        metrics.Load5,
		Load15:       metrics.Load15,
		NetworkRxBps: metrics.NetworkRxBps,
		NetworkTxBps: metrics.NetworkTxBps,
		CreatedAt:    time.Now(),
	})
}

func (s *DashboardService) cleanupSnapshots(force bool) error {
	if s.repos.SystemData == nil {
		return nil
	}
	now := time.Now()
	s.mu.Lock()
	if !force && !s.lastCleanupAt.IsZero() && now.Sub(s.lastCleanupAt) < time.Hour {
		s.mu.Unlock()
		return nil
	}
	s.lastCleanupAt = now
	s.mu.Unlock()

	cutoff := now.Add(-90 * 24 * time.Hour)
	if err := s.repos.SystemData.DeleteOlderThan(cutoff); err != nil {
		return err
	}
	return s.repos.SystemData.PruneHistory(now)
}

func (s *DashboardService) resolvePublicIPv4() string {
	s.mu.Lock()
	if s.lastPublicIP != "" && time.Since(s.lastPublicIPCheckAt) < 10*time.Minute {
		ip := s.lastPublicIP
		s.mu.Unlock()
		return ip
	}
	s.mu.Unlock()

	client := &http.Client{Timeout: 1500 * time.Millisecond}
	resp, err := client.Get("https://api.ipify.org")
	if err != nil {
		return s.rememberPublicIP("Unavailable")
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64))
	if err != nil {
		return s.rememberPublicIP("Unavailable")
	}
	ipText := stringsTrim(string(raw))
	ip := net.ParseIP(ipText)
	if ip == nil || ip.To4() == nil {
		return s.rememberPublicIP("Unavailable")
	}
	return s.rememberPublicIP(ipText)
}

func (s *DashboardService) rememberPublicIP(ip string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastPublicIP = ip
	s.lastPublicIPCheckAt = time.Now()
	return ip
}

func humanUptime(seconds uint64) string {
	d := time.Duration(seconds) * time.Second
	days := int(d.Hours()) / 24
	hours := int(d.Hours()) % 24
	mins := int(d.Minutes()) % 60
	if days > 0 {
		return fmt.Sprintf("%dd %dh %dm", days, hours, mins)
	}
	return fmt.Sprintf("%dh %dm", hours, mins)
}

func humanBytes(v uint64) string {
	if v == 0 {
		return "0 B"
	}
	const unit = 1024
	if v < unit {
		return fmt.Sprintf("%d B", v)
	}
	div, exp := uint64(unit), 0
	for n := v / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(v)/float64(div), "KMGTPE"[exp])
}

func compactHumanBytes(v uint64) string {
	return strings.ReplaceAll(humanBytes(v), " ", "")
}

func avg(items []float64) float64 {
	if len(items) == 0 {
		return 0
	}
	total := 0.0
	for _, v := range items {
		total += v
	}
	return total / float64(len(items))
}

func stringsTrim(v string) string {
	return strings.TrimSpace(v)
}

func safeIOCounters() (stats []gnet.IOCountersStat, err error) {
	defer func() {
		if r := recover(); r != nil {
			stats = nil
			err = fmt.Errorf("network counters unavailable")
		}
	}()
	return gnet.IOCounters(false)
}

func resolveHistoryRange(rangeKey string) (time.Duration, int) {
	switch rangeKey {
	case "1h":
		return 1 * time.Hour, 360
	case "6h":
		return 6 * time.Hour, 360
	case "7d":
		return 7 * 24 * time.Hour, 320
	case "30d":
		return 30 * 24 * time.Hour, 360
	case "90d":
		return 90 * 24 * time.Hour, 360
	default:
		return 24 * time.Hour, 288
	}
}

func downsampleHistory(rows []models.SystemMetricSnapshot, maxPoints int) []DashboardHistoryPoint {
	if len(rows) == 0 {
		return []DashboardHistoryPoint{}
	}
	if maxPoints <= 0 || len(rows) <= maxPoints {
		out := make([]DashboardHistoryPoint, 0, len(rows))
		for _, r := range rows {
			out = append(out, DashboardHistoryPoint{
				Timestamp:    r.CreatedAt.Unix(),
				CPUUsage:     r.CPUUsage,
				MemoryUsed:   r.MemoryUsed,
				DiskUsed:     r.DiskUsed,
				Load1:        r.Load1,
				Load5:        r.Load5,
				Load15:       r.Load15,
				NetworkRxBps: r.NetworkRxBps,
				NetworkTxBps: r.NetworkTxBps,
			})
		}
		return out
	}

	step := int(math.Ceil(float64(len(rows)) / float64(maxPoints)))
	if step < 1 {
		step = 1
	}

	out := make([]DashboardHistoryPoint, 0, maxPoints)
	for i := 0; i < len(rows); i += step {
		end := i + step
		if end > len(rows) {
			end = len(rows)
		}
		chunk := rows[i:end]
		if len(chunk) == 0 {
			continue
		}

		totalCPU := 0.0
		totalMem := 0.0
		totalDisk := 0.0
		totalLoad1 := 0.0
		totalLoad5 := 0.0
		totalLoad15 := 0.0
		totalRx := 0.0
		totalTx := 0.0
		for _, c := range chunk {
			totalCPU += c.CPUUsage
			totalMem += c.MemoryUsed
			totalDisk += c.DiskUsed
			totalLoad1 += c.Load1
			totalLoad5 += c.Load5
			totalLoad15 += c.Load15
			totalRx += c.NetworkRxBps
			totalTx += c.NetworkTxBps
		}
		count := float64(len(chunk))
		last := chunk[len(chunk)-1]

		out = append(out, DashboardHistoryPoint{
			Timestamp:    last.CreatedAt.Unix(),
			CPUUsage:     totalCPU / count,
			MemoryUsed:   totalMem / count,
			DiskUsed:     totalDisk / count,
			Load1:        totalLoad1 / count,
			Load5:        totalLoad5 / count,
			Load15:       totalLoad15 / count,
			NetworkRxBps: totalRx / count,
			NetworkTxBps: totalTx / count,
		})
	}

	return out
}
