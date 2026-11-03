package main

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"slices"
	"sync"

	"heating/internal/znp"
)

const (
	pumpMain  = "main"
	pumpFloor = "floor"

	roleStove       = "stove"
	roleStoveReturn = "stove_return"
	roleFloorSupply = "floor_supply"
	roleFloorReturn = "floor_return"
	roleRoom        = "room"
	roleOutdoor     = "outdoor"
	roleHouseReturn = "house_return" // return pipe of the radiator (whole-house) loop

	prioHouse = "house" // heat the whole house first, the floor once the house return is warm
	prioFloor = "floor" // heat the floor first, the house once the floor return is warm
	prioBoth  = "both"  // heat both together

	modeAuto = "auto"
	modeOn   = "on"
	modeOff  = "off"
)

var sensorRoles = []string{"", roleStove, roleHouseReturn, roleStoveReturn, roleFloorSupply, roleFloorReturn, roleRoom, roleOutdoor}

// Settings are the control thresholds, editable from the web page.
type Settings struct {
	MainOn           float64 `json:"main_on"`            // main pump starts at or above (°C)
	MainOff          float64 `json:"main_off"`           // main pump stops below (°C)
	Overheat         float64 `json:"overheat"`           // main pump forced on at or above, whatever the mode
	StableWindowMin  int     `json:"stable_window_min"`  // floor pump: look-back window
	StableFraction   float64 `json:"stable_fraction"`    // floor pump: share of that window at or above MainOff
	FloorTarget      float64 `json:"floor_target"`       // floor return: the floor pump stops above this
	FloorBand        float64 `json:"floor_band"`         // ... and may restart at or below FloorTarget-FloorBand
	RoomTarget       float64 `json:"room_target"`        // house (room sensor): both pumps pause at or above
	RoomBand         float64 `json:"room_band"`          // ... and resumes at or below RoomTarget-RoomBand
	MinRunSec        int     `json:"min_run_sec"`        // a pump that started runs at least this long
	MinRestSec       int     `json:"min_rest_sec"`       // the floor pump rests at least this long
	SensorTimeoutSec int     `json:"sensor_timeout_sec"` // a reading older than this counts as a fault
	ReadIntervalSec  int     `json:"read_interval_sec"`  // how often the sensors are read and pumps decided
	Priority         string  `json:"priority"`           // prioHouse, prioFloor or prioBoth
	HouseReturnReady float64 `json:"house_return_ready"` // house first: the floor waits for the house return to reach this
	FloorReturnReady float64 `json:"floor_return_ready"` // floor first: the house waits for the floor return to reach this
	TrendMin         int     `json:"trend_min"`          // the page's warming/cooling arrows look back this long (minutes)
}

func defaultSettings() Settings {
	return Settings{
		MainOn: 72, MainOff: 70, Overheat: 90,
		StableWindowMin: 15, StableFraction: 0.75,
		FloorTarget: 40, FloorBand: 3,
		RoomTarget: 22, RoomBand: 0.5,
		MinRunSec: 180, MinRestSec: 180, SensorTimeoutSec: 60, ReadIntervalSec: 5,
		Priority: prioHouse, HouseReturnReady: 50, FloorReturnReady: 35,
		TrendMin: 10,
	}
}

func (s Settings) validate() error {
	switch {
	case s.MainOff < 30 || s.MainOff >= s.MainOn:
		return errMsg("v.main")
	case s.Overheat <= s.MainOn || s.Overheat > 110:
		return errMsg("v.overheat")
	case s.FloorTarget < 20 || s.FloorTarget > 55 || s.FloorBand < 0.5 || s.FloorBand > 10:
		return errMsg("v.floor")
	case s.RoomTarget < 5 || s.RoomTarget > 30 || s.RoomBand < 0.1 || s.RoomBand > 3:
		return errMsg("v.house")
	case s.StableWindowMin < 2 || s.StableWindowMin > 120:
		return errMsg("v.window")
	case s.StableFraction <= 0 || s.StableFraction > 1:
		return errMsg("v.share")
	case s.MinRunSec < 0 || s.MinRunSec > 3600 || s.MinRestSec < 0 || s.MinRestSec > 3600:
		return errMsg("v.minrun")
	case s.SensorTimeoutSec < 10 || s.SensorTimeoutSec > 600:
		return errMsg("v.timeout")
	case s.ReadIntervalSec < 2 || s.ReadIntervalSec > 60 || s.ReadIntervalSec*2 > s.SensorTimeoutSec:
		return errMsg("v.interval")
	case s.Priority != prioHouse && s.Priority != prioFloor && s.Priority != prioBoth:
		return errMsg("v.priority")
	case s.HouseReturnReady < 20 || s.HouseReturnReady > 80:
		return errMsg("v.house_ready")
	case s.FloorReturnReady < 15 || s.FloorReturnReady >= s.FloorTarget:
		return errMsg("v.floor_ready")
	case s.TrendMin < 2 || s.TrendMin > 120:
		return errMsg("v.trend")
	}
	return nil
}

