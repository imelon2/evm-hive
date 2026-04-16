package teatui

import (
	"fmt"
	"math"
	"math/big"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/danal/evm-hive/internal/events"
	"github.com/danal/evm-hive/internal/latency"
	"github.com/danal/evm-hive/internal/metrics"
)

// tickMsg is delivered on every RefreshMs tick; Update pulls a fresh snapshot
// from the MetricsSource/ChainSource and re-renders.
type tickMsg time.Time

// Model holds the live dashboard state. One Model covers both single and
// multi modes; Mode determines the View branch.
type Model struct {
	cfg   Config
	start time.Time
	width int

	// latest snapshot pulled on each tick
	snap       metrics.Snapshot
	chainReady bool
	// chain fields copied out of ChainSource so View is pure
	blockNumber *big.Int
	baseFee     *big.Int
	gasTipCap   *big.Int
	gasPrice    *big.Int
	chainAge    time.Duration

	// single mode
	singleSent        uint64
	singleTaskElapsed time.Duration

	// multi mode
	walletRows []walletRow

	// events + latency snapshots (Phase C)
	recentEvents []events.Event
	latencySnap  latency.Snapshot

	quitting bool
}

type walletRow struct {
	label       string
	sent        uint64
	taskElapsed time.Duration
}

// newModel constructs a Model from Config with sensible defaults.
func newModel(cfg Config) Model {
	if cfg.RefreshMs <= 0 {
		cfg.RefreshMs = 100
	}
	return Model{
		cfg:   cfg,
		start: time.Now(),
	}
}

// Init kicks off the first tick.
func (m Model) Init() tea.Cmd {
	return tick(m.cfg.RefreshMs)
}

func tick(ms int) tea.Cmd {
	return tea.Tick(time.Duration(ms)*time.Millisecond, func(t time.Time) tea.Msg {
		return tickMsg(t)
	})
}

// Update handles tick refreshes, window resize, and ctrl+c quit.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tickMsg:
		m = m.refresh()
		if m.quitting {
			return m, tea.Quit
		}
		return m, tick(m.cfg.RefreshMs)
	case tea.KeyMsg:
		if msg.Type == tea.KeyCtrlC {
			m.quitting = true
			return m, tea.Quit
		}
	case tea.WindowSizeMsg:
		m.width = msg.Width
	}
	return m, nil
}

// refresh pulls the latest snapshot/chain/wallet data into the Model.
func (m Model) refresh() Model {
	switch m.cfg.Mode {
	case ModeSingle:
		if m.cfg.Single != nil {
			m.snap = m.cfg.Single.Snapshot()
			m.singleSent = m.cfg.Single.Sent()
			m.singleTaskElapsed = m.cfg.Single.CurrentTaskElapsed()
		}
	case ModeMulti:
		if m.cfg.Multi != nil {
			m.snap = m.cfg.Multi.Snapshot()
			k := m.cfg.Multi.Count()
			rows := make([]walletRow, k)
			for i := 0; i < k; i++ {
				label, sent, _, _, taskElapsed := m.cfg.Multi.WalletView(i)
				rows[i] = walletRow{label: label, sent: sent, taskElapsed: taskElapsed}
			}
			m.walletRows = rows
		}
	}
	if m.cfg.Chain != nil {
		if h := m.cfg.Chain.Head(); h != nil {
			m.chainReady = true
			m.blockNumber = h.Number
			m.baseFee = h.BaseFee
			m.gasTipCap = m.cfg.Chain.GasTipCap()
			m.gasPrice = m.cfg.Chain.GasPrice()
			m.chainAge = m.cfg.Chain.LastFetchAge()
		}
	}
	if m.cfg.Events != nil {
		m.recentEvents = m.cfg.Events.Snapshot()
	}
	if m.cfg.Latency != nil {
		m.latencySnap = m.cfg.Latency.Snapshot()
	}
	return m
}

// ── View ─────────────────────────────────────────────────────────────────────

const ruleWidth = 60

var (
	titleStyle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("14"))
	labelStyle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("15"))
	dimStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("240"))
	okStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("10"))
	warnStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("11"))
	errStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("9"))
	sepStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("238"))
	barFill    = lipgloss.NewStyle().Foreground(lipgloss.Color("10"))
	barEmpty   = lipgloss.NewStyle().Foreground(lipgloss.Color("237"))
	pipeSep    = dimStyle.Render(" │ ")
)

