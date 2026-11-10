package main

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"heating/internal/onewire"
	"heating/internal/znp"
)

// Msg is text for the page, kept as a key and arguments so it can be written
// out in any of the page's languages. Logs and the event file use English.
type Msg struct {
	Key  string
	Args []any
}

func M(key string, args ...any) Msg { return Msg{key, args} }

// Argument types with their own formatting.
type (
	deg float64       // a measured temperature: one decimal
	dur time.Duration // time left: m:ss
)

var languages = []string{"en", "lt", "uk"}

func pickLang(s string) string {
	for _, l := range languages {
		if s == l {
			return l
		}
	}
	return "en"
}

func (m Msg) String() string { return m.In("en") }

// In formats the message in a language; "{n}" stands for argument n. A key
// with no catalog entry is shown as it is (events read back from the log file).
func (m Msg) In(lang string) string {
	tmpl, ok := catalog[lang][m.Key]
	if !ok {
		if tmpl, ok = catalog["en"][m.Key]; !ok {
			return m.Key
		}
	}
	var b strings.Builder
	for i := 0; i < len(tmpl); i++ {
		if tmpl[i] == '{' && i+2 < len(tmpl) && tmpl[i+2] == '}' && tmpl[i+1] >= '0' && tmpl[i+1] <= '9' {
			if n := int(tmpl[i+1] - '0'); n < len(m.Args) {
				b.WriteString(formatArg(m.Args[n], lang))
			}
			i += 2
			continue
		}
		b.WriteByte(tmpl[i])
	}
	return b.String()
}

func formatArg(a any, lang string) string {
	var s string
	switch v := a.(type) {
	case Msg:
		return v.In(lang)
	case deg:
		s = strconv.FormatFloat(float64(v), 'f', 1, 64)
	case float64:
		s = strconv.FormatFloat(v, 'f', -1, 64)
	case dur:
		d := time.Duration(v).Round(time.Second)
		return fmt.Sprintf("%d:%02d", int(d.Minutes()), int(d.Seconds())%60)
	case error:
		return asMsg(v).In(lang)
	default:
		return fmt.Sprint(v)
	}
	if lang != "en" { // Lithuanian and Ukrainian write a decimal comma
		s = strings.Replace(s, ".", ",", 1)
	}
	return s
}

// msgErr is an error whose message can be translated.
type msgErr struct{ Msg }

func (e msgErr) Error() string { return e.Msg.String() }

func errMsg(key string, args ...any) error { return msgErr{M(key, args...)} }

// asMsg finds the translatable message for an error.
func asMsg(err error) Msg {
	var me msgErr
	var se znp.StatusError
	switch {
	case err == nil:
		return Msg{}
	case errors.As(err, &me):
		return me.Msg
	case errors.As(err, &se):
		return M("plug.no_ack", fmt.Sprintf("0x%02X", byte(se)))
	case errors.Is(err, onewire.ErrNoData):
		return M("sensor.no_answer")
	case errors.Is(err, onewire.ErrCRC):
		return M("sensor.crc")
	case errors.Is(err, onewire.ErrNoPresence):
		return M("bus.empty")
	case errors.Is(err, onewire.ErrShorted):
		return M("bus.shorted")
	case errors.Is(err, onewire.ErrSearchLost):
		return M("bus.search_lost")
	}
	return M("error", err.Error())
}

