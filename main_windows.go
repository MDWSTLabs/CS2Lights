package main

import (
	_ "embed"
	"encoding/base64"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	webview "github.com/jchv/go-webview2"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"tinygo.org/x/bluetooth"
)

//go:embed ui/index.html
var page string

//go:embed ui/logo-app.png
var logoApp []byte

//go:embed ui/logo-mark.png
var logoMark []byte

//go:embed ui/instagram.svg
var iconInstagram string

//go:embed ui/github.svg
var iconGitHub string

//go:embed ui/saira-semi-condensed-latin-500-normal.woff2
var font500 []byte

//go:embed ui/saira-semi-condensed-latin-700-normal.woff2
var font700 []byte

//go:embed ui/saira-semi-condensed-latin-800-normal.woff2
var font800 []byte

const gsiCfg = `"CS2 LED Lights"
{
 "uri" "http://127.0.0.1:3000/"
 "timeout" "5.0"
 "buffer"  "0.1"
 "throttle" "0.1"
 "heartbeat" "10.0"
 "data"
 {
   "provider"            "1"
   "map"                 "1"
   "round"               "1"
   "player_id"           "1"
   "player_state"        "1"
   "player_match_stats"  "1"
 }
}
`

func init() { runtime.LockOSThread() } // the window must stay on the first thread

type Device struct {
	Address string `json:"address"`
	Name    string `json:"name"`
	RSSI    int    `json:"rssi"`
	Likely  bool   `json:"likely"`
}

type State struct {
	Config    Config   `json:"config"`
	Frame     [3]int   `json:"frame"`
	Base      string   `json:"base"`
	Bluetooth string   `json:"bluetooth"` // unknown, on, off
	Link      string   `json:"link"`      // none, connecting, connected, lost
	Scanning  bool     `json:"scanning"`
	Devices   []Device `json:"devices"`
	Message   string   `json:"message"`
	Game      bool     `json:"game"`
}

type App struct {
	engine *Engine
	path   string

	mu        sync.Mutex // guards everything below
	bt        string
	link      string
	scanning  bool
	devices   map[string]Device
	message   string
	serverErr string

	jobs chan func() // Bluetooth work, run one at a time on its own thread

	// Owned by the Bluetooth thread.
	device  bluetooth.Device
	char    bluetooth.DeviceCharacteristic
	open    bool
	last    [3]int
	sent    time.Time
	retryAt time.Time
}

func (a *App) set(f func()) { a.mu.Lock(); defer a.mu.Unlock(); f() }

func (a *App) say(format string, v ...any) {
	s := fmt.Sprintf(format, v...)
	log.Println(s)
	a.set(func() { a.message = s })
}

// ---- Bluetooth thread ----

func (a *App) bluetoothLoop() {
	runtime.LockOSThread()
	if err := bluetooth.DefaultAdapter.Enable(); err != nil {
		a.say("Bluetooth could not start: %v", err)
	}
	if addr := a.savedAddress(); addr != "" {
		a.connect(addr)
	}
	tick := time.NewTicker(50 * time.Millisecond)
	for {
		select {
		case job := <-a.jobs:
			job()
		case <-tick.C:
			a.paint()
		}
	}
}

func (a *App) savedAddress() string {
	a.engine.mu.Lock()
	defer a.engine.mu.Unlock()
	return a.engine.cfg.Address
}

func (a *App) post(job func()) {
	select {
	case a.jobs <- job:
	default:
		a.say("Bluetooth is busy, try again in a moment.")
	}
}

// scan runs for d, or until the wanted address is seen.
func (a *App) scan(d time.Duration, want string) error {
	a.set(func() { a.scanning = true })
	defer a.set(func() { a.scanning = false })
	adapter := bluetooth.DefaultAdapter
	var once sync.Once
	stop := func() { once.Do(func() { _ = adapter.StopScan() }) }
	timer := time.AfterFunc(d, stop)
	defer timer.Stop()
	err := adapter.Scan(func(_ *bluetooth.Adapter, r bluetooth.ScanResult) {
		addr := r.Address.String()
		name := r.LocalName()
		a.set(func() {
			dev := a.devices[addr]
			dev.Address, dev.RSSI = addr, int(r.RSSI)
			if name != "" {
				dev.Name = name
			}
			up := strings.ToUpper(dev.Name)
			for _, p := range []string{"BLED", "ELK", "MELK", "LEDBLE", "LED"} {
				if strings.HasPrefix(up, p) {
					dev.Likely = true
				}
			}
			a.devices[addr] = dev
		})
		if want != "" && strings.EqualFold(addr, want) {
			go stop()
		}
	})
	a.set(func() {
		if err != nil {
			a.bt = "off"
		} else {
			a.bt = "on"
		}
	})
	return err
}

