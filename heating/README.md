# Heating controller

Switches the wood stove's two circulation pumps through Zigbee plugs, from
DS18B20 temperatures on a 1-Wire bus. One static Go binary with no
third-party dependencies, built for the OpenWrt router (TL-WR842N v2: MIPS,
no FPU, 32 MB RAM). Everything works on the local network without internet.

It replaces the temperature monitor in the repository root. Both use the
same 1-Wire adapter, so only one of them can run at a time.

## What it does

Each pump has an on/off rule. On top of that, a **heating order** chosen in
*Details* (*Heat first: House / Floor / Both*) decides which loop gets the
stove's heat first:

| Heat first | Main pump (radiators, whole house) starts | Floor pump starts |
|---|---|---|
| **House** (default) | when the stove reaches 72 °C | once the fire is steady (stove ≥ 70 °C for 75 % of the last 15 min) **and** the house return pipe has reached 50 °C |
| **Floor** | once the floor pump is running and the floor return has reached 35 °C; straight away if the floor pump is not running | when the stove reaches 72 °C |
| **Both** | when the stove reaches 72 °C | when the stove reaches 72 °C |

The two ready temperatures (50 °C and 35 °C) are under *Settings → Heating
order*. Without a house-return sensor, the floor waits for a steady fire
only. The order decides only which pump starts first. A pump that is already
running is not stopped because the other loop cooled.

The rules that apply in every order:

| Pump | Also needs, to start | Stops when |
|---|---|---|
| Main | house ≤ 21.5 °C | stove < 70 °C or house ≥ 22 °C, each after at least 3 min of running |
| Floor heating | floor return ≤ 37 °C; house ≤ 21.5 °C; rested ≥ 3 min since it last stopped | stove < 70 °C or house ≥ 22 °C (each after 3 min of running); floor return > 40 °C (at once) |

With the floor first, the main pump can wait while the stove keeps heating.
The overheat rule below still starts it at 90 °C.

The page opens on a home screen with just the house temperature, its −/+
target, and the stove temperature (plus any alarm). *Details* opens
everything else: the floor target, both pumps and their modes, the chart,
sensors, plugs, settings and events.

The page has −/+ controls for the two targets: the **house target** (22 °C,
read from the sensor with the room role, e.g. the living room) and the
**floor target** (40 °C on the floor return pipe). Each has a restart band
(0.5 °C and 3 °C). Everything else is under *Settings*. Each pump also has a
manual On/Off mode.

"Stove" is the highest valid reading among the sensors with the stove role,
and the same applies to the floor return; the house is the average of the
room sensors. Each sensor has an **adjust** value (±10 °C) added to every
reading, to calibrate it against a reference thermometer or another sensor.

### When something fails

A wood fire cannot be switched off, so failures fall towards moving water.

| Situation | Main pump | Floor pump |
|---|---|---|
| No valid stove reading for 60 s | **on**, even in manual Off | off |
| Stove ≥ 90 °C | **on**, even in manual Off or a warm house, until it is below 85 °C | normal rules |
| No valid room reading | house target not applied | house target not applied |
| No valid floor-return reading | normal rules | off (manual On still works) |
| Floor return > 40 °C | — | **off**, even in manual On |
| First 60 s after a start | left as it is | left as it is |
| Plug does not answer | retried every 10–60 s; the page raises an alarm | same |
| Controller or router down | the plug keeps its last state | same |
| Internet or Firebase down | no change: control and the schedule run on the router | same |
| Mains power returns | the plug switches **on** if it supports a power-on state | **off** |

The power-on state is written to the plug when you assign it to a pump. The
event log says whether the plug accepted it.

A sensor reading is used only when its CRC is good and it is in range. The
85 °C power-on value is ignored unless the sensor was already near 85 °C, and
a median of the last three readings means one wild reading cannot switch a
pump.

### Heating schedule

*Details → Heating schedule* sets a weekly program, as on a room
thermostat: from each switch time on, the house target is the one set
there, until the next. The −/+ buttons on the home screen then change the
target only until the next switch, and *Back to schedule* undoes that.

- **It runs on the router**, so it works without internet.
- **It needs the right time.** The router has no clock battery. After a power
  cut it only knows the time once NTP has set it, or once its clock agrees
  with Google's servers (when remote access is on). Until then it uses the
  plain house target from Settings, and the home screen says so.