func sectionRule(title string) string {
	t := titleStyle.Render(" " + title + " ")
	pad := ruleWidth - lipgloss.Width(t) - 3
	if pad < 0 {
		pad = 0
	}
	return sepStyle.Render("──") + t + sepStyle.Render(strings.Repeat("─", pad))
}

func footerRule() string {
	return sepStyle.Render(strings.Repeat("─", ruleWidth))
}

// View renders the full dashboard.
func (m Model) View() string {
	var b strings.Builder

	// 1. Progress
	b.WriteString(sectionRule("Progress"))
	b.WriteString("\n")
	b.WriteString(m.renderProgress())
	b.WriteString("\n")

	// 2. Stats
	b.WriteString("\n")
	b.WriteString(sectionRule("Stats"))
	b.WriteString("\n")
	b.WriteString(m.renderStats())
	b.WriteString("\n")

	// 3. Chain (optional)
	if chain := m.renderChain(); chain != "" {
		b.WriteString("\n")
		b.WriteString(sectionRule("Chain"))
		b.WriteString("\n")
		b.WriteString(chain)
		b.WriteString("\n")
	}

	// 4. Latency (optional; omitted when Count==0)
	if lat := m.renderLatency(); lat != "" {
		b.WriteString("\n")
		b.WriteString(sectionRule("Latency"))
		b.WriteString("\n")
		b.WriteString(lat)
		b.WriteString("\n")
	}

	// 5. Events (optional; omitted when feed is empty)
	if ev := m.renderEvents(); ev != "" {
		b.WriteString("\n")
		b.WriteString(sectionRule("Events"))
		b.WriteString("\n")
		b.WriteString(ev)
		b.WriteString("\n")
	}

	// 6. Elapsed
	b.WriteString("\n")
	b.WriteString(footerRule())
	b.WriteString("\n")
	b.WriteString(m.renderElapsed())
	b.WriteString("\n")

	return b.String()
}

func (m Model) renderProgress() string {
	switch m.cfg.Mode {
	case ModeSingle:
		return m.renderSingleProgress()
	case ModeMulti:
		return m.renderMultiProgress()
	}
	return ""
}

const barWidth = 30

func (m Model) renderSingleProgress() string {
	sent := m.singleSent
	elapsed := time.Since(m.start)
	progStr, ratio := computeProgress(sent, elapsed, m.cfg.Total, m.cfg.TimeMode)
	bar := renderBar(ratio, barWidth)
	taskStr := formatDuration(m.singleTaskElapsed)
	avgStr, etaStr := walletAvgEta(sent, elapsed, m.cfg.Total, m.cfg.TimeMode)
	return fmt.Sprintf("%s %s |%s| %s | %s | %s |",
		labelStyle.Render(m.cfg.Label), progStr, bar, taskStr, avgStr, etaStr)
}

func (m Model) renderMultiProgress() string {
	k := len(m.cfg.Labels)
	if k == 0 && m.cfg.Multi != nil {
		k = m.cfg.Multi.Count()
	}
	var b strings.Builder
	elapsed := time.Since(m.start)
	first := true
	for _, idx := range visibleRows(k) {
		if !first {
			b.WriteString("\n")
		}
		first = false
		if idx < 0 {
			b.WriteString(dimStyle.Render("    ..."))
			continue
		}
		if idx >= len(m.walletRows) {
			continue
		}
		row := m.walletRows[idx]
		rowProgStr, rowRatio := computeProgress(row.sent, elapsed, m.cfg.Total, m.cfg.TimeMode)
		rowBar := renderBar(rowRatio, barWidth)
		avgStr, etaStr := walletAvgEta(row.sent, elapsed, m.cfg.Total, m.cfg.TimeMode)
		b.WriteString(fmt.Sprintf(" %s %s |%s| %s | %s | %s |",
			row.label, rowProgStr, rowBar, formatDuration(row.taskElapsed), avgStr, etaStr))
	}
	return b.String()
}

// walletAvgEta computes per-wallet avg time per tx and ETA.
func walletAvgEta(sent uint64, elapsed time.Duration, total int64, timeMode bool) (avgStr, etaStr string) {
	avgStr, etaStr = "—", "—"
	if sent == 0 {
		if timeMode && total > 0 {
			remaining := time.Duration(total)*time.Millisecond - elapsed
			if remaining < 0 {
				remaining = 0
			}
			etaStr = formatDuration(remaining)
		}
		return
	}
	avg := elapsed / time.Duration(sent)
	avgStr = formatDuration(avg)
	switch {
	case timeMode:
		remaining := time.Duration(total)*time.Millisecond - elapsed
		if remaining < 0 {
			remaining = 0
		}
		etaStr = formatDuration(remaining)
	case total > 0:
		rem := total - int64(sent)
		if rem < 0 {
			rem = 0
		}
		etaStr = formatDuration(time.Duration(rem) * avg)
	}
	return
}

