# life-support-2

Home heating tools for a wood stove, running on an OpenWrt router.

| Path | What |
|---|---|
| [`heating/`](heating/) | Pump controller: switches the stove's main and floor-heating circulation pumps through Zigbee plugs, from DS18B20 sensors on a 1-Wire bus. Web page on the LAN, optional remote page on Firebase. |
| repo root | Older single-sensor thermometer with history. Superseded by `heating/`; both use the same 1-Wire adapter, so run only one. |

## Heating controller

**Hardware:** OpenWrt router with USB (tested: TL-WR842N v2, MIPS, 32 MB RAM), powered USB hub, SONOFF ZBDongle-P (Z-Stack 3.x coordinator firmware), USB-serial 1-Wire adapter with 5–6 DS18B20, Zigbee 3.0 on/off plugs rated for the pumps. Wiring: [heating/README.md#hardware](heating/README.md#hardware).

**Requires:** Go 1.22+. No third-party Go modules.

```sh
cd heating
go test ./...
./build.sh                       # heating-mips, for MIPS big-endian routers
GOARCH=mipsle ./build.sh         # little-endian routers (MT7621 etc.)
go run . -sim                    # no hardware: simulated stove, sensors and plugs on http://localhost:8080/
```

**Install on the router:**

```sh
opkg update
opkg install kmod-usb-serial-cp210x kmod-usb-serial-pl2303 ca-bundle
mkdir -p /mnt/usb/heating
# copy heating-mips to /mnt/usb/heating/heating and openwrt/heating.init to /etc/init.d/heating
chmod +x /mnt/usb/heating/heating /etc/init.d/heating
/etc/init.d/heating enable && /etc/init.d/heating start
```

Open `http://<router>:8080/`, assign a role to each sensor, pair the plugs. The first start writes `heating.json` with a random Zigbee network key: back it up, don't commit it.

Control rules, fail-safes, remote access, API and testing on a PC: [heating/README.md](heating/README.md).

## Thermometer (repo root)

Reads one DS18B20 through `digitemp_DS9097` on `/dev/ttyUSB0`, keeps hourly history files and serves a chart on `:8080`.

```sh
go build -o temp-sensor-app . && sudo ./temp-sensor-app
./build_for_router.sh            # MIPS build for the router
```

## License

MIT, see [LICENSE](LICENSE).