- **It uses the house's time zone**, which the page saves with the schedule.
  OpenWrt has no zone files, so the program carries its own.
- **It only sets the house target.** It cannot light the fire: it decides
  when the pumps may pause because the house is warm enough.

### Languages

English, Lithuanian and Ukrainian, chosen in the page header and remembered
per browser. A link can pick one: `http://<router>:8080/?lang=lt` (or
`?lang=uk`). The controller writes its own messages (pump reasons, alarms,
events, errors) in the page's language. Those messages live in `i18n.go`,
and the page's own text in `ui/index.html`. A test checks that every message
exists in all three languages with the same placeholders. The translations
were written without a native speaker's review.

## Hardware

```
router ── powered USB hub ─┬─ SONOFF ZBDongle-P (CC2652P, Z-Stack 3.x.0 coordinator firmware)
                           └─ USB-serial 1-Wire adapter (passive DS9097 type) ── DS18B20 × 5–6
```

- **1-Wire bus on a plain USB-serial board** (PL2303, CP2102, FT232 with
  TXD/RXD pins). Tested with five sensors in a star, on branches up to 6 m:

  ```
  TXD ──[ about 1.1 kΩ ]──┐
  RXD ────────────────────┴── data of every sensor
  5V  ─────────────────────── +V of every sensor
  GND ─────────────────────── GND of every sensor
  ```

  - **No resistor from data to +V.** The one in series with TXD holds the line
    high and lets the sensors pull it low.
  - **Pick its value by the cable.** Two 2.2 kΩ in parallel worked. A single
    2.2 kΩ was too slow for that cable: half the short pulses never arrived,
    and the bus check then fails with "adapter echo … i/o timeout".
  - **Don't go below about 0.8 kΩ.** A sensor can only pull down about 4 mA.
  - **TXD straight onto the data line** read four sensors cleanly here. It is
    outside the 1-Wire spec, though: the sensors then have to overpower TXD.
  - **Power each sensor from its own +V wire.** The adapter cannot supply the
    extra current parasite power needs, so parasite sensors are converted one
    at a time and are slower.
- **1-Wire bus on a finished DS9097-type adapter** (three screw terminals for
  the sensors). The circuit is inside: wire the sensors to its terminals.
- **Zigbee stick.** Put it on a short USB extension away from the router's
  antennas. Channel 15 sits between Wi-Fi channels 1 and 6; change
  `zigbee_channel` in `heating.json` *before* the first start if your Wi-Fi
  overlaps it. After the network has formed, a new channel means re-pairing
  every plug.
- **Plugs.** Any Zigbee 3.0 on/off plug works, for example an IKEA TRETAKT
  or a SONOFF BASICZBR3. Check the relay rating against the pump.

### Router lights

The router works as a Wi-Fi client with no cables plugged in, so its port
lights are free. The controller uses them as below and leaves the WLAN light
showing the Wi-Fi link to the main router. *Details → Router lights* shows
which light does what, what each shows right now, and lets you choose other
lights: OpenWrt's light names differ between versions, so check them there
the first time.

| Light | Shows | Steady | Slow blink | Fast blink |
|---|---|---|---|---|
| LAN1 | all sensors | every assigned sensor reads | one is missing | no adapter, or none read |
| LAN2 | house pump | running | its plug does not answer or obey | fail-safe or overheat forcing it on |
| LAN3 | floor pump | running | its plug does not answer or obey | fail-safe |
| LAN4 | stove hot | at or above the main pump's stop temperature (70 °C) | | at or above overheat (90 °C) |
| USB | Zigbee | stick and plugs answer | a plug is silent | stick not ready |
| WAN | remote page | connected | cannot reach it | (off: not set up) |
| QSS | attention | (off: all OK) | the page lists a problem | a fail-safe is on |

Blinking is the kernel's timer trigger, so it costs the controller nothing.
Lights it stops using get their old trigger back. OpenWrt's `led` service
may set the port lights back when it restarts; the controller sets them
again within a minute.

### Suggested sensor placement (6 sensors)

| Role | Where | Used for |
|---|---|---|
| Stove flow | hot outlet pipe of the stove, as close as possible | **both pumps** (required) |
| Floor return | return pipe coming back from the floor loop | **floor pump protection** (required) |
| Floor supply | pipe going into the floor loop | display, history |
| House return | return pipe of the radiator (whole-house) loop | **house first**: the floor waits for it to warm up |
| Room | main living area, away from radiators | **house target**: both pumps pause when it is reached |
| Outdoor | north wall, shaded | display, history |