func (a *App) disconnect() {
	if a.open {
		_ = a.device.Disconnect()
		a.open = false
	}
}

func (a *App) connect(address string) bool {
	a.disconnect()
	a.set(func() { a.link = "connecting" })
	fail := func(format string, v ...any) bool {
		a.say(format, v...)
		a.set(func() { a.link = "lost" })
		a.retryAt = time.Now().Add(15 * time.Second)
		return false
	}
	mac, err := bluetooth.ParseMAC(address)
	if err != nil {
		return fail("Bad device address %q", address)
	}
	// Windows often needs to have heard the device recently before it can connect.
	if err := a.scan(6*time.Second, address); err != nil {
		return fail("Bluetooth is off or unavailable. Turn it on in Windows settings.")
	}
	dev, err := bluetooth.DefaultAdapter.Connect(bluetooth.Address{MACAddress: bluetooth.MACAddress{MAC: mac}}, bluetooth.ConnectionParams{})
	if err != nil {
		return fail("Could not connect. Is the strip on and the phone app closed? (%v)", err)
	}
	a.device, a.open = dev, true
	services, err := dev.DiscoverServices([]bluetooth.UUID{bluetooth.New16BitUUID(0xfff0)})
	if err != nil || len(services) == 0 {
		a.disconnect()
		return fail("No LED service (fff0) found. The strip is off, busy or not a supported controller. (%v)", err)
	}
	chars, err := services[0].DiscoverCharacteristics([]bluetooth.UUID{bluetooth.New16BitUUID(0xfff3)})
	if err != nil || len(chars) == 0 {
		a.disconnect()
		return fail("No LED control channel (fff3) found on that device. (%v)", err)
	}
	a.char = chars[0]
	for _, p := range [][]byte{
		{0x7e, 0x00, 0x04, 0xf0, 0x00, 0x01, 0xff, 0x00, 0xef}, // power on
		{0x7e, 0x00, 0x01, 100, 0x00, 0x00, 0x00, 0x00, 0xef},  // controller brightness 100%
	} {
		if err := a.send(p); err != nil {
			a.disconnect()
			return fail("Connected, but writing to the strip failed: %v", err)
		}
	}
	a.sent = time.Time{} // force the next paint
	a.set(func() { a.link = "connected" })
	a.say("Connected to the strip.")
	return true
}

// send writes one packet to the strip. Some controllers only accept one of the two write types.
func (a *App) send(p []byte) (err error) {
	defer func() { // the Bluetooth library can panic if the strip vanishes mid-write
		if r := recover(); r != nil {
			err = fmt.Errorf("bluetooth write failed: %v", r)
		}
	}()
	if _, err = a.char.WriteWithoutResponse(p); err != nil {
		_, err = a.char.Write(p)
	}
	return err
}

func (a *App) write(c [3]int) error {
	return a.send([]byte{0x7e, 0x00, 0x05, 0x03, byte(c[0]), byte(c[1]), byte(c[2]), 0x00, 0xef})
}

func (a *App) paint() {
	if !a.open {
		if addr := a.savedAddress(); addr != "" && !a.retryAt.IsZero() && time.Now().After(a.retryAt) {
			a.connect(addr)
		}
		return
	}
	c := a.engine.Frame(time.Now())
	// Resend every few seconds so a dropped connection gets noticed.
	if c == a.last && time.Since(a.sent) < 3*time.Second {
		return
	}
	if err := a.write(c); err != nil {
		a.disconnect()
		a.say("Lost the strip, retrying: %v", err)
		a.set(func() { a.link = "lost" })
		a.retryAt = time.Now().Add(3 * time.Second)
		return
	}
	a.last, a.sent = c, time.Now()
}

