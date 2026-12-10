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
	"sync/atomic"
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

// session is one controller connection to the bridge: the controller with
// the stored pairings and its device. mu serialises the calls on it.
type session struct {
	mu   sync.Mutex
	ctrl *hkontroller.Controller
	dev  *hkontroller.Device
}

// hkBridge is the hkontroller-backed bridge. A session whose call never
// returns keeps its lock; the caller's deadline then drops that session
// (abandon), and the next call opens a fresh one, so one stuck connection
// does not block the bridge for good.
type hkBridge struct {
	dir    string
	name   string
	ip     net.IP
	port   int
	cur    atomic.Pointer[session]
	openMu sync.Mutex // serialises opening a session, not the calls
}

// controllerID names this gateway as a controller on the bridge; it is also
// the controller name passed to hkontroller, which must match.
const controllerID = "HomeEnergyWatch"

// openSession loads the controller and its pairings from dir and adds the
// bridge at ip:port.
func openSession(dir, name string, ip net.IP, port int) (*session, error) {
	ctrl, err := hkontroller.NewController(hkontroller.NewFsStore(filepath.Clean(dir)), controllerID)
	if err != nil {
		return nil, fmt.Errorf("homekit: sleutels: %w", err)
	}
	if err := ctrl.LoadPairings(); err != nil {
		return nil, fmt.Errorf("homekit: pairings laden: %w", err)
	}
	return &session{ctrl: ctrl, dev: ctrl.AddAddressDevice(name, ip, port)}, nil
}

// newHKBridge prepares a bridge at host:port. Pairing keys and the controller
// key live in dir (per instance, 0700); nothing connects until used.
func newHKBridge(dir, name, host string, port int) (*hkBridge, error) {
	ip := net.ParseIP(host)
	if ip == nil {
		return nil, fmt.Errorf("homekit: %q is geen IP-adres", host)
	}
	s, err := openSession(dir, name, ip, port)
	if err != nil {
		return nil, err
	}
	b := &hkBridge{dir: dir, name: name, ip: ip, port: port}
	b.cur.Store(s)
	return b, nil
}

// current returns the session in use, opening one when there is none.
func (b *hkBridge) current() (*session, error) {
	if s := b.cur.Load(); s != nil {
		return s, nil
	}
	b.openMu.Lock()
	defer b.openMu.Unlock()
	if s := b.cur.Load(); s != nil {
		return s, nil
	}
	s, err := openSession(b.dir, b.name, b.ip, b.port)
	if err != nil {
		return nil, err
	}
	b.cur.Store(s)
	return s, nil
}

// abandon drops a session whose call did not return in time. That call keeps
// running in the background on the old session; the next call opens a new one.
func (b *hkBridge) abandon(s *session) {
	b.cur.CompareAndSwap(s, nil)
}

func (b *hkBridge) Paired() bool {
	s, err := b.current()
	if err != nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.dev.IsPaired()
}

func (b *hkBridge) Pair(pin string) error {
	s, err := b.current()
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	code, err := formatSetupCode(pin)
	if err != nil {
		return err
	}
	return s.dev.PairSetup(code)
}

// verify makes sure the encrypted session is up (pair-verify), reconnecting
// after a drop. Callers hold s.mu.
func (s *session) verify() error {
	if s.dev.IsVerified() {
		return nil
	}
	if !s.dev.IsPaired() {
		return errors.New("homekit: bridge is niet gekoppeld")
	}
	return s.dev.PairVerify()
}

// lockCtx takes the session lock, or gives up when ctx is done. A call stuck
// inside the library holds the lock; a later call must then fail at its
// deadline instead of waiting forever.
func (s *session) lockCtx(ctx context.Context) error {
	for {
		if s.mu.TryLock() {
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
	s, err := b.current()
	if err != nil {
		return nil, err
	}
	if err := s.lockCtx(ctx); err != nil {
		b.abandon(s)
		return nil, err
	}
	defer s.mu.Unlock()
	if err := s.verify(); err != nil {
		s.dev.Close()
		return nil, err
	}
	if err := ctxErr(ctx); err != nil {
		return nil, err
	}
	if err := s.dev.GetAccessories(); err != nil {
		s.dev.Close()
		return nil, err
	}
	var out []accessory
	for _, a := range s.dev.Accessories() {
		acc := accessory{Aid: a.Id}
		for _, sv := range a.Ss {
			svc := service{Iid: sv.Id, Type: string(sv.Type.ToShort())}
			for _, c := range sv.Cs {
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
	s, err := b.current()
	if err != nil {
		return err
	}
	if err := s.lockCtx(ctx); err != nil {
		b.abandon(s)
		return err
	}
	defer s.mu.Unlock()
	if err := s.verify(); err != nil {
		s.dev.Close()
		return err
	}
	if err := ctxErr(ctx); err != nil {
		return err
	}
	if err := s.dev.PutCharacteristic(aid, iid, value); err != nil {
		s.dev.Close()
		return err
	}
	return nil
}

func (b *hkBridge) Close() {
	s := b.cur.Load()
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dev.Close()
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
	s, err := b.current()
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dev.IsPaired() {
		if err := s.verify(); err != nil {
			s.dev.Close()
			return err
		}
		if err := ctxErr(ctx); err != nil {
			s.dev.Close()
			return err
		}
		if err := s.dev.PairRemove(controllerID); err != nil {
			s.dev.Close()
			return fmt.Errorf("bridge heeft de koppeling niet opgeheven: %w", err)
		}
	}
	s.dev.Close()
	return os.RemoveAll(b.dir)
}