type SensorConf struct {
	ID   string `json:"id"` // 1-Wire ROM, hex
	Name string `json:"name"`
	Role string `json:"role"`
	// Offset is added to every reading, to calibrate one sensor against another
	// or against a reference thermometer.
	Offset float64 `json:"offset"`
}

type PlugConf struct {
	IEEE   string `json:"ieee"` // hex, most significant byte first
	NWK    uint16 `json:"nwk"`
	EP     uint8  `json:"ep"`
	Switch bool   `json:"switch"` // has an On/Off cluster
	Name   string `json:"name"`
	Role   string `json:"role"` // pumpMain, pumpFloor or ""
	Vendor string `json:"vendor,omitempty"`
	Model  string `json:"model,omitempty"`
}

type Config struct {
	Listen          string            `json:"listen"`
	Password        string            `json:"password,omitempty"` // if set, changes need HTTP basic auth
	HistoryDays     int               `json:"history_days"`       // days of minute samples kept on disk
	HistoryRAMHours int               `json:"history_ram_hours"`  // hours kept in memory for the chart
	MemLimitMB      int               `json:"mem_limit_mb"`
	OneWirePort     string            `json:"onewire_port"` // "auto", /dev/ttyUSBn or usb:VID:PID[:SERIAL]
	ZigbeePort      string            `json:"zigbee_port"`
	ZigbeeChannel   int               `json:"zigbee_channel"`
	ZigbeePanID     uint16            `json:"zigbee_pan_id"`
	ZigbeeExtPanID  string            `json:"zigbee_ext_pan_id"`
	ZigbeeKey       string            `json:"zigbee_network_key"`
	Control         Settings          `json:"control"`
	Modes           map[string]string `json:"modes"`
	Sensors         []SensorConf      `json:"sensors"`
	Plugs           []PlugConf        `json:"plugs"`
	Schedule        Schedule          `json:"schedule"`
	Hold            *Hold             `json:"hold,omitempty"`
	Location        *Location         `json:"location,omitempty"`
	LEDs            map[string]string `json:"leds,omitempty"` // function -> router light; unset: picked by name
	Cloud           CloudConf         `json:"cloud"`
}

// CloudConf connects the controller to its Firebase project (see cloud.go).
// It is set with -cloud-join and never from the remote page.
type CloudConf struct {
	Project  string   `json:"project,omitempty"` // Firebase project ID; empty: no remote access
	APIKey   string   `json:"api_key,omitempty"` // the project's web API key, which is public
	House    string   `json:"house,omitempty"`   // this house's document under houses/
	Email    string   `json:"email,omitempty"`   // the controller's own sign-in
	Password string   `json:"password,omitempty"`
	Owners   []string `json:"owners,omitempty"` // e-mail addresses that may use the remote page
}

func defaultConfig() Config {
	return Config{
		Listen: ":8080", HistoryDays: 14, HistoryRAMHours: 48, MemLimitMB: 16,
		OneWirePort: "auto",
		ZigbeePort:  "auto", ZigbeeChannel: 15,
		Control: defaultSettings(),
		Modes:   map[string]string{pumpMain: modeAuto, pumpFloor: modeAuto},
	}
}

func (c *Config) sensor(id string) *SensorConf {
	for i := range c.Sensors {
		if c.Sensors[i].ID == id {
			return &c.Sensors[i]
		}
	}
	return nil
}