A second sensor on the stove flow pipe is the best use of a spare sensor.
With two stove sensors, one can fail without the main pump going to its
fail-safe.

## Test on a PC first

Wire the hub, the 1-Wire adapter with its sensors and the Zigbee stick
exactly as they will go on the router, plug the hub into a Linux PC (your user
must be in the `dialout` group), and run the test below. Every step runs the
router's own build (linux/mips, from `build.sh`) under QEMU user-mode
emulation, through `router-run.sh`, on one core like the router. The first
time, it fetches `qemu-mips-static` from Ubuntu's `qemu-user-static` package;
this needs no root. The emulation does not reproduce the router's slower CPU,
its total RAM or OpenWrt's USB drivers. The Go memory limit from the config
still applies.

```sh
SENSORS=6 ./laptop-test.sh
```

It does these steps in order:

1. **Lists the USB serial ports** it can see.
2. **Reads every sensor for 30 rounds.** It reports good readings, CRC errors
   and missing sensors per sensor, and checks that the bus search still finds
   all of them every 10 rounds.
3. **Checks the Zigbee stick read-only.** It reports the firmware and whether
   a network is already stored.
4. **Asks before starting the controller,** with its page on
   http://localhost:8080. You can then pair the plugs and assign the sensors.

If other USB serial devices are plugged in (an ESP32 board, a modem), the
controller will not guess which port is which. Name the ports, for example
`ONEWIRE_PORT=/dev/serial/by-id/usb-...`; `-list-ports` shows the names.

When it all works, copy `laptop.json` to the router as `heating.json`, with
the ports set back to `auto`. It carries the Zigbee network key, the paired
plugs and the sensor names, so nothing has to be paired again. The stick
keeps the network itself.

The checks can also be run one at a time: `./router-run.sh -list-ports`,
`./router-run.sh -check-bus [-port …] [-expect 6] [-rounds 30]`,
`./router-run.sh -check-stick [-port …]`.

### Long run with the router's own build

`soak/router-emulator.sh` runs the controller through `router-run.sh`, like
the steps above, against the same real USB hardware, with `laptop.json`'s
16 MB Go memory limit.

`soak/soak.py` uses the controller like an open web page while it runs. Every
30 s it records memory, goroutines, open files and data size to
`laptop-data/soak/`. Stop it with Ctrl+C, or give it `--hours 12`. The report
gives the trend per hour and flags anything that keeps growing, crashes, or
drops out.

## Install on the router

```sh
# on your PC
./build.sh                      # → heating-mips (about 7.6 MB)

# on the router (OpenWrt)
opkg update
opkg install kmod-usb-serial-cp210x kmod-usb-serial-pl2303 ca-bundle
#   cp210x: the ZBDongle-P; pl2303: a Prolific 1-Wire adapter (install the
#   driver for yours: ftdi, ch341, cp210x); ca-bundle: root certificates,
#   for remote access and the outside temperature (about 250 KB)
mkdir -p /mnt/usb/heating
# copy heating-mips there as /mnt/usb/heating/heating, and openwrt/heating.init
# to /etc/init.d/heating; set DIR in it if the stick is mounted elsewhere
chmod +x /mnt/usb/heating/heating /etc/init.d/heating
# stop the old temperature monitor first: it holds the 1-Wire adapter
/etc/init.d/heating enable && /etc/init.d/heating start
logread -e heating
```

The first start writes `heating.json`, which includes a random Zigbee network
key; keep a copy of it. Then open `http://<router>:8080/`:

1. **Sensors:** give each sensor a name and a role. A new sensor shows up by
   itself; press *Search bus* to look straight away. If the alarm says no
   sensor has the stove role, the main pump is running as a fail-safe.
2. **Plugs:** press *Pair a plug*, then hold the plug's button until its light
   blinks (TRETAKT: about 5 s). When it appears, set *Drives* to a pump and
   press *Save*.
3. Watch the event log: each pump decision is listed with its reason.