// visibleRows returns top3, ellipsis(-1), bottom3 when k>=6; else 0..k-1.
func visibleRows(k int) []int {
	if k <= 5 {
		rows := make([]int, k)
		for i := range rows {
			rows[i] = i
		}
		return rows
	}
	return []int{0, 1, 2, -1, k - 3, k - 2, k - 1}
}

func (m Model) renderStats() string {
	success := "--.--%"
	if sr := m.snap.SuccessRate(); !math.IsNaN(sr) {
		success = fmt.Sprintf("%.2f%%", sr)
	}
	rpsLine := fmt.Sprintf(" %s now %.1f%savg %.1f%speak %.1f",
		labelStyle.Render("RPS"), m.snap.RpsNow, pipeSep, m.snap.RpsAvg, pipeSep, m.snap.RpsPeak)
	txLine := fmt.Sprintf(" %s  ok %s%sfail %s%ssuccess %s",
		labelStyle.Render("TX"),
		okStyle.Render(fmt.Sprintf("%d", m.snap.OkTotal)), pipeSep,
		m.failCountStyle().Render(fmt.Sprintf("%d", m.snap.FailTotal)), pipeSep,
		successStyle(m.snap).Render(success))
	if m.cfg.Mode == ModeMulti {
		txLine = fmt.Sprintf(" %s  sent %d%sok %s%sfail %s%ssuccess %s",
			labelStyle.Render("TX"), m.snap.SentTotal, pipeSep,
			okStyle.Render(fmt.Sprintf("%d", m.snap.OkTotal)), pipeSep,
			m.failCountStyle().Render(fmt.Sprintf("%d", m.snap.FailTotal)), pipeSep,
			successStyle(m.snap).Render(success))
	}
	return rpsLine + "\n" + txLine
}

func (m Model) failCountStyle() lipgloss.Style {
	if m.snap.FailTotal > 0 {
		return errStyle
	}
	return dimStyle
}

func successStyle(s metrics.Snapshot) lipgloss.Style {
	sr := s.SuccessRate()
	if math.IsNaN(sr) {
		return dimStyle
	}
	if sr >= 95 {
		return okStyle
	}
	if sr >= 80 {
		return warnStyle
	}
	return lipgloss.NewStyle().Foreground(lipgloss.Color("9"))
}

func (m Model) renderChain() string {
	if !m.chainReady || m.blockNumber == nil {
		return ""
	}
	baseFee := dimStyle.Render("n/a")
	if m.baseFee != nil {
		baseFee = fmt.Sprintf("%s gwei", formatGwei(m.baseFee))
	}
	return fmt.Sprintf(" %s #%s (%s)%s%s %s%s%s %s%s%s %s",
		labelStyle.Render("Block"), m.blockNumber.String(), formatDuration(m.chainAge),
		pipeSep,
		labelStyle.Render("BaseFee"), baseFee,
		pipeSep,
		labelStyle.Render("Tip"), formatGwei(m.gasTipCap)+" gwei",
		pipeSep,
		labelStyle.Render("GasPrice"), formatGwei(m.gasPrice)+" gwei",
	)
}

func (m Model) renderLatency() string {
	if m.cfg.Latency == nil {
		return ""
	}
	if m.latencySnap.Count == 0 {
		return fmt.Sprintf(" %s %s%s%s %s%s%s %s%s%s",
			labelStyle.Render("p50"), dimStyle.Render("—"),
			pipeSep,
			labelStyle.Render("p95"), dimStyle.Render("—"),
			pipeSep,
			labelStyle.Render("max"), dimStyle.Render("—"),
			pipeSep,
			dimStyle.Render("waiting..."),
		)
	}
	return fmt.Sprintf(" %s %s%s%s %s%s%s %s%s%d samples",
		labelStyle.Render("p50"), formatMs(m.latencySnap.P50),
		pipeSep,
		labelStyle.Render("p95"), formatMs(m.latencySnap.P95),
		pipeSep,
		labelStyle.Render("max"), formatMs(m.latencySnap.Max),
		pipeSep,
		m.latencySnap.Count,
	)
}

