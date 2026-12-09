package netif

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"syscall"
	"testing"
)

// canBindToDevice reports whether this process may use SO_BINDTODEVICE.
func canBindToDevice(t *testing.T) bool {
	fd, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Close(fd)
	return syscall.BindToDevice(fd, "lo") == nil
}

// TestPinFallbackLinux checks both Linux paths: with the capability the
// socket is bound to the device; without it, rdl warns once (with the
// setcap command) and relies on the source address.
func TestPinFallbackLinux(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	it := loopback(t)
	direct := canBindToDevice(t)
	capOnce = sync.Once{} // earlier tests may have used the one warning
	called := 0
	err := dialPinned(it, srv.URL, func(s string) {
		called++
		if !strings.Contains(s, "setcap cap_net_raw+ep") {
			t.Errorf("hint must say how to enable it: %s", s)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if direct && called != 0 {
		t.Fatal("no warning expected when SO_BINDTODEVICE works")
	}
	if !direct && called != 1 {
		t.Fatalf("without CAP_NET_RAW rdl must warn once, warned %d times", called)
	}
	t.Logf("SO_BINDTODEVICE permitted: %v", direct)
}

func TestNeedCapFallbackUsesSourceAddr(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	old := pinHook
	pinHook = func(uintptr, string, Iface) error { return errNeedCap }
	defer func() { pinHook = old }()
	it := loopback(t)
	if err := dialPinned(it, srv.URL, nil); err != nil {
		t.Fatalf("with a source address the fallback must connect: %v", err)
	}
	it.Addrs = nil
	err := dialPinned(it, srv.URL, nil)
	if err == nil || !strings.Contains(err.Error(), "setcap") {
		t.Fatalf("without a source address the error must say how to fix it: %v", err)
	}
}
