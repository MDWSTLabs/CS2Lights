package main

// Platform-independent logic: settings, effect timing and CS2 game state.

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Look struct {
	Effect     string  `json:"effect"`     // solid, strobe, pulse, rainbow, off
	Color      string  `json:"color"`      // "player" or "#rrggbb"
	Brightness int     `json:"brightness"` // percent
	Seconds    float64 `json:"seconds"`    // duration (kill and MVP only)
	Speed      float64 `json:"speed"`      // cycles per second
}

type Config struct {
	PlayerColor string          `json:"playerColor"`
	Looks       map[string]Look `json:"looks"` // alive, dead, kill, mvp
	Address     string          `json:"address"`
	DeviceName  string          `json:"deviceName"`
}

var playerColors = map[string][3]int{
	"yellow": {255, 220, 0},
	"purple": {160, 0, 255},
	"green":  {0, 255, 60},
	"blue":   {0, 90, 255},
	"orange": {255, 90, 0},
}

func defaultLooks() map[string]Look {
	return map[string]Look{
		"menu":      {"rainbow", "player", 60, 0, 0.1},
		"countdown": {"strobe", "#00ff00", 100, 0, 1},
		"alive":     {"solid", "player", 60, 0, 1},
		"dead":      {"solid", "#ff0000", 100, 0, 1},
		"kill":      {"rainbow", "player", 100, 3, 1},
		"roundwin":  {"pulse", "player", 100, 6, 2},
		"mvp":       {"strobe", "player", 100, 10, 5},
	}
}

func defaultConfig() Config {
	return Config{PlayerColor: "blue", Looks: defaultLooks()}
}

func sanitize(c Config) Config {
	if _, ok := playerColors[c.PlayerColor]; !ok {
		c.PlayerColor = "blue"
	}
	out := defaultLooks()
	for name, def := range out {
		l, ok := c.Looks[name]
		if !ok {
			continue
		}
		switch l.Effect {
		case "solid", "strobe", "pulse", "rainbow", "off":
		default:
			l.Effect = def.Effect
		}
		if l.Color != "player" {
			if _, ok := parseHex(l.Color); !ok {
				l.Color = def.Color
			}
		}
		l.Brightness = min(max(l.Brightness, 1), 100)
		if def.Seconds > 0 {
			l.Seconds = math.Min(math.Max(l.Seconds, 0.5), 30)
		}
		// Capped so BLE writes can keep up and strobing stays moderate.
		l.Speed = math.Min(math.Max(l.Speed, 0.05), 8)
		out[name] = l
	}
	c.Looks = out
	return c
}

func parseHex(s string) ([3]int, bool) {
	if len(s) != 7 || s[0] != '#' {
		return [3]int{}, false
	}
	n, err := strconv.ParseUint(s[1:], 16, 32)
	if err != nil {
		return [3]int{}, false
	}
	return [3]int{int(n >> 16), int(n>>8) & 255, int(n) & 255}, true
}

func configPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = "."
	}
	return filepath.Join(dir, "CS2Lights", "config.json")
}

func loadConfig(path string) Config {
	c := defaultConfig()
	if b, err := os.ReadFile(path); err == nil {
		var saved Config
		if json.Unmarshal(b, &saved) == nil {
			c = saved
		}
	}
	return sanitize(c)
}

func saveConfig(path string, c Config) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(c, "", "  ")
	return os.WriteFile(path, b, 0o644)
}

// Engine decides what color the strip should be at any instant.
type Engine struct {
	mu      sync.Mutex
	cfg     Config
	base    string // "off" or the name of a lasting look
	effect  string // "" or the name of a timed look
	hold    bool   // the Test page is in charge of the lasting look
	started time.Time

	seen       bool
	armed      bool // a round is under way, so a win has not been shown yet
	kills      int
	mvps       int
	lastPacket time.Time
}

func NewEngine(c Config) *Engine { return &Engine{cfg: c, base: "off"} }

// A running effect is only replaced by one of the same or higher rank.
var rank = map[string]int{"kill": 1, "roundwin": 2, "mvp": 3}

func (e *Engine) Trigger(name string, now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.trigger(name, now)
}

func (e *Engine) trigger(name string, now time.Time) {
	if rank[name] < rank[e.effect] && now.Sub(e.started).Seconds() < e.cfg.Looks[e.effect].Seconds {
		return
	}
	e.effect, e.started = name, now
}

func (e *Engine) SetBase(b string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.base, e.hold = b, true
}

// Stop cancels any effect and turns the base state off.
func (e *Engine) Stop() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.effect, e.base, e.hold = "", "off", false
}