// ---- called from the window (must not block) ----

func (a *App) state() State {
	now := time.Now()
	s := State{Frame: a.engine.Frame(now)}
	a.engine.mu.Lock()
	s.Config, s.Base = a.engine.cfg, a.engine.base
	s.Game = !a.engine.lastPacket.IsZero() && now.Sub(a.engine.lastPacket) < 25*time.Second
	a.engine.mu.Unlock()
	a.mu.Lock()
	defer a.mu.Unlock()
	s.Bluetooth, s.Link, s.Scanning, s.Message = a.bt, a.link, a.scanning, a.message
	if a.serverErr != "" {
		s.Message = a.serverErr
	}
	s.Devices = []Device{}
	for _, d := range a.devices {
		s.Devices = append(s.Devices, d)
	}
	sort.Slice(s.Devices, func(i, j int) bool {
		x, y := s.Devices[i], s.Devices[j]
		if x.Likely != y.Likely {
			return x.Likely
		}
		if (x.Name != "") != (y.Name != "") {
			return x.Name != ""
		}
		return x.Address < y.Address
	})
	return s
}

func (a *App) update(f func(*Config)) error {
	a.engine.mu.Lock()
	c := a.engine.cfg
	f(&c)
	c = sanitize(c)
	a.engine.cfg = c
	a.engine.mu.Unlock()
	return saveConfig(a.path, c)
}

// ---- CS2 ----

func (a *App) serveGame() {
	l, err := net.Listen("tcp", "127.0.0.1:3000")
	if err != nil {
		a.set(func() {
			a.serverErr = "Port 3000 is in use. Close the old script or other copy of this app, then reopen."
		})
		return
	}
	_ = http.Serve(l, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			if body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20)); err == nil {
				_ = a.engine.HandleGSI(body, time.Now())
			}
		}
	}))
}

