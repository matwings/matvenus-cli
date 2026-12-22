//go:build linux

package credentials

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

const secretService = "org.freedesktop.Secret.Service"
const secretItem = "org.freedesktop.Secret.Item"
const secretCollection = "org.freedesktop.Secret.Collection"
const secretPath = dbus.ObjectPath("/org/freedesktop/secrets")

// Use the standard plain session only over an authenticated local Unix bus.
// Key bytes travel in method bodies, never process arguments or diagnostics.
// The service owns encryption at rest. No activation, unlocking or UI prompts.
type secretServiceVault struct{}

func nativeVault() Vault { return secretServiceVault{} }

type serviceSession struct {
	conn   *dbus.Conn
	ctx    context.Context
	cancel context.CancelFunc
	owner  string
	path   dbus.ObjectPath
}
type serviceSecret struct {
	Session     dbus.ObjectPath
	Parameters  []byte
	Value       []byte
	ContentType string
}

func unixBusAddresses(address string) ([]string, error) {
	if address == "" {
		address = "unix:path=" + dbus.EscapeBusAddressValue("/run/user/"+strconv.Itoa(os.Geteuid())+"/bus")
	}
	var sockets []string
	for _, candidate := range strings.Split(address, ";") {
		if !strings.HasPrefix(candidate, "unix:") {
			return nil, errors.New("Local Unix session bus required")
		}
		values := map[string]string{}
		for _, pair := range strings.Split(strings.TrimPrefix(candidate, "unix:"), ",") {
			key, value, ok := strings.Cut(pair, "=")
			if !ok || values[key] != "" || (key != "path" && key != "abstract" && key != "guid") {
				return nil, errors.New("Invalid session bus address")
			}
			decoded, err := dbus.UnescapeBusAddressValue(value)
			if err != nil || decoded == "" || strings.ContainsRune(decoded, '\x00') {
				return nil, errors.New("Invalid session bus address")
			}
			values[key] = decoded
		}
		path, abstract := values["path"], values["abstract"]
		if (path == "") == (abstract == "") || path != "" && !filepath.IsAbs(path) {
			return nil, errors.New("Invalid Unix socket address")
		}
		if abstract != "" {
			path = "@" + abstract
		}
		sockets = append(sockets, path)
	}
	return sockets, nil
}

func connectService(parent context.Context) (*serviceSession, error) {
	ctx, cancel := context.WithTimeout(parent, 8*time.Second)
	addresses, err := unixBusAddresses(os.Getenv("DBUS_SESSION_BUS_ADDRESS"))
	if err != nil {
		cancel()
		return nil, err
	}
	var socket net.Conn
	for _, address := range addresses {
		socket, err = (&net.Dialer{}).DialContext(ctx, "unix", address)
		if err == nil {
			break
		}
	}
	if err != nil {
		cancel()
		return nil, errors.New("Session bus unavailable")
	}
	conn, err := dbus.NewConn(socket, dbus.WithContext(ctx))
	if err != nil {
		socket.Close()
		cancel()
		return nil, errors.New("Session bus unavailable")
	}
	s := &serviceSession{conn: conn, ctx: ctx, cancel: cancel}
	ok := false
	defer func() {
		if !ok {
			s.close()
		}
	}()
	if conn.Auth([]dbus.Auth{dbus.AuthExternal(strconv.Itoa(os.Geteuid()))}) != nil || conn.Hello() != nil {
		return nil, errors.New("Session bus authentication failed")
	}
	// Bind every subsequent call to this unique owner; a name handover cannot
	// redirect a live secret session to a different process.
	if conn.BusObject().CallWithContext(ctx, "org.freedesktop.DBus.GetNameOwner", 0, "org.freedesktop.secrets").Store(&s.owner) != nil || !strings.HasPrefix(s.owner, ":") {
		return nil, errors.New("Secret Service unavailable")
	}
	var uid uint32
	if conn.BusObject().CallWithContext(ctx, "org.freedesktop.DBus.GetConnectionUnixUser", 0, s.owner).Store(&uid) != nil || uid != uint32(os.Geteuid()) {
		return nil, errors.New("Secret Service user mismatch")
	}
	var output dbus.Variant
	if s.call(secretPath, secretService+".OpenSession", "plain", dbus.MakeVariant("")).Store(&output, &s.path) != nil || output.Value() != "" || !validObject(s.path) {
		return nil, errors.New("Secret session unavailable")
	}
	ok = true
	return s, nil
}