// renderEvents renders up to the most-recent 5 events in oldest→newest order,
// colorised by severity.
func (m Model) renderEvents() string {
	if len(m.recentEvents) == 0 {
		return ""
	}
	const maxRows = 5
	start := 0
	if len(m.recentEvents) > maxRows {
		start = len(m.recentEvents) - maxRows
	}
	var b strings.Builder
	for i, e := range m.recentEvents[start:] {
		if i > 0 {
			b.WriteString("\n")
		}
		b.WriteString(formatEvent(e))
	}
	return b.String()
}

func formatEvent(e events.Event) string {
	ts := dimStyle.Render(e.Timestamp.Format("15:04:05"))
	var sevIcon string
	var msgStyle lipgloss.Style
	switch e.Severity {
	case events.SeverityErr:
		sevIcon = errStyle.Render("✗")
		msgStyle = errStyle
	case events.SeverityWarn:
		sevIcon = warnStyle.Render("⚠")
		msgStyle = warnStyle
	default:
		sevIcon = dimStyle.Render("·")
		msgStyle = dimStyle
	}
	return fmt.Sprintf(" %s %s %s %s", ts, sevIcon, dimStyle.Render(e.Source), msgStyle.Render(e.Message))
}

// formatMs renders a duration as "X.X ms" for sub-second, else reuses formatDuration.
func formatMs(d time.Duration) string {
	if d < time.Second {
		return fmt.Sprintf("%.1fms", float64(d.Microseconds())/1000)
	}
	return formatDuration(d)
}

func (m Model) renderElapsed() string {
	elapsed := time.Since(m.start)
	etaStr := dimStyle.Render("n/a")
	switch {
	case m.cfg.TimeMode && m.cfg.Total > 0:
		totalDur := time.Duration(m.cfg.Total) * time.Millisecond
		remaining := totalDur - elapsed
		if remaining < 0 {
			remaining = 0
		}
		etaStr = formatDuration(remaining)
	case m.cfg.Total > 0 && m.snap.SentTotal > 0:
		avg := elapsed / time.Duration(m.snap.SentTotal)
		var rem int64
		target := m.cfg.Total
		if m.cfg.Mode == ModeMulti {
			target = int64(len(m.cfg.Labels)) * m.cfg.Total
		}
		rem = target - int64(m.snap.SentTotal)
		if rem < 0 {
			rem = 0
		}
		etaStr = formatDuration(time.Duration(rem) * avg)
	}
	return fmt.Sprintf(" %s %s%s%s %s",
		labelStyle.Render("Elapsed"), formatDuration(elapsed),
		pipeSep,
		labelStyle.Render("ETA"), etaStr)
}

// ── helpers ──────────────────────────────────────────────────────────────────

func computeProgress(sent uint64, elapsed time.Duration, total int64, timeMode bool) (string, float64) {
	switch {
	case total == 0:
		return fmt.Sprintf("(%d)", sent), 0
	case timeMode:
		totalDur := time.Duration(total) * time.Millisecond
		var ratio float64
		if totalDur > 0 {
			ratio = float64(elapsed) / float64(totalDur)
		}
		return fmt.Sprintf("(%s/%s)", formatDuration(elapsed), formatDuration(totalDur)), clamp01(ratio)
	default:
		var ratio float64
		if total > 0 {
			ratio = float64(sent) / float64(total)
		}
		return fmt.Sprintf("(%d/%d)", sent, total), clamp01(ratio)
	}
}

func renderBar(ratio float64, width int) string {
	filled := int(ratio * float64(width))
	if filled > width {
		filled = width
	}
	if filled < 0 {
		filled = 0
	}
	return barFill.Render(strings.Repeat("█", filled)) + barEmpty.Render(strings.Repeat("░", width-filled))
}

func clamp01(x float64) float64 {
	switch {
	case x < 0:
		return 0
	case x > 1:
		return 1
	default:
		return x
	}
}

func formatGwei(wei *big.Int) string {
	if wei == nil {
		return "n/a"
	}
	g := new(big.Float).Quo(new(big.Float).SetInt(wei), big.NewFloat(1e9))
	v, _ := g.Float64()
	return fmt.Sprintf("%.2f", v)
}

func formatDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	secs := d.Seconds()
	switch {
	case secs < 60:
		return fmt.Sprintf("%.1fs", secs)
	case secs < 3600:
		min := int(secs) / 60
		s := int(secs) % 60
		return fmt.Sprintf("%dm %ds", min, s)
	default:
		h := int(secs) / 3600
		mn := (int(secs) % 3600) / 60
		return fmt.Sprintf("%dh %dm", h, mn)
	}
}