func installGameConfig() (string, error) {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Valve\Steam`, registry.QUERY_VALUE)
	if err != nil {
		return "", fmt.Errorf("Steam was not found")
	}
	defer k.Close()
	steam, _, err := k.GetStringValue("SteamPath")
	if err != nil {
		return "", fmt.Errorf("Steam was not found")
	}
	libs := []string{steam}
	if b, err := os.ReadFile(filepath.Join(steam, "steamapps", "libraryfolders.vdf")); err == nil {
		for _, m := range regexp.MustCompile(`"path"\s+"([^"]+)"`).FindAllStringSubmatch(string(b), -1) {
			libs = append(libs, strings.ReplaceAll(m[1], `\\`, `\`))
		}
	}
	for _, lib := range libs {
		dir := filepath.Join(lib, "steamapps", "common", "Counter-Strike Global Offensive", "game", "csgo", "cfg")
		if st, err := os.Stat(dir); err == nil && st.IsDir() {
			p := filepath.Join(dir, "gamestate_integration_ledlights.cfg")
			return p, os.WriteFile(p, []byte(gsiCfg), 0o644)
		}
	}
	return "", fmt.Errorf("CS2 was not found in your Steam libraries")
}

// ---- window ----

func messageBox(text string) {
	t, _ := windows.UTF16PtrFromString(text)
	c, _ := windows.UTF16PtrFromString("CS2 Lights")
	_, _ = windows.MessageBox(0, t, c, windows.MB_ICONERROR)
}

func main() {
	a := &App{path: configPath(), bt: "unknown", link: "none", devices: map[string]Device{}, jobs: make(chan func(), 4)}
	a.engine = NewEngine(loadConfig(a.path))
	_ = os.MkdirAll(filepath.Dir(a.path), 0o755)
	if f, err := os.Create(filepath.Join(filepath.Dir(a.path), "log.txt")); err == nil {
		log.SetOutput(f)
		defer f.Close()
	}

	// Sharp text on scaled displays.
	user32 := windows.NewLazySystemDLL("user32.dll")
	_, _, _ = user32.NewProc("SetProcessDPIAware").Call()
	dpi, _, _ := user32.NewProc("GetDpiForSystem").Call()
	if dpi == 0 {
		dpi = 96
	}

	w := webview.NewWithOptions(webview.WebViewOptions{
		AutoFocus: true,
		DataPath:  filepath.Join(filepath.Dir(a.path), "webview"),
		WindowOptions: webview.WindowOptions{
			Title: "CS2 Lights", Width: uint(960 * dpi / 96), Height: uint(720 * dpi / 96), Center: true, IconId: 1,
		},
	})
	if w == nil {
		messageBox("The Microsoft Edge WebView2 Runtime is missing. Install it from Microsoft, then open CS2 Lights again.")
		return
	}
	defer w.Destroy()

	go a.bluetoothLoop()
	go a.serveGame()

	bind := func(name string, f any) {
		if err := w.Bind(name, f); err != nil {
			log.Fatal(err)
		}
	}
	bind("getState", func() State { return a.state() })
	bind("saveSettings", func(player string, looks map[string]Look) error {
		return a.update(func(c *Config) {
			c.PlayerColor = player
			c.Looks = looks
		})
	})
	bind("resetSettings", func() error {
		return a.update(func(c *Config) { c.PlayerColor, c.Looks = "blue", defaultLooks() })
	})
	bind("testEffect", func(name string) {
		switch name {
		case "kill", "roundwin", "mvp":
			a.engine.Trigger(name, time.Now())
		case "menu", "countdown", "alive", "dead", "off":
			a.engine.SetBase(name)
		}
	})
	bind("stopTest", func() { a.engine.Stop() })
	bind("scanDevices", func() {
		a.post(func() {
			a.set(func() { a.devices = map[string]Device{} })
			if err := a.scan(8*time.Second, ""); err != nil {
				a.say("Bluetooth is off or unavailable. Turn it on in Windows settings. (%v)", err)
			} else {
				a.say("Scan finished.")
			}
		})
	})
	bind("pairDevice", func(address, name string) {
		a.post(func() {
			if a.connect(address) {
				if err := a.update(func(c *Config) { c.Address, c.DeviceName = address, name }); err != nil {
					a.say("Paired, but could not save it: %v", err)
				}
				for i := 0; i < 3; i++ { // green blink to confirm
					_ = a.write([3]int{0, 255, 0})
					time.Sleep(200 * time.Millisecond)
					_ = a.write([3]int{})
					time.Sleep(200 * time.Millisecond)
				}
				a.sent = time.Time{}
			}
		})
	})
	bind("forgetDevice", func() {
		a.post(func() {
			a.disconnect()
			a.retryAt = time.Time{}
			_ = a.update(func(c *Config) { c.Address, c.DeviceName = "", "" })
			a.set(func() { a.link = "none" })
			a.say("Strip forgotten.")
		})
	})
	bind("installConfig", func() (string, error) { return installGameConfig() })
	bind("openLink", func(which string) {
		// Only these two fixed addresses can ever be opened.
		url := map[string]string{
			"instagram": "https://www.instagram.com/mdwstlabs/",
			"github":    "https://github.com/MDWSTLabs",
		}[which]
		if url == "" {
			return
		}
		verb, _ := windows.UTF16PtrFromString("open")
		target, _ := windows.UTF16PtrFromString(url)
		if err := windows.ShellExecute(0, verb, target, nil, nil, windows.SW_SHOWNORMAL); err != nil {
			a.say("Could not open %s: %v", url, err)
		}
	})
	bind("exitApp", func() { w.Terminate() })

	b64 := base64.StdEncoding.EncodeToString
	w.SetHtml(strings.NewReplacer("__LOGO__", b64(logoApp), "__MARK__", b64(logoMark), "__IG__", iconInstagram, "__GH__", iconGitHub, "__F500__", b64(font500), "__F700__", b64(font700), "__F800__", b64(font800)).Replace(page))
	w.Run()

	// Turn the strip off on the way out, without hanging if Bluetooth is stuck.
	done := make(chan struct{})
	select {
	case a.jobs <- func() {
		if a.open {
			_ = a.write([3]int{})
			time.Sleep(150 * time.Millisecond)
			a.disconnect()
		}
		close(done)
		select {} // stop painting
	}:
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
	default:
	}
}