// Frame returns the color for this instant (0,0,0 means off).
func (e *Engine) Frame(now time.Time) [3]int {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.effect != "" {
		l := e.cfg.Looks[e.effect]
		t := now.Sub(e.started).Seconds()
		if t < l.Seconds {
			return e.render(l, t)
		}
		e.effect = ""
	}
	// If CS2 stops talking (closed or crashed), let the lights go out.
	stale := !e.hold && !e.lastPacket.IsZero() && now.Sub(e.lastPacket) > 30*time.Second
	if e.base == "off" || stale {
		return [3]int{}
	}
	// Base looks animate on wall-clock time.
	return e.render(e.cfg.Looks[e.base], float64(now.UnixMilli()%1_000_000)/1000)
}

func (e *Engine) render(l Look, t float64) [3]int {
	rgb := playerColors[e.cfg.PlayerColor]
	if c, ok := parseHex(l.Color); ok {
		rgb = c
	}
	level := float64(l.Brightness) / 100
	phase := math.Mod(t*l.Speed, 1)
	switch l.Effect {
	case "off":
		return [3]int{}
	case "strobe":
		if phase >= 0.5 {
			return [3]int{}
		}
	case "pulse":
		level *= 0.1 + 0.9*(0.5+0.5*math.Cos(2*math.Pi*phase))
	case "rainbow":
		rgb = hue(phase)
	}
	return [3]int{int(float64(rgb[0]) * level), int(float64(rgb[1]) * level), int(float64(rgb[2]) * level)}
}

func hue(h float64) [3]int {
	x := h * 6
	f := int(255 * (x - math.Floor(x)))
	switch int(x) % 6 {
	case 0:
		return [3]int{255, f, 0}
	case 1:
		return [3]int{255 - f, 255, 0}
	case 2:
		return [3]int{0, 255, f}
	case 3:
		return [3]int{0, 255 - f, 255}
	case 4:
		return [3]int{f, 0, 255}
	}
	return [3]int{255, 0, 255 - f}
}

type gameState struct {
	Provider struct {
		SteamID string `json:"steamid"`
	} `json:"provider"`
	Map *struct {
		Phase string `json:"phase"`
	} `json:"map"`
	Round struct {
		Phase   string `json:"phase"`
		WinTeam string `json:"win_team"`
	} `json:"round"`
	Player struct {
		SteamID  string `json:"steamid"`
		Team     string `json:"team"`
		Activity string `json:"activity"`
		State    *struct {
			Health int `json:"health"`
		} `json:"state"`
		Stats *struct {
			Kills int `json:"kills"`
			MVPs  int `json:"mvps"`
		} `json:"match_stats"`
	} `json:"player"`
}

// HandleGSI applies one Game State Integration packet from CS2.
func (e *Engine) HandleGSI(body []byte, now time.Time) error {
	var s gameState
	if err := json.Unmarshal(body, &s); err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.lastPacket = now
	if e.hold {
		held := e.base
		defer func() { e.base = held }()
	}

	if s.Map == nil && s.Player.Activity == "menu" { // main menu, not the pause menu
		e.base, e.seen, e.armed = "menu", false, false
		return nil
	}

	mine := s.Provider.SteamID == "" || s.Player.SteamID == "" || s.Provider.SteamID == s.Player.SteamID
	paused := s.Map != nil && (s.Map.Phase == "intermission" || strings.HasPrefix(s.Map.Phase, "timeout"))
	switch {
	case paused:
		e.base = "off"
	case s.Round.Phase == "freezetime":
		e.base, e.armed = "countdown", true
	case s.Round.Phase != "live":
		e.base = "off"
	case !mine:
		e.base, e.armed = "dead", true // the game is showing a teammate, so you are dead
	case s.Player.State != nil && s.Player.State.Health > 0:
		e.base, e.armed = "alive", true
	case s.Player.State != nil:
		e.base, e.armed = "dead", true
	}

	// Kills are checked first so a round win in the same packet outranks them.
	if mine && s.Player.Stats != nil {
		k, m := s.Player.Stats.Kills, s.Player.Stats.MVPs
		pk, pm, seen := e.kills, e.mvps, e.seen
		e.kills, e.mvps, e.seen = k, m, true
		switch {
		case !seen || k < pk || m < pm: // first packet or new match: set a baseline
		case m > pm:
			e.trigger("mvp", now)
		case k > pk:
			e.trigger("kill", now)
		}
	}
	if s.Round.Phase == "over" && e.armed && s.Round.WinTeam != "" && s.Round.WinTeam == s.Player.Team {
		e.armed = false
		e.trigger("roundwin", now)
	}
	return nil
}
