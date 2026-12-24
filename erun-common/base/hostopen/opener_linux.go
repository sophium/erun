package hostopen

import (
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

// Connect only to an existing local bus. SessionBus may run dbus-launch
// during discovery, which would add a helper to the desktop process tree.
func File(executable string, args []string) (bool, error) {
	if executable != "xdg-open" || len(args) != 1 {
		return false, nil
	}
	return portalRequest(args[0], "")
}
func browser(raw string) (bool, error) { return portalRequest("", raw) }
func portalRequest(file, raw string) (bool, error) {
	address := os.Getenv("DBUS_SESSION_BUS_ADDRESS")
	if !strings.HasPrefix(address, "unix:") || strings.Contains(address, ";") {
		return false, nil
	}
	var path string
	var info os.FileInfo
	var err error
	if file != "" {
		path, err = filepath.Abs(file)
		if err != nil {
			return true, err
		}
		info, err = os.Stat(path)
		if err != nil {
			return true, err
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	bus, err := dbus.Connect(address, dbus.WithContext(ctx))
	if err != nil {
		return false, nil
	}
	defer func() { _ = bus.Close() }()
	return openPortalTarget(ctx, bus, raw, path, info)
}

func openPortalTarget(ctx context.Context, bus *dbus.Conn, raw, path string, info os.FileInfo) (bool, error) {
	var call *dbus.Call
	switch {
	case raw != "":
		portal := bus.Object("org.freedesktop.portal.Desktop", "/org/freedesktop/portal/desktop")
		call = portal.CallWithContext(ctx, "org.freedesktop.portal.OpenURI.OpenURI", 0, "", raw, map[string]dbus.Variant{})
	case info != nil && info.IsDir():
		uri := (&url.URL{Scheme: "file", Path: path}).String()
		manager := bus.Object("org.freedesktop.FileManager1", "/org/freedesktop/FileManager1")
		call = manager.CallWithContext(ctx, "org.freedesktop.FileManager1.ShowFolders", 0, []string{uri}, "")
	default:
		if info == nil || !info.Mode().IsRegular() || !bus.SupportsUnixFDs() {
			return false, nil
		}
		f, err := os.Open(path)
		if err != nil {
			return true, err
		}
		defer func() { _ = f.Close() }()
		portal := bus.Object("org.freedesktop.portal.Desktop", "/org/freedesktop/portal/desktop")
		call = portal.CallWithContext(ctx, "org.freedesktop.portal.OpenURI.OpenFile", 0, "", dbus.UnixFD(f.Fd()), map[string]dbus.Variant{})
	}
	return portalResult(call.Err)
}

func portalResult(err error) (bool, error) {
	// Retry only when no handler received the request. A timeout or denial
	// must not open another window or bypass desktop authorization.
	var e dbus.Error
	if errors.As(err, &e) {
		switch e.Name {
		case "org.freedesktop.DBus.Error.ServiceUnknown", "org.freedesktop.DBus.Error.UnknownMethod", "org.freedesktop.DBus.Error.UnknownInterface", "org.freedesktop.DBus.Error.NameHasNoOwner":
			return false, nil
		}
	}
	return true, err
}
