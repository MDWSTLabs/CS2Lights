package main

import (
	"fmt"
	"testing"
	"time"
)

func pkt(phase, sid string, hp, k, m int) []byte {
	return []byte(fmt.Sprintf(`{"provider":{"steamid":"me"},"round":{"phase":%q},"player":{"steamid":%q,"state":{"health":%d},"match_stats":{"kills":%d,"mvps":%d}}}`, phase, sid, hp, k, m))
}

func TestGame(t *testing.T) {
	e := NewEngine(defaultConfig())
	now := time.Unix(1000, 0)
	send := func(b []byte) {
		if err := e.HandleGSI(b, now); err != nil {
			t.Fatal(err)
		}
	}
	check := func(name string, d time.Duration, want [3]int) {
		t.Helper()
		if got := e.Frame(now.Add(d)); got != want {
			t.Errorf("%s: got %v want %v", name, got, want)
		}
	}
	alive, red, off := [3]int{0, 54, 153}, [3]int{255, 0, 0}, [3]int{}

	send(pkt("freezetime", "me", 100, 0, 0))
	check("countdown", 0, [3]int{0, 255, 0})
	send(pkt("live", "me", 100, 0, 0))
	check("alive", 0, alive)
	send(pkt("live", "me", 100, 1, 0))
	check("kill starts red hue", 0, [3]int{255, 0, 0})
	check("kill rainbow mid", 500*time.Millisecond, [3]int{0, 255, 255})
	check("kill over", 3*time.Second, alive)
	now = now.Add(4 * time.Second)
	send(pkt("live", "mate", 100, 9, 4))
	check("spectating teammate", 0, red)
	send(pkt("over", "me", 0, 1, 1))
	check("mvp on", 0, [3]int{0, 90, 255})
	check("mvp strobe off half", 100*time.Millisecond, off)
	e.Trigger("kill", now.Add(time.Second))
	check("kill ignored during mvp", time.Second, [3]int{0, 90, 255})
	check("mvp over", 10*time.Second, off)
}

func full(activity, mapPhase, round, win string, mvps int) []byte {
	m := ""
	if mapPhase != "" {
		m = fmt.Sprintf(`"map":{"phase":%q},`, mapPhase)
	}
	return []byte(fmt.Sprintf(`{%s"provider":{"steamid":"me"},"round":{"phase":%q,"win_team":%q},"player":{"steamid":"me","team":"CT","activity":%q,"state":{"health":100},"match_stats":{"kills":0,"mvps":%d}}}`, m, round, win, activity, mvps))
}

func TestRounds(t *testing.T) {
	e := NewEngine(defaultConfig())
	now := time.Unix(1000, 0)
	send := func(b []byte) {
		if err := e.HandleGSI(b, now); err != nil {
			t.Fatal(err)
		}
	}
	send(full("menu", "", "", "", 0))
	if e.base != "menu" || e.Frame(now) == ([3]int{}) || e.Frame(now) == e.Frame(now.Add(2*time.Second)) {
		t.Error("menu rainbow", e.base)
	}
	if e.Frame(now.Add(time.Minute)) != ([3]int{}) {
		t.Error("should go dark when the game goes quiet")
	}
	send(full("menu", "live", "live", "", 0))
	if e.base != "alive" {
		t.Error("pause menu is not the main menu", e.base)
	}
	send(full("playing", "live", "over", "T", 0))
	if e.effect != "" {
		t.Error("enemy win lit up")
	}
	send(full("playing", "live", "live", "", 0))
	send(full("playing", "live", "over", "CT", 0))
	if e.effect != "roundwin" || e.Frame(now) != ([3]int{0, 90, 255}) {
		t.Error("round win", e.effect)
	}
	e.Trigger("kill", now)
	if e.effect != "roundwin" {
		t.Error("kill cut off the win")
	}
	send(full("playing", "live", "over", "CT", 1))
	if e.effect != "mvp" {
		t.Error("mvp should replace round win", e.effect)
	}
	send(full("playing", "live", "over", "CT", 1))
	if e.effect != "mvp" {
		t.Error("win fired twice")
	}
	send(full("playing", "timeout_ct", "freezetime", "", 1))
	if e.base != "off" {
		t.Error("timeout", e.base)
	}
}

func TestSanitize(t *testing.T) {
	c := sanitize(Config{PlayerColor: "nope", Looks: map[string]Look{"kill": {"bad", "zzz", 500, 999, 100}, "arc_ok": {}}})
	if c.PlayerColor != "blue" || c.Looks["kill"] != (Look{"rainbow", "player", 100, 30, 8}) || len(c.Looks) != 7 {
		t.Errorf("%+v", c)
	}
}
