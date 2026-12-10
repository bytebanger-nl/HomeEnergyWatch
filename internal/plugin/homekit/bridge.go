package homekit

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hkontrol/hkontroller"
)

// bridge is the HAP transport the provider works against: one HomeKit-over-IP
// bridge (for example a tado Internet Bridge, or any HAP accessory with thermostats). The
// real implementation wraps hkontroller; tests use a fake. Nothing above this
// file sees hkontroller types.
type bridge interface {
	// Paired reports whether this controller has a pairing with the bridge.
	Paired() bool
	// Pair runs pair-setup with the 8-digit setup code.
	Pair(pin string) error
	// Accessories reads the bridge's accessories and their characteristics.
	Accessories(ctx context.Context) ([]accessory, error)
	// Put writes one characteristic and returns nothing: the caller re-reads
	// to confirm the value.
	Put(ctx context.Context, aid, iid uint64, value any) error
	// Close drops the session; the pairing stays.
	Close()
	// Unpair removes this controller's pairing on the bridge, then the local
	// keys. Nothing is removed locally unless the bridge let go first.
	Unpair(ctx context.Context) error
}

// accessory, service and characteristic are plain copies of the HAP model,
// with short type codes ("4A" = Thermostat, "11" = CurrentTemperature).
type accessory struct {
	Aid      uint64
	Services []service
}

type service struct {
	Iid   uint64
	Type  string
	Chars []characteristic
}

type characteristic struct {
	Iid   uint64
	Type  string
	Value any
	Perms []string
}

// char returns the characteristic of the given short type, or nil.
func (s service) char(typ string) *characteristic {
	for i := range s.Chars {
		if s.Chars[i].Type == typ {
			return &s.Chars[i]
		}
	}
	return nil
}

// service returns the first service of the given short type, or nil.
func (a accessory) service(typ string) *service {
	for i := range a.Services {
		if a.Services[i].Type == typ {
			return &a.Services[i]
		}
	}
	return nil
}

// HAP short type codes used by the provider.
const (
	svcAccessoryInfo = "3E"
	svcThermostat    = "4A"

	chrName                  = "23"
	chrSerial                = "30"
	chrCurrentHeatingCooling = "F"
	chrTargetHeatingCooling  = "33"
	chrCurrentRelHumidity    = "10"
	chrCurrentTemperature    = "11"
	chrTargetTemperature     = "35"
)

// The HAP setup code is 8 digits, shown as XXX-XX-XXX.
func formatSetupCode(code string) (string, error) {
	c := strings.NewReplacer("-", "", " ", "").Replace(code)
	if len(c) != 8 {
		return "", errors.New("koppelcode: acht cijfers verwacht")
	}
	for _, r := range c {
		if r < '0' || r > '9' {
			return "", errors.New("koppelcode: alleen cijfers")
		}
	}
	return c[:3] + "-" + c[3:5] + "-" + c[5:], nil
}

// hkBridge is the hkontroller-backed bridge.
type hkBridge struct {
	mu   sync.Mutex
	dir  string
	ctrl *hkontroller.Controller
	dev  *hkontroller.Device
}

// controllerID names this gateway as a controller on the bridge; it is also
// the controller name passed to hkontroller, which must match.
const controllerID = "HomeEnergyWatch"

// newHKBridge prepares a bridge at host:port. Pairing keys and the controller
// key live in dir (per instance, 0700); nothing connects until used.
func newHKBridge(dir, name, host string, port int) (*hkBridge, error) {
	ip := net.ParseIP(host)
	if ip == nil {
		return nil, fmt.Errorf("homekit: %q is geen IP-adres", host)
	}
	ctrl, err := hkontroller.NewController(hkontroller.NewFsStore(filepath.Clean(dir)), controllerID)
	if err != nil {
		return nil, fmt.Errorf("homekit: sleutels: %w", err)
	}
	if err := ctrl.LoadPairings(); err != nil {
		return nil, fmt.Errorf("homekit: pairings laden: %w", err)
	}
	dev := ctrl.AddAddressDevice(name, ip, port)
	return &hkBridge{dir: dir, ctrl: ctrl, dev: dev}, nil
}

func (b *hkBridge) Paired() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.dev.IsPaired()
}

func (b *hkBridge) Pair(pin string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	code, err := formatSetupCode(pin)
	if err != nil {
		return err
	}
	return b.dev.PairSetup(code)
}

// session makes sure the encrypted session is up (pair-verify), reconnecting
// after a drop. Callers hold b.mu.
func (b *hkBridge) session() error {
	if b.dev.IsVerified() {
		return nil
	}
	if !b.dev.IsPaired() {
		return errors.New("homekit: bridge is niet gekoppeld")
	}
	return b.dev.PairVerify()
}

// lockCtx takes the bridge lock, or gives up when ctx is done. A session that
// is stuck inside the library holds the lock; a later read must then fail at
// its deadline instead of waiting forever.
func (b *hkBridge) lockCtx(ctx context.Context) error {
	for {
		if b.mu.TryLock() {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}

func (b *hkBridge) Accessories(ctx context.Context) ([]accessory, error) {
	if err := b.lockCtx(ctx); err != nil {
		return nil, err
	}
	defer b.mu.Unlock()
	if err := b.session(); err != nil {
		b.dev.Close()
		return nil, err
	}
	if err := ctxErr(ctx); err != nil {
		return nil, err
	}
	if err := b.dev.GetAccessories(); err != nil {
		b.dev.Close()
		return nil, err
	}
	var out []accessory
	for _, a := range b.dev.Accessories() {
		acc := accessory{Aid: a.Id}
		for _, s := range a.Ss {
			svc := service{Iid: s.Id, Type: string(s.Type.ToShort())}
			for _, c := range s.Cs {
				svc.Chars = append(svc.Chars, characteristic{
					Iid:   c.Iid,
					Type:  string(c.Type.ToShort()),
					Value: c.Value,
					Perms: c.Permissions,
				})
			}
			acc.Services = append(acc.Services, svc)
		}
		out = append(out, acc)
	}
	return out, nil
}

func (b *hkBridge) Put(ctx context.Context, aid, iid uint64, value any) error {
	if err := b.lockCtx(ctx); err != nil {
		return err
	}
	defer b.mu.Unlock()
	if err := b.session(); err != nil {
		b.dev.Close()
		return err
	}
	if err := ctxErr(ctx); err != nil {
		return err
	}
	if err := b.dev.PutCharacteristic(aid, iid, value); err != nil {
		b.dev.Close()
		return err
	}
	return nil
}

func (b *hkBridge) Close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.dev.Close()
}

func ctxErr(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
		return nil
	}
}

// parsePort reads the configured port; the default is HAP's usual 80 on a
// HAP bridge.
func parsePort(s string) int {
	n, err := strconv.Atoi(s)
	if err != nil || n <= 0 || n > 65535 {
		return 80
	}
	return n
}

// Unpair removes this controller from the bridge (PairRemove) and deletes the
// local pairing and keys. It calls PairRemove directly: hkontroller's
// Device.Unpair emits an event that closes the connection before the request
// is sent, and the call then hangs.
func (b *hkBridge) Unpair(ctx context.Context) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.dev.IsPaired() {
		if err := b.session(); err != nil {
			b.dev.Close()
			return err
		}
		if err := ctxErr(ctx); err != nil {
			b.dev.Close()
			return err
		}
		if err := b.dev.PairRemove(controllerID); err != nil {
			b.dev.Close()
			return fmt.Errorf("bridge heeft de koppeling niet opgeheven: %w", err)
		}
	}
	b.dev.Close()
	return os.RemoveAll(b.dir)
}
