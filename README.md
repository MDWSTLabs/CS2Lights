<p align="center"><img src="docs/img/icon.png" width="128" alt="CS2 Lights icon"></p>
<h1 align="center">CS2 Lights</h1>
<p align="center">Your Bluetooth LED strip, reacting to your Counter-Strike 2 match.<br>Created by <a href="https://www.instagram.com/mdwstlabs/">MDWST Labs</a>.</p>
<p align="center"><a href="https://github.com/MDWSTLabs/CS2Lights/releases/latest"><b>Download for Windows</b></a></p>

![Home screen](docs/img/home.png)

## What the lights do

| When | Default |
|---|---|
| Main menu | Slow rainbow fade |
| Round countdown | Flashing green |
| Alive | Your player color, 60% |
| Dead | Red, full brightness |
| Kill | Fast rainbow, 3 s |
| Round win | Player color pulse, 6 s |
| MVP | Player color strobe, 10 s |

Every effect can be changed in **Program** and tried without the game in **Test**.

**Flashing light warning:** some effects strobe. Switch them to Solid or Off in Program if anyone nearby is sensitive to flashing lights.

## You need

- Windows 10 or 11 with Bluetooth
- An ELK-BLEDOM style Bluetooth LED strip (the kind controlled by the LotusLamp X app)
- Counter-Strike 2 on Steam

## Setup

1. Install `CS2Lights-Setup.msi` from the [latest release](https://github.com/MDWSTLabs/CS2Lights/releases/latest). The installer is not code-signed, so Windows may warn you first.
2. Close the phone app, then use **Pair** to connect your strip.
3. In **Program**, pick your player color and select **Install CS2 game config**.
4. Restart CS2.

The app uses Valve's Game State Integration, where the game sends match status to a program on your own PC. It does not read or change game memory.

## Build from source

Needs Go 1.27 or newer. The installer also needs `wixl` (msitools).

```sh
go test ./...
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "-H windowsgui -s -w" -o dist/CS2Lights.exe .
wixl -a x64 -o dist/CS2Lights-Setup.msi installer.wxs
```

Settings and `log.txt` are kept in `%APPDATA%\CS2Lights`.

## Credits

Font: Saira Semi Condensed ([license](ui/FONT-LICENSE.txt)). Social icons: Simple Icons.

CS2 Lights is not affiliated with or endorsed by Valve. Counter-Strike is a trademark of Valve Corporation.