func (c *Config) plug(ieee string) *PlugConf {
	for i := range c.Plugs {
		if c.Plugs[i].IEEE == ieee {
			return &c.Plugs[i]
		}
	}
	return nil
}

func (c *Config) plugFor(pump string) *PlugConf {
	for i := range c.Plugs {
		if c.Plugs[i].Role == pump && c.Plugs[i].Switch && c.Plugs[i].EP != 0 {
			return &c.Plugs[i]
		}
	}
	return nil
}

func (c Config) network() (znp.Network, error) {
	n := znp.Network{Channel: uint8(c.ZigbeeChannel), PanID: c.ZigbeePanID}
	ext, err1 := hex.DecodeString(c.ZigbeeExtPanID)
	key, err2 := hex.DecodeString(c.ZigbeeKey)
	if c.ZigbeeChannel < 11 || c.ZigbeeChannel > 26 || err1 != nil || err2 != nil || len(ext) != 8 || len(key) != 16 {
		return n, errors.New("config: zigbee channel must be 11-26, ext PAN ID 8 hex bytes, network key 16 hex bytes")
	}
	copy(n.ExtPanID[:], ext)
	copy(n.Key[:], key)
	return n, nil
}

// Store holds the configuration and writes every change to disk.
type Store struct {
	path string
	mu   sync.Mutex
	c    Config
}

func loadConfig(path string) (*Store, error) {
	c := defaultConfig()
	fresh := path == "" // no file: keep the configuration in memory only
	if !fresh {
		b, err := os.ReadFile(path)
		fresh = errors.Is(err, fs.ErrNotExist)
		if err != nil && !fresh {
			return nil, err
		}
		if err == nil {
			if err := json.Unmarshal(b, &c); err != nil {
				return nil, fmt.Errorf("%s: %w", path, err)
			}
		}
	}
	// A new network gets a random PAN ID, extended PAN ID and key rather
	// than the well-known Z-Stack defaults.
	changed := false
	if c.ZigbeePanID == 0 {
		var b [2]byte
		rand.Read(b[:])
		c.ZigbeePanID = binary.LittleEndian.Uint16(b[:])%0xFFF0 + 1
		changed = true
	}
	for _, f := range []struct {
		v *string
		n int
	}{{&c.ZigbeeExtPanID, 8}, {&c.ZigbeeKey, 16}} {
		if *f.v == "" {
			b := make([]byte, f.n)
			rand.Read(b)
			*f.v, changed = hex.EncodeToString(b), true
		}
	}
	if err := c.Control.validate(); err != nil {
		return nil, fmt.Errorf("%s: control: %w", path, err)
	}
	if err := c.Schedule.validate(); err != nil {
		return nil, fmt.Errorf("%s: schedule: %w", path, err)
	}
	if _, err := c.network(); err != nil {
		return nil, err
	}
	s := &Store{path: path, c: c}
	if fresh || changed {
		if err := s.save(); err != nil {
			return nil, err
		}
	}
	return s, nil
}

func (c Config) clone() Config {
	c.Sensors = slices.Clone(c.Sensors)
	c.Plugs = slices.Clone(c.Plugs)
	c.Modes = maps.Clone(c.Modes)
	c.LEDs = maps.Clone(c.LEDs)
	c.Schedule.Periods = slices.Clone(c.Schedule.Periods)
	c.Cloud.Owners = slices.Clone(c.Cloud.Owners)
	if c.Hold != nil {
		h := *c.Hold
		c.Hold = &h
	}
	if c.Location != nil {
		l := *c.Location
		c.Location = &l
	}
	return c
}

func (s *Store) Get() Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.c.clone()
}

// Update applies fn to a copy and saves it; nothing changes if fn or the save fails.
func (s *Store) Update(fn func(*Config) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.c.clone()
	if err := fn(&c); err != nil {
		return err
	}
	if err := c.Control.validate(); err != nil {
		return err
	}
	if err := c.Schedule.validate(); err != nil {
		return err
	}
	old := s.c
	s.c = c
	if err := s.save(); err != nil {
		s.c = old
		return err
	}
	return nil
}

func (s *Store) save() error {
	if s.path == "" {
		return nil
	}
	b, err := json.MarshalIndent(s.c, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(append(b, '\n'))
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}
