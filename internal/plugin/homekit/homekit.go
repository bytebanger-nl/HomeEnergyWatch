// Package homekit reads and controls HomeKit thermostats over HomeKit Accessory
// Protocol on the LAN, without a cloud. One instance is one HomeKit-over-IP
// bridge (for example a tado Internet Bridge); each thermostat on it is a device.
// Pairing happens once per bridge with the
// setup code; the pairing keys stay in the instance's data directory.
//
// Heating is read as a binary demand (the boiler is asked for heat or not), so
// the gas model counts heating hours from it like it does for tado zones.
package homekit

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"sync"

	"github.com/bytebanger-nl/homeenergywatch/internal/plugin"
)

func init() { plugin.Register(provider{}) }

// newBridge builds the transport for an instance; tests replace it.
var newBridge = func(dir, name, host string, port int) (bridge, error) {
	b, err := newHKBridge(dir, name, host, port)
	if err != nil {
		return nil, err
	}
	return b, nil
}

type provider struct{}

func (provider) Info() plugin.ProviderInfo {
	return plugin.ProviderInfo{
		Type:        "homekit",
		Name:        "HomeKit-thermostaten (lokaal)",
		Description: "Leest en bedient HomeKit-thermostaten lokaal via de bridge, zonder cloud. Bij de eerste koppeling de koppelcode van de bridge invoeren.",
		InstanceForm: []plugin.Field{
			{Key: "host", Label: "IP-adres van de bridge", Type: plugin.FieldText, Required: true,
				Help: "Het IP-adres van de HomeKit-bridge op je netwerk, bijvoorbeeld de tado Internet Bridge (192.168.1.50)."},
			{Key: "port", Label: "Poort", Type: plugin.FieldNumber, Default: "80"},
			{Key: "setup_code", Label: "Koppelcode", Type: plugin.FieldPassword, Secret: true,
				Help: "Alleen bij de eerste koppeling: de 8 cijfers van de bridge. Daarna niet meer nodig."},
		},
		CanScan:         true,
		CanUnpair:       true,
		IsRoomSensor:    true,
		HeatHours:       plugin.HeatDemand,
		IntervalSeconds: 60,
	}
}

func (provider) Instance(cfg map[string]string, env plugin.Env) (plugin.Instance, error) {
	host := cfg["host"]
	if host == "" {
		return nil, errors.New("homekit: IP-adres van de bridge ontbreekt")
	}
	dir := filepath.Join(env.DataDir, "homekit-"+env.InstanceID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("homekit: map: %w", err)
	}
	br, err := newBridge(dir, env.InstanceID, host, parsePort(cfg["port"]))
	if err != nil {
		return nil, err
	}
	return &instance{br: br, setupCode: cfg["setup_code"]}, nil
}

type instance struct {
	br        bridge
	setupCode string

	mu sync.Mutex // serialises pairing
}

// ensurePaired pairs with the bridge once, using the setup code.
func (in *instance) ensurePaired() error {
	in.mu.Lock()
	defer in.mu.Unlock()
	if in.br.Paired() {
		return nil
	}
	if in.setupCode == "" {
		return errors.New("homekit: bridge niet gekoppeld; vul de koppelcode in")
	}
	return in.br.Pair(in.setupCode)
}

// Scan lists the thermostats of the bridge. The address is the thermostat's
// serial number, so it stays the same when the bridge gets a new IP.
func (in *instance) Scan(ctx context.Context) ([]plugin.Candidate, error) {
	if err := in.ensurePaired(); err != nil {
		return nil, err
	}
	accs, err := in.br.Accessories(ctx)
	if err != nil {
		return nil, err
	}
	var out []plugin.Candidate
	for _, t := range thermostats(accs) {
		addr := t.serial
		if addr == "" {
			addr = "aid-" + strconv.FormatUint(t.aid, 10)
		}
		out = append(out, plugin.Candidate{
			Address: addr,
			Name:    t.name,
			Config: map[string]string{
				"serial": t.serial,
				"aid":    strconv.FormatUint(t.aid, 10),
			},
		})
	}
	return out, nil
}

