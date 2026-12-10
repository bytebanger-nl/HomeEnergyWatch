package homekit

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/plugin"
)

// fakeBridge is an in-memory HAP bridge: writes change its state, so the
// read-back that confirms a write sees what the bridge would report.
type fakeBridge struct {
	paired   bool
	pairPIN  string
	pairErr  error
	accs     []accessory
	noEcho   bool // ignore writes (the bridge accepted but did not change)
	putCalls []string
	readErr  error

	unpaired  int
	unpairErr error
}

func (f *fakeBridge) Paired() bool { return f.paired }

func (f *fakeBridge) Unpair(context.Context) error {
	f.unpaired++
	if f.unpairErr != nil {
		return f.unpairErr
	}
	f.paired = false
	return nil
}

func (f *fakeBridge) Pair(pin string) error {
	f.pairPIN = pin
	if f.pairErr != nil {
		return f.pairErr
	}
	f.paired = true
	return nil
}

func (f *fakeBridge) Accessories(context.Context) ([]accessory, error) {
	if f.readErr != nil {
		return nil, f.readErr
	}
	return f.accs, nil
}

func (f *fakeBridge) Put(_ context.Context, aid, iid uint64, value any) error {
	f.putCalls = append(f.putCalls, formatValue(value))
	if f.noEcho {
		return nil
	}
	for ai := range f.accs {
		if f.accs[ai].Aid != aid {
			continue
		}
		for si := range f.accs[ai].Services {
			for ci := range f.accs[ai].Services[si].Chars {
				if f.accs[ai].Services[si].Chars[ci].Iid == iid {
					f.accs[ai].Services[si].Chars[ci].Value = value
				}
			}
		}
	}
	return nil
}

func (f *fakeBridge) Close() {}

// bridgeWith returns a paired fake bridge with one thermostat (aid 2, serial
// RU1) and a bridge accessory that must not show up as a thermostat.
func bridgeWith(cur, target, mode float64) *fakeBridge {
	return &fakeBridge{paired: true, accs: []accessory{
		{Aid: 1, Services: []service{{Iid: 1, Type: svcAccessoryInfo, Chars: []characteristic{
			{Iid: 2, Type: chrName, Value: "tado Internet Bridge"},
		}}}},
		{Aid: 2, Services: []service{
			{Iid: 10, Type: svcAccessoryInfo, Chars: []characteristic{
				{Iid: 11, Type: chrName, Value: "tado Smart Thermostat RU1"},
				{Iid: 12, Type: chrSerial, Value: "RU1"},
			}},
			{Iid: 13, Type: svcThermostat, Chars: []characteristic{
				{Iid: 14, Type: chrCurrentHeatingCooling, Value: float64(0), Perms: []string{"pr", "ev"}},
				{Iid: 15, Type: chrTargetHeatingCooling, Value: mode, Perms: []string{"pr", "pw", "ev"}},
				{Iid: 16, Type: chrCurrentTemperature, Value: cur, Perms: []string{"pr", "ev"}},
				{Iid: 17, Type: chrTargetTemperature, Value: target, Perms: []string{"pr", "pw", "ev"}},
				{Iid: 18, Type: chrCurrentRelHumidity, Value: float64(59), Perms: []string{"pr", "ev"}},
			}},
		}},
	}}
}

func newInstance(b *fakeBridge, code string) *instance {
	return &instance{br: b, setupCode: code}
}

var devRU1 = plugin.Device{ID: "d1", Config: map[string]string{"serial": "RU1", "aid": "2"}}

func metric(r plugin.Reading, key string) (plugin.Metric, bool) {
	for _, m := range r.Metrics {
		if m.Key == key {
			return m, true
		}
	}
	return plugin.Metric{}, false
}

func TestHeatingIsBinaryDemand(t *testing.T) {
	b := bridgeWith(19, 21, stateHeat)
	b.accs[1].Services[1].Chars[0].Value = float64(curHeating)
	r, err := newInstance(b, "").Poll(context.Background(), devRU1)
	if err != nil || !r.Online {
		t.Fatalf("poll: %v online=%v", err, r.Online)
	}
	h, ok := metric(r, "heating")
	if !ok || h.Role != plugin.RoleDemand || h.Value != 100.0 {
		t.Fatalf("heating metric = %+v, want demand 100", h)
	}
	b.accs[1].Services[1].Chars[0].Value = float64(0)
	r, _ = newInstance(b, "").Poll(context.Background(), devRU1)
	if h, _ := metric(r, "heating"); h.Value != 0.0 {
		t.Fatalf("idle heating = %v, want 0", h.Value)
	}
}

