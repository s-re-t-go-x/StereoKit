// Package app coordinates domain services, background concurrency, single-flight
// mutating operations, SEC-11 elevation, and immutable snapshots for the UI.
package app

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"stereo-kit/internal/audio"
	"stereo-kit/internal/browser"
	"stereo-kit/internal/driver"
	"stereo-kit/internal/review"
	"stereo-kit/internal/startup"
	"stereo-kit/internal/voicemeeter"
)

// AppSnapshot holds immutable read-only facts gathered from Windows/hardware probes.
type AppSnapshot struct {
	RefreshedAt             time.Time
	RefreshDurationMs       int64
	Edition                 voicemeeter.EditionState
	Drivers                 map[driver.DriverID]driver.DriverStatus
	PhysicalOutputs         []audio.Endpoint
	DefaultAudio            audio.DefaultEndpoints
	ExclusiveStates         map[string]audio.ExclusiveModeState
	UnreachableEndpoints    []audio.Endpoint
	DisabledLedger          audio.DisabledEndpointsLedger
	Startup                 startup.AutostartState
	Browsers                []browser.BrowserEntry
	ImportedTemplates       map[string][]browser.TemplateMeta
	LastSavedXMLPath        string
	LastAppliedRules        []audio.AppAudioRule
	RoutingLedgerIncomplete bool
	AppRoutingSupported     bool
}

// QuickSetupOptions holds Step 2 quick-setup toggles.
type QuickSetupOptions struct {
	AlignDefaultAudio        bool
	AutoRouteBrowsers        bool
	HideUnreachableEndpoints bool
}

// UserDraft holds user-editable selections separated from AppSnapshot so refreshes never clobber edits.
type UserDraft struct {
	SelectedA1ID        string
	QuickOptions        QuickSetupOptions
	RoutingPlan         audio.RoutingPlan
	StorageMode         browser.StorageMode
	CloneItems          map[string]browser.BrowserCloneItem
	WriteLocalState     bool
	StandaloneRootDir   string
	CleanClientID       bool
	DirPrefix           string
	DisplayPrefix       string
	StartIndex          int
	SkipExisting        bool
	CloneCount          int
	ReviewStates        [6]review.ReviewItemState
	ActivePage          string
	AudioSubTab         int // 0: routing, 1: device
	BrowserSubTab       int // 0: clone, 1: master
	DarkMode            bool
	LogDrawerOpen       bool
	PotatoConfirmedOnce bool
}

// LogEntry records one user-readable summary + technical detail line.
type LogEntry struct {
	Timestamp    time.Time
	Level        string // "info" | "warn" | "error"
	ShortSummary string
	Detail       string
}

// LogRing stores up to 300 recent log entries safely across goroutines.
type LogRing struct {
	mu    sync.Mutex
	cap   int
	items []LogEntry
}

// NewLogRing creates a LogRing with capacity n (default 300).
func NewLogRing(n int) *LogRing {
	if n <= 0 {
		n = 300
	}
	return &LogRing{cap: n}
}

// Add appends a new entry to the ring buffer.
func (r *LogRing) Add(level, summary, detail string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.items) >= r.cap {
		copy(r.items, r.items[1:])
		r.items[len(r.items)-1] = LogEntry{
			Timestamp:    time.Now(),
			Level:        level,
			ShortSummary: summary,
			Detail:       detail,
		}
		return
	}
	r.items = append(r.items, LogEntry{
		Timestamp:    time.Now(),
		Level:        level,
		ShortSummary: summary,
		Detail:       detail,
	})
}

// Entries returns a copy of all buffered log entries.
func (r *LogRing) Entries() []LogEntry {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]LogEntry, len(r.items))
	copy(out, r.items)
	return out
}

// Latest returns the most recent entry if any.
func (r *LogRing) Latest() (LogEntry, bool) {
	if r == nil {
		return LogEntry{}, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.items) == 0 {
		return LogEntry{}, false
	}
	return r.items[len(r.items)-1], true
}

// Clear empties all log entries.
func (r *LogRing) Clear() {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.items = nil
}

// FormatAll returns all log entries formatted for clipboard diagnostics.
func (r *LogRing) FormatAll() string {
	entries := r.Entries()
	var b strings.Builder
	for _, e := range entries {
		ts := e.Timestamp.Format("15:04:05")
		if e.Detail != "" {
			fmt.Fprintf(&b, "[%s] [%s] %s | %s\n", ts, strings.ToUpper(e.Level), e.ShortSummary, e.Detail)
		} else {
			fmt.Fprintf(&b, "[%s] [%s] %s\n", ts, strings.ToUpper(e.Level), e.ShortSummary)
		}
	}
	return b.String()
}