var catalog = map[string]map[string]string{
	"en": {
		"v.leds":                 "unknown light, or one light chosen twice",
		"leds.test_failed":       "could not set the light: {0}",
		"ev.leds":                "Router lights changed",
		"v.test_version":         "the test version cannot connect to the remote page",
		"v.trend":                "the trend arrows must look back 2 to 120 minutes",
		"cloud.no_certs":         "the router has no root certificates for secure connections: install the ca-bundle package",
		"cloud.history_err":      "history upload failing: {0}",
		"v.location":             "the location must be a latitude of -90 to 90 and a longitude of -180 to 180",
		"v.cloud_joined":         "this controller is already connected; disconnect it first",
		"v.owners_none":          "add at least one e-mail address",
		"cloud.join_failed":      "could not connect: {0}",
		"cloud.no_project":       "this build has no Firebase project: set one up as Remote access in the README describes, then build again",
		"ev.location":            "Location set to {0}",
		"ev.location_cleared":    "Location removed",
		"ev.cloud_joined":        "Connected to the remote page; allowed in: {0}",
		"ev.cloud_left":          "Disconnected from the remote page",
		"v.periods":              "the schedule can have at most {0} switch times",
		"v.period":               "each switch time needs a time of day (HH:MM) and at least one weekday",
		"v.period_target":        "the schedule's temperatures must be 5 to 30 °C",
		"v.schedule_empty":       "add a switch time before turning the schedule on",
		"v.zone":                 "unknown time zone: {0}",
		"v.hold":                 "the temporary target must be 5 to 30 °C",
		"v.no_schedule":          "the schedule is not running, so there is nothing to override",
		"v.owner":                "not an e-mail address: {0}",
		"v.owners":               "at most 10 e-mail addresses",
		"v.no_cloud":             "remote access is not set up on this controller",
		"ev.schedule_on":         "Heating schedule turned on",
		"ev.schedule_off":        "Heating schedule turned off",
		"ev.schedule_set":        "Heating schedule changed",
		"ev.hold":                "House target set to {0} °C until {1}",
		"ev.hold_end":            "Back to the heating schedule",
		"ev.owners":              "Remote access allowed for: {0}",
		"ev.remote":              "Remote change by {0}: {1}",
		"ev.cloud_ok":            "Connected to the remote service",
		"ev.cloud_lost":          "Remote service not reachable: {0}",
		"cloud.connecting":       "connecting",
		"cloud.ok":               "connected",
		"cloud.error":            "no connection: {0}",
		"cloud.foreign":          "this house's record belongs to another controller",
		"cloud.expired":          "not applied: the controller was offline for more than 15 minutes after it was sent",
		"cloud.local_only":       "this can only be done on the page at home",
		"bus.search_lost":        "a bus search lost track of the sensors (noise, or a sensor dropping off)",
		"v.identify":             "the time must be 0 to 600 seconds",
		"c.floor_ready":          "floor warmed up: floor return {0} °C reached {1} °C",
		"c.house_first":          "house first: house return {0} °C, floor heating starts at {1} °C",
		"c.floor_first":          "floor first: floor return {0} °C, house heating starts at {1} °C",
		"c.house_ready":          "house warmed up: house return {0} °C reached {1} °C",
		"role.house_return":      "house return",
		"a.no_role.house_return": "No sensor has the house return role, so floor heating does not wait for the house",
		"v.priority":             "the heating order must be house, floor or both",
		"v.house_ready":          "the house return ready temperature must be 20 to 80 °C",
		"v.floor_ready":          "the floor return ready temperature must be at least 15 °C and below the floor target",
		"ev.priority":            "Heating order set to: {0}",
		"prio.house":             "the whole house first",
		"prio.floor":             "the floor first",
		"prio.both":              "both together",
		"error":                  "{0}",

		"c.wait_first_stove": "waiting for the first stove reading",
		"c.failsafe":         "no valid stove reading, running as a fail-safe",
		"c.overheat":         "stove {0} °C: overheat limit {1} °C, runs until below {2} °C",
		"c.manual_on":        "manual: on",
		"c.manual_off":       "manual: off",
		"c.manual_off_blind": "manual: off, without a stove reading (the radiators run by gravity only)",
		"c.failsafe_hot":     "the stove sensor failed while the stove was overheating: running as a fail-safe, even in manual Off",
		"c.stove_dropped":    "stove {0} °C dropped below {1} °C",
		"c.house_reached":    "house {0} °C reached its {1} °C target",
		"c.stove_running":    "stove {0} °C; stops below {1} °C",
		"c.min_run":          "{0}; minimum run time, {1} left",
		"c.house_warm":       "house {0} °C is warm enough; heating resumes at or below {1} °C",
		"c.stove_reached":    "stove {0} °C reached {1} °C",
		"c.stove_starts_at":  "stove {0} °C; starts at {1} °C",
		"c.manual_on_hot":    "manual on overridden: floor return {0} °C is above the {1} °C floor target",
		"c.wait_first":       "waiting for the first readings",
		"c.no_stove":         "no valid stove reading",
		"c.no_floor_ret":     "no valid floor return reading, so the floor cannot be protected",
		"c.floor_hot":        "floor return {0} °C is above the {1} °C floor target",
		"c.floor_running":    "stove {0} °C, floor return {1} °C",
		"c.floor_restart":    "floor return {0} °C; restarts at or below {1} °C",
		"c.needs_steady":     "stove {0} °C; needs {1} °C and a steady fire",
		"c.watching":         "watching the fire: needs {0} minutes of stove readings",
		"c.not_steady":       "stove at or above {0} °C for {1}% of the last {2} min; needs {3}%",
		"c.min_rest":         "minimum rest time, {0} left",
		"c.steady":           "steady fire: at or above {0} °C for {1}% of the last {2} min",

		"pump.main": "Main pump", "pump.floor": "Floor pump",
		"role.": "no role", "role.stove": "stove", "role.stove_return": "stove return", "role.floor_supply": "floor supply",
		"role.floor_return": "floor return", "role.room": "room", "role.outdoor": "outdoor",
		"w.ON": "ON", "w.OFF": "OFF",

		"a.bus":                  "1-Wire bus: {0}",
		"a.zigbee":               "Zigbee: {0}",
		"a.no_role.stove":        "No sensor has the stove role, so the main pump runs as a fail-safe",
		"a.no_role.floor_return": "No sensor has the floor return role, so the floor pump stays off",
		"a.no_role.room":         "No sensor has the room role, so the house target is not applied",
		"a.sensor_bad":           "Sensor {0} ({1}) has no valid reading: {2}",
		"a.pump_forced":          "{0}: {1}",
		"a.no_plug":              "{0}: no plug is assigned",
		"a.plug_silent":          "{0}: the plug is not answering",
		"a.plug_mismatch":        "{0}: the plug is {1} but should be {2}",
		"sensor.no_reading_yet":  "no reading yet",
		"sensor.no_answer":       "sensor did not answer",
		"sensor.crc":             "garbled reading (CRC error)",
		"sensor.range":           "reading {0} °C is out of range",
		"sensor.power_on":        "85 °C power-on value, ignored",
		"bus.empty":              "no sensor answers on the bus",
		"bus.shorted":            "data line held low (short circuit or missing pull-up resistor)",
		"zb.starting":            "starting",
		"zb.ready":               "ready",
		"zb.no_stick":            "no stick: {0}",
		"zb.start_failed":        "start failed: {0}",
		"zb.reconnecting":        "reconnecting: {0}",
		"plug.no_ack":            "no acknowledgement (status {0})",
		"plug.no_reply":          "no reply",
		"ev.new_sensor":          "New sensor {0} on the bus; give it a name and a role",
		"ev.pump_change":         "{0} {1}: {2}",
		"ev.started":             "Controller started ({0})",
		"ev.mode_sim":            "simulation",
		"ev.mode_hw":             "hardware",
		"ev.stopping":            "Controller stopping; the plugs keep their state until it runs again",
		"ev.adapter_failed":      "1-Wire adapter {0} failed: {1}; reopening",
		"ev.parasite":            "A sensor runs on parasite power; converting one at a time",
		"ev.zb_start_failed":     "Zigbee stick on {0} did not start: {1}",
		"ev.zb_ready":            "Zigbee coordinator ready on {0} ({1}, channel {2})",
		"ev.zb_lost":             "Zigbee link lost: {0}",
		"ev.zb_joining":          "Zigbee device {0} is joining",
		"ev.zb_left":             "Zigbee device {0} left the network",
		"ev.zb_state":            "Zigbee coordinator state changed to {0}",
		"ev.interview_failed":    "Zigbee device {0} joined but did not answer the interview: {1}",
		"ev.new_switch":          "New Zigbee device {0}: {1} {2}, an on/off switch",
		"ev.new_other":           "New Zigbee device {0}: {1} {2}, not an on/off switch, so it cannot drive a pump",
		"ev.plug_back":           "{0}: the plug answers again",
		"ev.plug_silent":         "{0}: the plug did not answer: {1}",
		"ev.plug_moved":          "{0}: the plug moved to address {1}",
		"ev.poweron_failed":      "Plug {0}: could not set its power-on state: {1}",
		"ev.poweron_unsupported": "Plug {0} does not support a power-on state; after a power cut it uses its own default",
		"ev.poweron_on":          "Plug {0} will switch on when power returns",
		"ev.poweron_off":         "Plug {0} will stay off when power returns",
		"ev.pairing":             "Pairing open for {0} s: hold the plug's button until its light blinks",
		"ev.mode_set":            "{0} set to {1} from the web page",
		"mode.auto":              "automatic",
		"mode.on":                "manual ON",
		"mode.off":               "manual OFF",
		"ev.settings":            "Control settings changed from the web page",
		"ev.sensor_set":          "Sensor {0} is now \"{1}\" ({2}, adjusted {3} °C)",
		"ev.plug_drives":         "Plug {0} now drives: {1}",
		"ev.plug_unused":         "Plug {0} no longer drives a pump",
		"ev.plug_removed":        "Plug {0} removed from the list (it stays in the Zigbee network until reset)",
		"v.main":                 "main pump: the stop temperature must be at least 30 °C and below the start temperature",
		"v.overheat":             "the overheat limit must be above the start temperature and at most 110 °C",
		"v.floor":                "floor heating: the target must be 20 to 55 °C and the restart band 0.5 to 10 °C",
		"v.house":                "house: the target must be 5 to 30 °C and the restart band 0.1 to 3 °C",
		"v.window":               "the steady-fire window must be 2 to 120 minutes",
		"v.share":                "the steady-fire share must be more than 0 and at most 100 %",
		"v.minrun":               "minimum run and rest times must be 0 to 60 minutes",
		"v.timeout":              "the sensor timeout must be 10 to 600 s",
		"v.interval":             "the read interval must be 2 to 60 s and at most half the sensor timeout",
		"v.pump":                 "unknown pump",
		"v.mode":                 "mode must be auto, on or off",
		"v.role":                 "unknown role",
		"v.name":                 "the name is too long",
		"v.offset":               "the adjustment must be -10 to +10 °C",
		"v.sensor":               "unknown sensor",
		"v.plug_role":            "a plug can drive the main pump, the floor pump or nothing",
		"v.plug":                 "unknown plug",
		"v.no_switch":            "this device has no on/off switch",
		"v.pair_time":            "pairing time must be 10 to 254 seconds",
		"v.zb_not_ready":         "the Zigbee stick is not ready",
	},
	"lt": {
		"v.leds":                 "nežinoma lemputė, arba ta pati lemputė pasirinkta du kartus",
		"leds.test_failed":       "nepavyko valdyti lemputės: {0}",
		"ev.leds":                "Maršrutizatoriaus lemputės pakeistos",
		"v.test_version":         "bandomoji versija negali prisijungti prie nuotolinio puslapio",
		"v.trend":                "krypties rodyklės turi žiūrėti atgal nuo 2 iki 120 minučių",
		"cloud.no_certs":         "maršrutizatoriuje nėra šakninių sertifikatų saugiems ryšiams: įdiekite paketą ca-bundle",
		"cloud.history_err":      "nepavyksta įkelti istorijos: {0}",
		"v.location":             "vietos platuma turi būti nuo -90 iki 90, o ilguma nuo -180 iki 180",
		"v.cloud_joined":         "šis valdiklis jau prijungtas; pirmiausia jį atjunkite",
		"v.owners_none":          "pridėkite bent vieną el. pašto adresą",
		"cloud.join_failed":      "nepavyko prisijungti: {0}",
		"cloud.no_project":       "šioje versijoje nėra Firebase projekto: susikurkite jį, kaip aprašyta README skyriuje „Remote access“, ir sukompiliuokite iš naujo",
		"ev.location":            "Vieta nustatyta: {0}",
		"ev.location_cleared":    "Vieta pašalinta",
		"ev.cloud_joined":        "Prijungta prie nuotolinio puslapio; leidžiama: {0}",
		"ev.cloud_left":          "Atjungta nuo nuotolinio puslapio",
		"v.periods":              "tvarkaraštyje gali būti ne daugiau kaip {0} perjungimų",
		"v.period":               "kiekvienam perjungimui reikia laiko (VV:MM) ir bent vienos savaitės dienos",
		"v.period_target":        "tvarkaraščio temperatūros turi būti nuo 5 iki 30 °C",
		"v.schedule_empty":       "prieš įjungiant tvarkaraštį pridėkite bent vieną perjungimą",
		"v.zone":                 "nežinoma laiko juosta: {0}",
		"v.hold":                 "laikina temperatūra turi būti nuo 5 iki 30 °C",
		"v.no_schedule":          "tvarkaraštis neveikia, tad nėra ko laikinai keisti",
		"v.owner":                "ne el. pašto adresas: {0}",
		"v.owners":               "ne daugiau kaip 10 el. pašto adresų",
		"v.no_cloud":             "nuotolinė prieiga šiame valdiklyje nenustatyta",
		"ev.schedule_on":         "Šildymo tvarkaraštis įjungtas",
		"ev.schedule_off":        "Šildymo tvarkaraštis išjungtas",
		"ev.schedule_set":        "Šildymo tvarkaraštis pakeistas",
		"ev.hold":                "Namų temperatūra nustatyta {0} °C iki {1}",
		"ev.hold_end":            "Grįžta prie šildymo tvarkaraščio",
		"ev.owners":              "Nuotolinė prieiga leista: {0}",
		"ev.remote":              "Nuotolinis pakeitimas ({0}): {1}",
		"ev.cloud_ok":            "Prisijungta prie nuotolinės paslaugos",
		"ev.cloud_lost":          "Nuotolinė paslauga nepasiekiama: {0}",
		"cloud.connecting":       "jungiamasi",
		"cloud.ok":               "prisijungta",
		"cloud.error":            "nėra ryšio: {0}",
		"cloud.foreign":          "šio namo įrašas priklauso kitam valdikliui",
		"cloud.expired":          "nepritaikyta: išsiuntus valdiklis buvo neprisijungęs ilgiau nei 15 minučių",
		"cloud.local_only":       "tai galima padaryti tik namų puslapyje",
		"bus.search_lost":        "magistralės paieška pametė jutiklius (trukdžiai arba atsijungiantis jutiklis)",
		"v.identify":             "laikas turi būti 0–600 s",
		"c.floor_ready":          "grindys įšilo: grindų grįžtamasis {0} °C pasiekė {1} °C",
		"c.house_first":          "pirmiausia namai: namų grįžtamasis {0} °C, grindų šildymas įsijungs nuo {1} °C",
		"c.floor_first":          "pirmiausia grindys: grindų grįžtamasis {0} °C, namų šildymas įsijungs nuo {1} °C",
		"c.house_ready":          "namai įšilo: namų grįžtamasis {0} °C pasiekė {1} °C",
		"role.house_return":      "namų grįžtamasis",
		"a.no_role.house_return": "Nė vienam jutikliui nepriskirtas namų grįžtamasis vanduo, todėl grindų šildymas nelaukia, kol įšils namai",
		"v.priority":             "šildymo eiliškumas turi būti: namai, grindys arba abu",
		"v.house_ready":          "namų grįžtamojo paruošimo temperatūra turi būti 20–80 °C",
		"v.floor_ready":          "grindų grįžtamojo paruošimo temperatūra turi būti ne mažesnė kaip 15 °C ir žemesnė už grindų norimą",
		"ev.priority":            "Šildymo eiliškumas: {0}",
		"prio.house":             "pirmiausia visi namai",
		"prio.floor":             "pirmiausia grindys",
		"prio.both":              "abu kartu",
		"c.wait_first_stove":     "laukiama pirmojo katilo matavimo",
		"c.failsafe":             "nėra katilo matavimo, veikia saugumo sumetimais",
		"c.overheat":             "katilas {0} °C: perkaitimo riba {1} °C, veiks, kol nukris žemiau {2} °C",
		"c.manual_on":            "rankiniu būdu: įjungta",
		"c.manual_off":           "rankiniu būdu: išjungta",
		"c.manual_off_blind":     "rankiniu būdu: išjungta, nors nėra katilo matavimo (radiatoriai šyla tik savitaka)",
		"c.failsafe_hot":         "katilo jutiklis sugedo katilui perkaitus: veikia saugumo sumetimais, net rankiniu būdu išjungus",
		"c.stove_dropped":        "katilas {0} °C – nukrito žemiau {1} °C",
		"c.house_reached":        "namuose {0} °C – pasiekta norima {1} °C",
		"c.stove_running":        "katilas {0} °C; išsijungs žemiau {1} °C",
		"c.min_run":              "{0}; minimalus veikimo laikas, liko {1}",
		"c.house_warm":           "namuose {0} °C – pakankamai šilta; šildymas atsinaujins, kai nukris iki {1} °C",
		"c.stove_reached":        "katilas {0} °C – pasiekė {1} °C",
		"c.stove_starts_at":      "katilas {0} °C; įsijungs nuo {1} °C",
		"c.manual_on_hot":        "rankinis įjungimas atšauktas: grindų grįžtamasis vanduo {0} °C viršija norimą {1} °C",
		"c.wait_first":           "laukiama pirmųjų matavimų",
		"c.no_stove":             "nėra katilo matavimo",
		"c.no_floor_ret":         "nėra grindų grįžtamojo vandens matavimo, todėl grindų apsaugoti negalima",
		"c.floor_hot":            "grindų grįžtamasis vanduo {0} °C viršija norimą {1} °C",
		"c.floor_running":        "katilas {0} °C, grindų grįžtamasis {1} °C",
		"c.floor_restart":        "grindų grįžtamasis {0} °C; vėl įsijungs, kai nukris iki {1} °C",
		"c.needs_steady":         "katilas {0} °C; reikia {1} °C ir stabilaus degimo",
		"c.watching":             "stebimas degimas: reikia {0} min. katilo matavimų",
		"c.not_steady":           "katilas ≥ {0} °C {1} % paskutinių {2} min.; reikia {3} %",
		"c.min_rest":             "minimali pertrauka, liko {0}",
		"c.steady":               "stabilus degimas: ≥ {0} °C {1} % paskutinių {2} min.",

		"pump.main": "Pagrindinis siurblys", "pump.floor": "Grindų siurblys",
		"role.": "be paskirties", "role.stove": "katilas", "role.stove_return": "katilo grįžtamasis", "role.floor_supply": "grindų paduodamasis",
		"role.floor_return": "grindų grįžtamasis", "role.room": "patalpa", "role.outdoor": "lauke",
		"w.ON": "ĮJUNGTAS", "w.OFF": "IŠJUNGTAS",

		"a.bus":                  "1-Wire magistralė: {0}",
		"a.no_role.stove":        "Nė vienam jutikliui nepriskirtas katilas, todėl pagrindinis siurblys veikia saugumo sumetimais",
		"a.no_role.floor_return": "Nė vienam jutikliui nepriskirtas grindų grįžtamasis vanduo, todėl grindų siurblys išjungtas",
		"a.no_role.room":         "Nė vienam jutikliui nepriskirta patalpa, todėl norima namų temperatūra netaikoma",
		"a.sensor_bad":           "Jutiklis {0} ({1}) neturi tinkamo matavimo: {2}",
		"a.no_plug":              "{0}: nepriskirtas kištukas",
		"a.plug_silent":          "{0}: kištukas neatsako",
		"a.plug_mismatch":        "{0}: kištukas {1}, bet turėtų būti {2}",
		"sensor.no_reading_yet":  "dar nėra matavimo",
		"sensor.no_answer":       "jutiklis neatsakė",
		"sensor.crc":             "sugadintas matavimas (CRC klaida)",
		"sensor.range":           "matavimas {0} °C už leistinų ribų",
		"sensor.power_on":        "85 °C įsijungimo reikšmė, ignoruojama",
		"bus.empty":              "magistralėje neatsako nė vienas jutiklis",
		"bus.shorted":            "duomenų linija prispausta (trumpasis jungimas arba nėra rezistoriaus)",
		"zb.starting":            "paleidžiama",
		"zb.ready":               "paruošta",
		"zb.no_stick":            "nėra Zigbee adapterio: {0}",
		"zb.start_failed":        "nepavyko paleisti: {0}",
		"zb.reconnecting":        "jungiamasi iš naujo: {0}",
		"plug.no_ack":            "nėra patvirtinimo (būsena {0})",
		"plug.no_reply":          "neatsako",
		"ev.new_sensor":          "Magistralėje naujas jutiklis {0}; suteikite jam pavadinimą ir paskirtį",
		"ev.started":             "Valdiklis paleistas ({0})",
		"ev.mode_sim":            "simuliacija",
		"ev.mode_hw":             "įranga",
		"ev.stopping":            "Valdiklis stabdomas; kištukai išlaiko būseną, kol jis vėl veiks",
		"ev.adapter_failed":      "1-Wire adapterio {0} klaida: {1}; atidaroma iš naujo",
		"ev.parasite":            "Jutiklis maitinamas parazitiniu būdu; matuojama po vieną",
		"ev.zb_start_failed":     "Zigbee adapteris {0} nepasileido: {1}",
		"ev.zb_ready":            "Zigbee koordinatorius paruoštas: {0} ({1}, kanalas {2})",
		"ev.zb_lost":             "Zigbee ryšys nutrūko: {0}",
		"ev.zb_joining":          "Jungiasi Zigbee įrenginys {0}",
		"ev.zb_left":             "Zigbee įrenginys {0} paliko tinklą",
		"ev.zb_state":            "Zigbee koordinatoriaus būsena pasikeitė į {0}",
		"ev.interview_failed":    "Zigbee įrenginys {0} prisijungė, bet neatsakė į užklausą: {1}",
		"ev.new_switch":          "Naujas Zigbee įrenginys {0}: {1} {2}, jungiklis",
		"ev.new_other":           "Naujas Zigbee įrenginys {0}: {1} {2}, ne jungiklis, todėl negali valdyti siurblio",
		"ev.plug_back":           "{0}: kištukas vėl atsako",
		"ev.plug_silent":         "{0}: kištukas neatsakė: {1}",
		"ev.plug_moved":          "{0}: kištuko adresas pasikeitė į {1}",
		"ev.poweron_failed":      "Kištukas {0}: nepavyko nustatyti būsenos grįžus elektrai: {1}",
		"ev.poweron_unsupported": "Kištukas {0} nepalaiko būsenos grįžus elektrai nustatymo; dingus elektrai jis elgsis pagal gamyklinį nustatymą",
		"ev.poweron_on":          "Kištukas {0} įsijungs, kai grįš elektra",
		"ev.poweron_off":         "Kištukas {0} liks išjungtas, kai grįš elektra",
		"ev.pairing":             "Susiejimas atidarytas {0} s: laikykite kištuko mygtuką, kol ims mirksėti lemputė",
		"ev.mode_set":            "{0}: per tinklalapį nustatyta „{1}“",
		"mode.auto":              "automatinis",
		"mode.on":                "rankiniu būdu ĮJUNGTAS",
		"mode.off":               "rankiniu būdu IŠJUNGTAS",
		"ev.settings":            "Valdymo nustatymai pakeisti per tinklalapį",
		"ev.sensor_set":          "Jutiklis {0} dabar „{1}“ ({2}, pataisa {3} °C)",
		"ev.plug_drives":         "Kištukas {0} dabar valdo: {1}",
		"ev.plug_unused":         "Kištukas {0} nebevaldo siurblio",
		"ev.plug_removed":        "Kištukas {0} pašalintas iš sąrašo (Zigbee tinkle jis lieka, kol nebus atstatytas)",
		"v.main":                 "pagrindinis siurblys: išjungimo temperatūra turi būti ne mažesnė kaip 30 °C ir žemesnė už įjungimo",
		"v.overheat":             "perkaitimo riba turi būti aukštesnė už įjungimo temperatūrą ir ne didesnė kaip 110 °C",
		"v.floor":                "grindų šildymas: norima temperatūra turi būti 20–55 °C, o atsinaujinimo intervalas 0,5–10 °C",
		"v.house":                "namai: norima temperatūra turi būti 5–30 °C, o atsinaujinimo intervalas 0,1–3 °C",
		"v.window":               "stabilaus degimo laikotarpis turi būti 2–120 min.",
		"v.share":                "stabilaus degimo dalis turi būti didesnė nei 0 ir ne didesnė kaip 100 %",
		"v.minrun":               "minimalus veikimo ir pertraukos laikas turi būti 0–60 min.",
		"v.timeout":              "jutiklio laukimo laikas turi būti 10–600 s",
		"v.interval":             "matavimo intervalas turi būti 2–60 s ir ne ilgesnis nei pusė jutiklio laukimo laiko",
		"v.pump":                 "nežinomas siurblys",
		"v.mode":                 "režimas turi būti automatinis, įjungtas arba išjungtas",
		"v.role":                 "nežinoma paskirtis",
		"v.name":                 "pavadinimas per ilgas",
		"v.offset":               "pataisa turi būti nuo −10 iki +10 °C",
		"v.sensor":               "nežinomas jutiklis",
		"v.plug_role":            "kištukas gali valdyti pagrindinį siurblį, grindų siurblį arba nieko",
		"v.plug":                 "nežinomas kištukas",
		"v.no_switch":            "šis įrenginys neturi jungiklio",
		"v.pair_time":            "susiejimo laikas turi būti 10–254 s",
		"v.zb_not_ready":         "Zigbee adapteris dar nepasiruošęs",
	},
	"uk": {
		"v.leds":                 "невідомий індикатор або один індикатор вибрано двічі",
		"leds.test_failed":       "не вдалося керувати індикатором: {0}",
		"ev.leds":                "Індикатори маршрутизатора змінено",
		"v.test_version":         "тестова версія не може під'єднатися до віддаленої сторінки",
		"v.trend":                "стрілки тенденції мають охоплювати від 2 до 120 хвилин",
		"cloud.no_certs":         "на маршрутизаторі немає кореневих сертифікатів для захищених з'єднань: встановіть пакет ca-bundle",
		"cloud.history_err":      "не вдається завантажити історію: {0}",
		"v.location":             "широта місця має бути від -90 до 90, а довгота від -180 до 180",
		"v.cloud_joined":         "цей контролер уже під'єднано; спершу від'єднайте його",
		"v.owners_none":          "додайте хоча б одну адресу електронної пошти",
		"cloud.join_failed":      "не вдалося під'єднатися: {0}",
		"cloud.no_project":       "у цій збірці немає проєкту Firebase: створіть його, як описано в розділі «Remote access» у README, і зберіть програму знову",
		"ev.location":            "Місце встановлено: {0}",
		"ev.location_cleared":    "Місце видалено",
		"ev.cloud_joined":        "Під'єднано до віддаленої сторінки; дозволено: {0}",
		"ev.cloud_left":          "Від'єднано від віддаленої сторінки",
		"v.periods":              "у розкладі може бути не більше {0} перемикань",
		"v.period":               "кожне перемикання потребує часу (ГГ:ХХ) і хоча б одного дня тижня",
		"v.period_target":        "температури в розкладі мають бути від 5 до 30 °C",
		"v.schedule_empty":       "додайте хоча б одне перемикання, перш ніж увімкнути розклад",
		"v.zone":                 "невідомий часовий пояс: {0}",
		"v.hold":                 "тимчасова температура має бути від 5 до 30 °C",
		"v.no_schedule":          "розклад не працює, тож нема чого тимчасово змінювати",
		"v.owner":                "це не адреса електронної пошти: {0}",
		"v.owners":               "не більше 10 адрес електронної пошти",
		"v.no_cloud":             "віддалений доступ на цьому контролері не налаштовано",
		"ev.schedule_on":         "Розклад опалення увімкнено",
		"ev.schedule_off":        "Розклад опалення вимкнено",
		"ev.schedule_set":        "Розклад опалення змінено",
		"ev.hold":                "Температуру в будинку встановлено {0} °C до {1}",
		"ev.hold_end":            "Повернення до розкладу опалення",
		"ev.owners":              "Віддалений доступ дозволено: {0}",
		"ev.remote":              "Віддалена зміна ({0}): {1}",
		"ev.cloud_ok":            "З'єднано з віддаленим сервісом",
		"ev.cloud_lost":          "Віддалений сервіс недоступний: {0}",
		"cloud.connecting":       "з'єднання",
		"cloud.ok":               "з'єднано",
		"cloud.error":            "немає з'єднання: {0}",
		"cloud.foreign":          "запис цього будинку належить іншому контролеру",
		"cloud.expired":          "не застосовано: після надсилання контролер був поза мережею понад 15 хвилин",
		"cloud.local_only":       "це можна зробити лише на сторінці вдома",
		"bus.search_lost":        "пошук на шині загубив датчики (завади або датчик, що від'єднується)",
		"v.identify":             "час має бути 0–600 с",
		"c.floor_ready":          "підлога прогрілася: зворотна лінія підлоги {0} °C досягла {1} °C",
		"c.house_first":          "спочатку будинок: зворотна лінія будинку {0} °C, тепла підлога ввімкнеться з {1} °C",
		"c.floor_first":          "спочатку підлога: зворотна лінія підлоги {0} °C, опалення будинку ввімкнеться з {1} °C",
		"c.house_ready":          "будинок прогрівся: зворотна лінія будинку {0} °C досягла {1} °C",
		"role.house_return":      "зворотна лінія будинку",
		"a.no_role.house_return": "Жодному датчику не призначено зворотну лінію будинку, тому тепла підлога не чекає, поки прогріється будинок",
		"v.priority":             "порядок опалення має бути: будинок, підлога або обидва",
		"v.house_ready":          "температура готовності зворотної лінії будинку має бути 20–80 °C",
		"v.floor_ready":          "температура готовності зворотної лінії підлоги має бути не нижче 15 °C і нижче бажаної для підлоги",
		"ev.priority":            "Порядок опалення: {0}",
		"prio.house":             "спочатку весь будинок",
		"prio.floor":             "спочатку підлога",
		"prio.both":              "обидва разом",
		"c.wait_first_stove":     "очікування першого вимірювання котла",
		"c.failsafe":             "немає даних з котла, працює з міркувань безпеки",
		"c.overheat":             "котел {0} °C: межа перегріву {1} °C, працює, доки не охолоне нижче {2} °C",
		"c.manual_on":            "вручну: увімкнено",
		"c.manual_off":           "вручну: вимкнено",
		"c.manual_off_blind":     "вручну: вимкнено, хоча немає даних з котла (радіатори гріються лише самопливом)",
		"c.failsafe_hot":         "датчик котла відмовив під час перегріву: працює з міркувань безпеки, навіть якщо вимкнено вручну",
		"c.stove_dropped":        "котел {0} °C – опустився нижче {1} °C",
		"c.house_reached":        "у будинку {0} °C – досягнуто бажаних {1} °C",
		"c.stove_running":        "котел {0} °C; вимкнеться нижче {1} °C",
		"c.min_run":              "{0}; мінімальний час роботи, залишилось {1}",
		"c.house_warm":           "у будинку {0} °C – достатньо тепло; опалення відновиться при {1} °C або нижче",
		"c.stove_reached":        "котел {0} °C – досягнув {1} °C",
		"c.stove_starts_at":      "котел {0} °C; увімкнеться з {1} °C",
		"c.manual_on_hot":        "ручне ввімкнення скасовано: зворотна лінія підлоги {0} °C вища за бажані {1} °C",
		"c.wait_first":           "очікування перших вимірювань",
		"c.no_stove":             "немає даних з котла",
		"c.no_floor_ret":         "немає даних зворотної лінії підлоги, тож підлогу не захистити",
		"c.floor_hot":            "зворотна лінія підлоги {0} °C вища за бажані {1} °C",
		"c.floor_running":        "котел {0} °C, зворотна лінія підлоги {1} °C",
		"c.floor_restart":        "зворотна лінія підлоги {0} °C; знову увімкнеться при {1} °C або нижче",
		"c.needs_steady":         "котел {0} °C; потрібно {1} °C і стабільне горіння",
		"c.watching":             "спостереження за горінням: потрібно {0} хв вимірювань котла",
		"c.not_steady":           "котел ≥ {0} °C протягом {1}% останніх {2} хв; потрібно {3}%",
		"c.min_rest":             "мінімальна пауза, залишилось {0}",
		"c.steady":               "стабільне горіння: ≥ {0} °C протягом {1}% останніх {2} хв",

		"pump.main": "Основний насос", "pump.floor": "Насос підлоги",
		"role.": "без ролі", "role.stove": "котел", "role.stove_return": "зворотна лінія котла", "role.floor_supply": "подача підлоги",
		"role.floor_return": "зворотна лінія підлоги", "role.room": "кімната", "role.outdoor": "надворі",
		"w.ON": "УВІМКНЕНО", "w.OFF": "ВИМКНЕНО",

		"a.bus":                  "Шина 1-Wire: {0}",
		"a.no_role.stove":        "Жодному датчику не призначено роль котла, тому основний насос працює з міркувань безпеки",
		"a.no_role.floor_return": "Жодному датчику не призначено зворотну лінію підлоги, тому насос підлоги вимкнено",
		"a.no_role.room":         "Жодному датчику не призначено кімнату, тому бажана температура в будинку не застосовується",
		"a.sensor_bad":           "Датчик {0} ({1}) не має правильних даних: {2}",
		"a.no_plug":              "{0}: не призначено розетку",
		"a.plug_silent":          "{0}: розетка не відповідає",
		"a.plug_mismatch":        "{0}: розетка {1}, але має бути {2}",
		"sensor.no_reading_yet":  "ще немає даних",
		"sensor.no_answer":       "датчик не відповів",
		"sensor.crc":             "пошкоджені дані (помилка CRC)",
		"sensor.range":           "значення {0} °C поза межами",
		"sensor.power_on":        "значення 85 °C після ввімкнення, ігнорується",
		"bus.empty":              "жоден датчик на шині не відповідає",
		"bus.shorted":            "лінію даних притиснуто до нуля (коротке замикання або немає резистора)",
		"zb.starting":            "запуск",
		"zb.ready":               "готово",
		"zb.no_stick":            "немає Zigbee-адаптера: {0}",
		"zb.start_failed":        "не вдалося запустити: {0}",
		"zb.reconnecting":        "перепідключення: {0}",
		"plug.no_ack":            "немає підтвердження (статус {0})",
		"plug.no_reply":          "немає відповіді",
		"ev.new_sensor":          "Новий датчик {0} на шині; дайте йому назву і роль",
		"ev.started":             "Контролер запущено ({0})",
		"ev.mode_sim":            "симуляція",
		"ev.mode_hw":             "обладнання",
		"ev.stopping":            "Контролер зупиняється; розетки зберігають стан, доки він знову не запрацює",
		"ev.adapter_failed":      "Збій адаптера 1-Wire {0}: {1}; повторне відкриття",
		"ev.parasite":            "Датчик живиться паразитно; вимірювання по одному",
		"ev.zb_start_failed":     "Zigbee-адаптер {0} не запустився: {1}",
		"ev.zb_ready":            "Zigbee-координатор готовий: {0} ({1}, канал {2})",
		"ev.zb_lost":             "Зв'язок Zigbee втрачено: {0}",
		"ev.zb_joining":          "Під'єднується Zigbee-пристрій {0}",
		"ev.zb_left":             "Zigbee-пристрій {0} залишив мережу",
		"ev.zb_state":            "Стан Zigbee-координатора змінився на {0}",
		"ev.interview_failed":    "Zigbee-пристрій {0} під'єднався, але не відповів на опитування: {1}",
		"ev.new_switch":          "Новий Zigbee-пристрій {0}: {1} {2}, вимикач",
		"ev.new_other":           "Новий Zigbee-пристрій {0}: {1} {2}, не вимикач, тож не може керувати насосом",
		"ev.plug_back":           "{0}: розетка знову відповідає",
		"ev.plug_silent":         "{0}: розетка не відповіла: {1}",
		"ev.plug_moved":          "{0}: адреса розетки змінилася на {1}",
		"ev.poweron_failed":      "Розетка {0}: не вдалося задати стан після появи живлення: {1}",
		"ev.poweron_unsupported": "Розетка {0} не підтримує стан після появи живлення; після відключення світла вона діятиме за заводським налаштуванням",
		"ev.poweron_on":          "Розетка {0} увімкнеться, коли з'явиться живлення",
		"ev.poweron_off":         "Розетка {0} залишиться вимкненою, коли з'явиться живлення",
		"ev.pairing":             "Сполучення відкрите на {0} с: утримуйте кнопку розетки, доки не заблимає індикатор",
		"ev.mode_set":            "{0}: з веб-сторінки встановлено «{1}»",
		"mode.auto":              "автоматичний",
		"mode.on":                "вручну УВІМКНЕНО",
		"mode.off":               "вручну ВИМКНЕНО",
		"ev.settings":            "Налаштування змінено з веб-сторінки",
		"ev.sensor_set":          "Датчик {0} тепер «{1}» ({2}, поправка {3} °C)",
		"ev.plug_drives":         "Розетка {0} тепер керує: {1}",
		"ev.plug_unused":         "Розетка {0} більше не керує насосом",
		"ev.plug_removed":        "Розетку {0} видалено зі списку (у мережі Zigbee вона лишається до скидання)",
		"v.main":                 "основний насос: температура вимкнення має бути не нижче 30 °C і нижче температури ввімкнення",
		"v.overheat":             "межа перегріву має бути вищою за температуру ввімкнення і не більше 110 °C",
		"v.floor":                "тепла підлога: бажана температура має бути 20–55 °C, а діапазон повторного ввімкнення 0,5–10 °C",
		"v.house":                "будинок: бажана температура має бути 5–30 °C, а діапазон повторного ввімкнення 0,1–3 °C",
		"v.window":               "вікно стабільного горіння має бути 2–120 хв",
		"v.share":                "частка стабільного горіння має бути більше 0 і не більше 100 %",
		"v.minrun":               "мінімальний час роботи і паузи має бути 0–60 хв",
		"v.timeout":              "час очікування датчика має бути 10–600 с",
		"v.interval":             "інтервал вимірювання має бути 2–60 с і не більше половини часу очікування датчика",
		"v.pump":                 "невідомий насос",
		"v.mode":                 "режим має бути автоматичний, увімкнено або вимкнено",
		"v.role":                 "невідома роль",
		"v.name":                 "назва задовга",
		"v.offset":               "поправка має бути від −10 до +10 °C",
		"v.sensor":               "невідомий датчик",
		"v.plug_role":            "розетка може керувати основним насосом, насосом підлоги або нічим",
		"v.plug":                 "невідома розетка",
		"v.no_switch":            "цей пристрій не має вимикача",
		"v.pair_time":            "час сполучення має бути 10–254 с",
		"v.zb_not_ready":         "Zigbee-адаптер ще не готовий",
	},
}