func TestReadingRolesAndOffMode(t *testing.T) {
	r, _ := newInstance(bridgeWith(19.4, 21, stateOff), "").Poll(context.Background(), devRU1)
	temp, _ := metric(r, "temp")
	if temp.Role != plugin.RoleRoom || temp.Value != 19.4 {
		t.Errorf("temp = %+v", temp)
	}
	target, _ := metric(r, "target")
	if target.Role != plugin.RoleSetpoint || target.Value != 21.0 {
		t.Errorf("target = %+v", target)
	}
	power, _ := metric(r, "power")
	if power.Role != plugin.RoleOn || power.Value != false {
		t.Errorf("power = %+v, want off", power)
	}
	mode, _ := metric(r, "mode")
	if mode.Value != "Uit" || mode.Mode != "" {
		t.Errorf("mode = %+v, want Uit without heat mode", mode)
	}
}

func TestScanListsThermostatsOnly(t *testing.T) {
	cands, err := newInstance(bridgeWith(19, 21, stateHeat), "").Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(cands) != 1 || cands[0].Address != "RU1" || cands[0].Config["aid"] != "2" {
		t.Fatalf("candidates = %+v, want one thermostat RU1 at aid 2", cands)
	}
}

func TestPollAllMissingDeviceIsOffline(t *testing.T) {
	gone := plugin.Device{ID: "d2", Config: map[string]string{"serial": "XX9"}}
	res, err := newInstance(bridgeWith(19, 21, stateHeat), "").PollAll(context.Background(), []plugin.Device{devRU1, gone})
	if err != nil {
		t.Fatal(err)
	}
	if !res["d1"].Online {
		t.Error("d1 should be online")
	}
	if res["d2"].Online || res["d2"].Err == "" {
		t.Errorf("d2 = %+v, want offline with a reason", res["d2"])
	}
}

func TestPollAllBridgeErrorIsOfflineNotPanic(t *testing.T) {
	b := bridgeWith(19, 21, stateHeat)
	b.readErr = errors.New("timeout")
	res, _ := newInstance(b, "").PollAll(context.Background(), []plugin.Device{devRU1})
	if res["d1"].Online || !strings.Contains(res["d1"].Err, "timeout") {
		t.Fatalf("reading = %+v", res["d1"])
	}
}

func TestPairingNeedsCodeOnce(t *testing.T) {
	b := &fakeBridge{}
	in := newInstance(b, "")
	if err := in.ensurePaired(); err == nil {
		t.Fatal("unpaired without code must fail")
	}
	in = newInstance(b, "12345678")
	if err := in.ensurePaired(); err != nil {
		t.Fatal(err)
	}
	if b.pairPIN != "12345678" || !b.paired {
		t.Fatalf("pair pin=%q paired=%v", b.pairPIN, b.paired)
	}
	b.pairPIN = ""
	if err := in.ensurePaired(); err != nil || b.pairPIN != "" {
		t.Fatal("already paired must not pair again")
	}
}

func TestFormatSetupCode(t *testing.T) {
	got, err := formatSetupCode("1234-5678")
	if err != nil || got != "123-45-678" {
		t.Fatalf("got %q %v", got, err)
	}
	if _, err := formatSetupCode("1234"); err == nil {
		t.Error("short code must fail")
	}
	if _, err := formatSetupCode("abcdefgh"); err == nil {
		t.Error("non-digit code must fail")
	}
}

func TestSetTargetIsConfirmedByReadBack(t *testing.T) {
	b := bridgeWith(19, 12, stateHeat)
	in := newInstance(b, "")
	if err := in.Set(context.Background(), devRU1, "target", 21.5); err != nil {
		t.Fatal(err)
	}
	r, _ := in.Poll(context.Background(), devRU1)
	if tg, _ := metric(r, "target"); tg.Value != 21.5 {
		t.Fatalf("target after set = %v", tg.Value)
	}
}

func TestSetTargetNotConfirmedIsError(t *testing.T) {
	b := bridgeWith(19, 12, stateHeat)
	b.noEcho = true
	if err := newInstance(b, "").Set(context.Background(), devRU1, "target", 21.5); err == nil {
		t.Fatal("unconfirmed write must be an error")
	}
}