Ports are found automatically. The Zigbee side takes the stick that reports
itself as ITead/SONOFF; the 1-Wire side takes the other USB serial port. If
that guess is wrong, set `onewire_port` / `zigbee_port` to a `/dev` path or
to `usb:VID:PID[:SERIAL]`. Set `password` in `heating.json` to require it
(HTTP basic auth) for every change.

## Data

- **On the router:** one sample a minute: the chart in RAM keeps 48 h, and
  day files in `data/` keep 14 days. `data/events.log` holds the events and
  is capped at about 512 KB.
- **For a PC in the house:** `GET /api/export?from=UNIX&to=UNIX` returns that
  minute history as CSV (by default the last 24 h). `GET /metrics` returns
  the current values in Prometheus format for Prometheus, VictoriaMetrics or
  Grafana to scrape. The router keeps no long-term archive itself; with
  [remote access](#remote-access) on, Firestore keeps one.

## Remote access

An optional page on Firebase (`cloud/`) shows the same page from anywhere,
after signing in with Google or an e-mail link. The router only ever calls
out, so nothing needs opening on the home network.

There are two ways to have it:

1. **[Use the shared server](#option-1-use-the-shared-server)**, the
   Firebase project the maintainer runs at https://your-project-id.web.app.
   Nothing to set up: builds from this repository connect to it.
2. **[Set up your own](#option-2-set-up-your-own-firebase-project)**
   Firebase project. It is free for a house or two, and your data stays in
   your own Google account.

How it works:

- **Every 5 s the router reads one Firestore document** (every 2 s while a
  remote page is open). It holds the changes made on the remote page, which
  the router runs through its own checks, exactly as if they came from the
  local page. The result goes back together with the new state.
- **It uploads its state** every 5 s while a remote page is open, and every
  5 minutes otherwise. Minute history and events go up every 5 minutes, on
  their own so a catch-up never delays a change, and are kept in Firestore
  with no expiry.
- **The remote page links to the page at home,** at the router's address on
  the home network, which the router reports with its state.
- **What stays local:** pairing plugs, removing them, finding a sensor by
  touch, and deciding who may use the remote page. These need someone at
  home.
- **Stale changes are refused.** A change sent while the router was offline
  is dropped if it is more than 15 minutes old when the router sees it.
- **If the internet or Firebase is down,** nothing changes at home. The
  router retries with a growing pause, up to 5 minutes, and catches up on
  the history it could not send. That works for up to 14 days, as long as
  the history files on the USB stick last.
- **Cost:** about 18,000 reads and 900 writes a day per house, plus about
  2,400 reads and 720 writes an hour while a remote page is open. Firebase's
  free Spark plan allows 50,000 reads and 20,000 writes a day per project.
  No Cloud Functions, and no billing needed.
- **Needs root certificates** on the router: the `ca-bundle` package (see
  [Install on the router](#install-on-the-router)). Without it, the page's
  Remote access section says so.

### Option 1: use the shared server

1. On the local page, open *Details → Remote access*, list the e-mail
   addresses that may use the remote page, and press **Connect**.
2. Open https://your-project-id.web.app and sign in with one of them.

Before relying on it:

- **The maintainer can see your house's data:** temperatures, settings,
  events and the owners' e-mail addresses. The access rules keep other
  users out, but not the project's owner.
- **It is a free, best-effort service** on Firebase's free plan, which every
  house on it shares. At about 18,000 of the 50,000 daily reads per house,
  it has room for about two houses. When a day's reads run out, remote
  access stops for every house on it until the quota resets at midnight
  Pacific time. Heating at home carries on as usual.

If you need it to be dependable or private, set up your own.

### Option 2: set up your own Firebase project

You need a Google account and the Firebase CLI (`npm install -g
firebase-tools`, then `firebase login`).

1. **Project:** create one at https://console.firebase.google.com. Google
   Analytics is not needed, and the free Spark plan is enough.
2. **Database:** *Build → Firestore Database → Create database*, in any
   location, in production mode. Step 5 deploys the access rules.
3. **Sign-in:** *Build → Authentication → Get started → Sign-in method*.
   Enable **Email/Password** together with **Email link (passwordless
   sign-in)**, and **Google**. The controller signs in with its own e-mail
   and password; people sign in with Google or an e-mail link.
4. **Web app:** *Project settings → General → Your apps → Web*. Register
   one, and copy `projectId`, `apiKey`, `authDomain` and `appId` from its
   config into `cloud/project.json`. These values are public; what each
   account may read or write is decided by `cloud/firestore.rules`.
5. **Remote page and rules:**

   ```sh
   cd cloud
   ./build.sh
   firebase deploy --project <your-project-id> --only hosting,firestore:rules
   ```

6. **Controller:** build it again with `./build.sh`, which embeds
   `cloud/project.json`, install it on the router, and connect as in
   option 1. Your remote page is at `https://<your-project-id>.web.app`.

A controller already connected stays with its project after a rebuild:
press **Disconnect**, then **Connect** again to move it.

### Joining from the command line

Instead of pressing Connect, a controller can join from a PC, once per
house. Then copy the resulting `heating.json` to the router:

```sh
./heating -config heating.json -cloud-join -owners you@example.com,partner@example.com
```

`-project` and `-api-key` default to the values in `cloud/project.json`.

Either way, this creates the controller's own account and its house in
Firestore, and saves both in `heating.json`. Change who may use the remote
page under *Details → Remote access* on the local page; it cannot be
changed remotely.

## API

| | |
|---|---|
| `GET /api/state` | everything the page shows |
| `GET /api/history?hours=24` | chart data |
| `POST /api/mode` | `{"pump":"main","mode":"auto"\|"on"\|"off"}` |
| `POST /api/settings` | the `control` object from `heating.json` |
| `POST /api/sensor` | `{"id":"28…","name":"Stove flow","role":"stove","offset":-0.3}` |
| `POST /api/plug` | `{"ieee":"…","name":"…","role":"main"\|"floor"\|""}` |
| `POST /api/pair` | `{"seconds":120}` |
| `POST /api/rescan` | `{}` |
| `POST /api/schedule` | `{"on":true,"zone":"Europe/Vilnius","periods":[{"days":"12345","at":"06:30","target":21}]}`; days 1 = Monday … 7 = Sunday |
| `POST /api/hold` | `{"target":22.5}` until the schedule's next switch; `{"target":0}` goes back to the schedule |
| `POST /api/cloud` | `{"owners":["you@example.com"]}`: who may use the remote page (not accepted remotely) |

Every POST needs `Content-Type: application/json`.

## Test version on the web

`demo/` builds the same program for WebAssembly, with its simulator, so it
runs in a browser with no server. Each visitor gets a private simulation; the
page adds a *Simulation* panel (speed, add wood, overheat, unplug a sensor or
plug).

```sh
demo/build.sh                   # → demo/public
cd demo && firebase deploy --only hosting --project <id> --account <account>
```

## Develop without hardware

```sh
go test ./...
go run . -sim                   # http://localhost:8080, time runs 30× faster
```

`-sim` runs the real program against a simulated stove and house. A
simulated 1-Wire bus and a simulated Zigbee stick with two plugs stand in for
the hardware, and they speak the same wire protocols. Its state goes to
`sim.json` and `sim-data/`. `POST /api/sim` injects faults, for example
`{"sensor":"stove","present":false}`, `{"plug":"main","online":false}` or
`{"stove":95}`.

## Tested on hardware

First tested on 2026-11-02 on a Linux laptop. The hardware was wired as for
the router: a SONOFF ZBDongle-P (Z-Stack 3.x.0, 2.7.1, build 20210708), a
Prolific PL2303 USB-serial adapter with bare DS18B20s, and an IKEA TRETAKT
plug.

- **Proven:**
  - The stick: reset, wake-up, firmware check, and forming the network.
  - Pairing the plug and identifying its make and model.
  - Setting the plug's state after a power cut (the TRETAKT accepts it).
  - Switching the plug and reading its relay back.
  - Search and readings over the 1-Wire bus: five sensors in a star, 30 of
    30 rounds clean, wired as in [Hardware](#hardware).
  - The router's own MIPS build under QEMU, driving the real stick and
    sensors (2026-11-03). It picked up both again by itself after the USB hub
    was unplugged, even when the adapter came back under a new name.
- **Still to prove:**
  - Memory use and behaviour on the router itself (MIPS, 32 MB).
  - A SONOFF BASICZBR3 as the second plug.
  - A long run on the final wiring. The 12-hour soak test started on
    2026-11-03 covers this.

The simulators were written from the same reading of the protocols as the
code. They test the program's logic, not the protocol constants; real
hardware is what proves those.