func validObject(path dbus.ObjectPath) bool { return path.IsValid() && path != "/" }
func (s *serviceSession) call(path dbus.ObjectPath, method string, args ...any) *dbus.Call {
	return s.conn.Object(s.owner, path).CallWithContext(s.ctx, method, dbus.FlagNoAutoStart, args...)
}
func (s *serviceSession) close() {
	if validObject(s.path) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		s.conn.Object(s.owner, s.path).CallWithContext(ctx, "org.freedesktop.Secret.Session.Close", dbus.FlagNoAutoStart)
		cancel()
	}
	s.conn.Close()
	s.cancel()
}
func attributes(origin, slot string) map[string]string {
	return map[string]string{"application": "matwingsvenus-open-platform-cli", "api_origin_sha256": strings.TrimSuffix(nativeFilename(origin, slot), ".json")}
}
func (s *serviceSession) item(origin, slot string) (dbus.ObjectPath, error) {
	var unlocked, locked []dbus.ObjectPath
	if s.call(secretPath, secretService+".SearchItems", attributes(origin, slot)).Store(&unlocked, &locked) != nil || len(locked) != 0 || len(unlocked) > 1 {
		return "", errors.New("Secret item locked or ambiguous")
	}
	if len(unlocked) == 0 {
		return "/", nil
	}
	if !validObject(unlocked[0]) {
		return "", errors.New("Invalid secret item")
	}
	return unlocked[0], nil
}

func (secretServiceVault) Get(ctx context.Context, origin, slot string) ([]byte, error) {
	s, err := connectService(ctx)
	if err != nil {
		return nil, err
	}
	defer s.close()
	item, err := s.item(origin, slot)
	if err != nil || item == "/" {
		return nil, err
	}
	var secrets map[dbus.ObjectPath]serviceSecret
	if s.call(secretPath, secretService+".GetSecrets", []dbus.ObjectPath{item}, s.path).Store(&secrets) != nil {
		return nil, errors.New("Secret read failed")
	}
	value, ok := secrets[item]
	// ContentType is advisory and some providers normalize it. The manager
	// validates the actual bounded JSON, origin and Key before using any bytes.
	if !ok || len(secrets) != 1 || value.Session != s.path || len(value.Parameters) != 0 || len(value.Value) == 0 || len(value.Value) > 16384 {
		return nil, errors.New("Invalid secret data")
	}
	return value.Value, nil
}

func (secretServiceVault) Set(ctx context.Context, origin, slot string, data []byte) error {
	if len(data) == 0 || len(data) > 16384 {
		return errNativeWriteNotStarted
	}
	s, err := connectService(ctx)
	if err != nil {
		return errNativeWriteNotStarted
	}
	defer s.close()
	item, err := s.item(origin, slot)
	if err != nil {
		return errNativeWriteNotStarted
	}
	secret := serviceSecret{s.path, []byte{}, data, "application/octet-stream"}
	if item != "/" {
		// Update the existing item in its actual collection, even after an alias
		// change. Never delete a prior credential to save its replacement.
		if s.call(item, secretItem+".SetSecret", secret).Err != nil {
			return errors.New("Secret update not confirmed")
		}
		return nil
	}
	var collection dbus.ObjectPath
	if s.call(secretPath, secretService+".ReadAlias", "default").Store(&collection) != nil || !validObject(collection) {
		return errNativeWriteNotStarted
	}
	var locked dbus.Variant
	if s.call(collection, "org.freedesktop.DBus.Properties.Get", secretCollection, "Locked").Store(&locked) != nil || locked.Value() != false {
		return errNativeWriteNotStarted
	}
	properties := map[string]dbus.Variant{secretItem + ".Label": dbus.MakeVariant("MatwingsVenus Open Platform CLI"), secretItem + ".Attributes": dbus.MakeVariant(attributes(origin, slot))}
	var result, prompt dbus.ObjectPath
	if s.call(collection, secretCollection+".CreateItem", properties, secret, true).Store(&result, &prompt) != nil || !validObject(result) || prompt != "/" {
		return errors.New("Secret creation not confirmed")
	}
	return nil
}

func (secretServiceVault) Delete(ctx context.Context, origin, slot string) error {
	s, err := connectService(ctx)
	if err != nil {
		return err
	}
	defer s.close()
	item, err := s.item(origin, slot)
	if err != nil || item == "/" {
		return err
	}
	var prompt dbus.ObjectPath
	if s.call(item, secretItem+".Delete").Store(&prompt) != nil || prompt != "/" {
		return errors.New("Secret deletion not confirmed")
	}
	// A successful reply plus an exact requery confirms cleanup. Do not erase
	// recovery metadata after a lost receipt, a prompt, or a concurrent item.
	remaining, err := s.item(origin, slot)
	if err != nil || remaining != "/" {
		return errors.New("Secret cleanup incomplete")
	}
	return nil
}