// PollAll reads the bridge once per cycle and answers for every device.
// A device missing from the bridge, or a failed read, is offline with the
// reason; nothing is reported as a value that was not read.
func (in *instance) PollAll(ctx context.Context, devices []plugin.Device) (map[string]plugin.Reading, error) {
	out := make(map[string]plugin.Reading, len(devices))
	if err := in.ensurePaired(); err != nil {
		for _, d := range devices {
			out[d.ID] = plugin.Reading{Online: false, Err: err.Error()}
		}
		return out, nil
	}
	accs, err := in.br.Accessories(ctx)
	if err != nil {
		for _, d := range devices {
			out[d.ID] = plugin.Reading{Online: false, Err: err.Error()}
		}
		return out, nil
	}
	for _, d := range devices {
		t, ok := findThermostat(accs, d)
		if !ok {
			out[d.ID] = plugin.Reading{Online: false, Err: "thermostaat niet gevonden op de bridge"}
			continue
		}
		out[d.ID] = t.reading()
	}
	return out, nil
}

// Poll reads one device; the manager calls PollAll for this provider.
func (in *instance) Poll(ctx context.Context, dev plugin.Device) (plugin.Reading, error) {
	res, err := in.PollAll(ctx, []plugin.Device{dev})
	if err != nil {
		return plugin.Reading{}, err
	}
	return res[dev.ID], nil
}

// Close drops the bridge session; the pairing stays.
// The manager calls Close while it holds its own lock, so Close must never
// wait: closing a connection to a stuck bridge can block for a long time, and
// that would freeze every plugin and the plugin API.
func (in *instance) Close() { go in.br.Close() }

// Unpair lifts the pairing on the bridge and deletes the local keys. The
// manager calls it only when the user asked for it while deleting.
func (in *instance) Unpair(ctx context.Context) error {
	in.mu.Lock()
	defer in.mu.Unlock()
	return in.br.Unpair(ctx)
}

// Controls: a temperature and a mode, for every thermostat.
func (in *instance) Controls(dev plugin.Device) []plugin.Control {
	return thermostat{}.controls()
}

// Set writes one control and confirms it by reading the bridge again: the
// value counts as changed only when the bridge reports it back.
func (in *instance) Set(ctx context.Context, dev plugin.Device, key string, value any) error {
	chr, v, err := wire(key, value)
	if err != nil {
		return err
	}
	if err := in.ensurePaired(); err != nil {
		return err
	}
	accs, err := in.br.Accessories(ctx)
	if err != nil {
		return err
	}
	t, ok := findThermostat(accs, dev)
	if !ok {
		return errors.New("homekit: thermostaat niet gevonden op de bridge")
	}
	c := t.svc.char(chr)
	if c == nil || !writable(c) {
		return fmt.Errorf("homekit: deze thermostaat ondersteunt %s niet", key)
	}
	if err := in.br.Put(ctx, t.aid, c.Iid, v); err != nil {
		return err
	}
	accs, err = in.br.Accessories(ctx)
	if err != nil {
		return fmt.Errorf("homekit: geschreven, maar niet bevestigd: %w", err)
	}
	t2, ok := findThermostat(accs, dev)
	if !ok {
		return errors.New("homekit: geschreven, maar thermostaat niet meer gevonden")
	}
	if got := t2.svc.char(chr); got == nil || !sameValue(v, got) {
		return fmt.Errorf("homekit: bridge bevestigde %s niet (gevraagd %s)", key, formatValue(v))
	}
	return nil
}

// writable reports whether a characteristic accepts writes (perm "pw").
func writable(c *characteristic) bool {
	for _, p := range c.Perms {
		if p == "pw" {
			return true
		}
	}
	return false
}

// findThermostat finds the device's thermostat by serial, or by accessory id
// when the device has no serial.
func findThermostat(accs []accessory, dev plugin.Device) (thermostat, bool) {
	serial := dev.Config["serial"]
	aid := dev.Config["aid"]
	for _, t := range thermostats(accs) {
		if serial != "" && t.serial == serial {
			return t, true
		}
		if serial == "" && aid != "" && strconv.FormatUint(t.aid, 10) == aid {
			return t, true
		}
	}
	return thermostat{}, false
}