func TestSetModeWritesHAPState(t *testing.T) {
	b := bridgeWith(19, 21, stateHeat)
	in := newInstance(b, "")
	if err := in.Set(context.Background(), devRU1, "mode", "off"); err != nil {
		t.Fatal(err)
	}
	if b.accs[1].Services[1].Chars[1].Value != float64(stateOff) {
		t.Fatalf("state after off = %v", b.accs[1].Services[1].Chars[1].Value)
	}
	if err := in.Set(context.Background(), devRU1, "mode", "auto"); err != nil {
		t.Fatal(err)
	}
	if b.accs[1].Services[1].Chars[1].Value != float64(stateAuto) {
		t.Fatalf("state after auto = %v", b.accs[1].Services[1].Chars[1].Value)
	}
}

func TestSetRejectsUnknownAndReadOnly(t *testing.T) {
	in := newInstance(bridgeWith(19, 21, stateHeat), "")
	if err := in.Set(context.Background(), devRU1, "fan", 1.0); err == nil {
		t.Error("unknown control must fail")
	}
	if err := in.Set(context.Background(), devRU1, "mode", "bogus"); err == nil {
		t.Error("unknown mode must fail")
	}
	b := bridgeWith(19, 21, stateHeat)
	b.accs[1].Services[1].Chars[3].Perms = []string{"pr"} // target temperature read-only
	if err := newInstance(b, "").Set(context.Background(), devRU1, "target", 20.0); err == nil {
		t.Error("read-only characteristic must fail")
	}
	if len(b.putCalls) != 0 {
		t.Errorf("read-only write was sent: %v", b.putCalls)
	}
}

func TestControlsRangeAndKeys(t *testing.T) {
	ctl := newInstance(bridgeWith(19, 21, stateHeat), "").Controls(devRU1)
	if len(ctl) != 2 || ctl[0].Key != "target" || ctl[0].Min != setpointMin || ctl[0].Max != setpointMax {
		t.Fatalf("controls = %+v", ctl)
	}
	if ctl[1].Key != "mode" || len(ctl[1].Options) != 3 {
		t.Fatalf("mode control = %+v", ctl[1])
	}
}

func TestPortDefault(t *testing.T) {
	if parsePort("") != 80 || parsePort("abc") != 80 || parsePort("8080") != 8080 {
		t.Fatal("port parsing")
	}
}

func TestCloseNeverUnpairs(t *testing.T) {
	b := bridgeWith(19, 21, stateHeat)
	in := newInstance(b, "")
	in.Close()
	if b.unpaired != 0 || !b.paired {
		t.Fatalf("Close must keep the pairing: unpaired=%d paired=%v", b.unpaired, b.paired)
	}
}

func TestUnpairLiftsPairingWhenCalled(t *testing.T) {
	b := bridgeWith(19, 21, stateHeat)
	if err := newInstance(b, "").Unpair(context.Background()); err != nil {
		t.Fatal(err)
	}
	if b.unpaired != 1 || b.paired {
		t.Fatalf("unpair: calls=%d paired=%v", b.unpaired, b.paired)
	}
}

func TestUnpairFailureKeepsPairing(t *testing.T) {
	b := bridgeWith(19, 21, stateHeat)
	b.unpairErr = errors.New("bridge onbereikbaar")
	if err := newInstance(b, "").Unpair(context.Background()); err == nil {
		t.Fatal("failed unpair must be an error")
	}
	if !b.paired {
		t.Fatal("failed unpair must not report the pairing as lifted")
	}
}

func TestProviderInfoAllowsUnpair(t *testing.T) {
	info := provider{}.Info()
	if !info.CanUnpair || info.Type != "homekit" {
		t.Fatalf("info = %+v", info)
	}
}

// blockingBridge's Close never returns, like a device close waiting on a stuck
// connection.
type blockingBridge struct {
	fakeBridge
	block chan struct{}
}

func (b *blockingBridge) Close() { <-b.block }

func TestCloseDoesNotWaitForStuckBridge(t *testing.T) {
	b := &blockingBridge{fakeBridge: fakeBridge{paired: true}, block: make(chan struct{})}
	defer close(b.block)
	done := make(chan struct{})
	go func() {
		newInstance2(b).Close()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Close waited for a stuck bridge; the manager lock would be held")
	}
}

func newInstance2(b bridge) *instance { return &instance{br: b} }
