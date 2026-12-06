package windowsprobe

import (
	"bufio"
	"errors"
	"io"
	"net"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

var (
	advapi     = syscall.NewLazyDLL("advapi32.dll")
	fromString = advapi.NewProc("ConvertStringSecurityDescriptorToSecurityDescriptorW")
	toString   = advapi.NewProc("ConvertSecurityDescriptorToStringSecurityDescriptorW")
	readSD     = advapi.NewProc("GetNamedSecurityInfoW")
)

const (
	sddlRevision    = 1
	fileObject      = 1
	ownerAndDACL    = 0x5
	systemSID       = "S-1-5-18"
	wsaAccessDenied = syscall.Errno(10013)
)

func currentSID(t *testing.T) string {
	t.Helper()
	token, err := syscall.OpenCurrentProcessToken()
	if err != nil {
		t.Fatal(err)
	}
	defer token.Close()
	user, err := token.GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	sid, err := user.User.Sid.String()
	if err != nil {
		t.Fatal(err)
	}
	return sid
}

func utf16(t *testing.T, s string) *uint16 {
	t.Helper()
	p, err := syscall.UTF16PtrFromString(s)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func nativeSD(t *testing.T, sddl string) uintptr {
	t.Helper()
	var sd uintptr
	r, _, err := fromString.Call(uintptr(unsafe.Pointer(utf16(t, sddl))), sddlRevision, uintptr(unsafe.Pointer(&sd)), 0)
	if r == 0 {
		t.Fatalf("parse SDDL: %v", err)
	}
	t.Cleanup(func() { syscall.LocalFree(syscall.Handle(sd)) })
	return sd
}

func sddlText(t *testing.T, sd uintptr) string {
	t.Helper()
	var text *uint16
	var n uint32
	r, _, err := toString.Call(sd, sddlRevision, ownerAndDACL, uintptr(unsafe.Pointer(&text)), uintptr(unsafe.Pointer(&n)))
	if r == 0 {
		t.Fatalf("format SDDL: %v", err)
	}
	defer syscall.LocalFree(syscall.Handle(uintptr(unsafe.Pointer(text))))
	return syscall.UTF16ToString(unsafe.Slice(text, n))
}

func createWithACL(t *testing.T, path string, sd uintptr) {
	t.Helper()
	sa := syscall.SecurityAttributes{Length: uint32(unsafe.Sizeof(syscall.SecurityAttributes{})), SecurityDescriptor: sd}
	if err := syscall.CreateDirectory(utf16(t, path), &sa); err != nil {
		t.Fatalf("create directory: %v", err)
	}
}

func diskSD(t *testing.T, path string) uintptr {
	t.Helper()
	var sd uintptr
	r, _, _ := readSD.Call(uintptr(unsafe.Pointer(utf16(t, path))), fileObject, ownerAndDACL, 0, 0, 0, 0, uintptr(unsafe.Pointer(&sd)))
	if r != 0 {
		t.Fatalf("read filesystem security descriptor: %v", syscall.Errno(r))
	}
	t.Cleanup(func() { syscall.LocalFree(syscall.Handle(sd)) })
	return sd
}

func normalizedSID(s string) string {
	sid, err := syscall.StringToSid(s)
	if err != nil {
		return ""
	}
	canonical, _ := sid.String()
	return canonical
}

func proposed(sid string) string {
	return "O:" + sid + "D:P(A;OICI;FA;;;" + sid + ")(A;OICI;FA;;;SY)"
}

// Check the narrow descriptor produced by the probe, not arbitrary SDDL syntax.
func privateDescriptor(sddl, user string) bool {
	owner, dacl, ok := strings.Cut(strings.TrimPrefix(sddl, "O:"), "D:")
	if !ok || !strings.HasPrefix(sddl, "O:") || normalizedSID(owner) != user ||
		!strings.HasSuffix(dacl, ")") || strings.Count(dacl, "(") != strings.Count(dacl, ")") {
		return false
	}
	flags, aces, ok := strings.Cut(dacl, "(")
	if !ok || !strings.Contains(flags, "P") {
		return false
	}
	for _, ace := range strings.Split(strings.TrimSuffix(aces, ")"), ")(") {
		p := strings.Split(ace, ";")
		if len(p) != 6 || p[0] != "A" {
			return false
		}
		if sid := normalizedSID(p[5]); sid != user && sid != systemSID {
			return false
		}
	}
	return true
}

func TestACL(t *testing.T) {
	user := currentSID(t)
	for _, tc := range []struct {
		name, sddl string
		allowed    bool
	}{
		{"system can inherit, user cannot", "O:" + user + "D:P(A;;FA;;;" + user + ")(A;OICI;FA;;;SY)", false},
		{"proposed", proposed(user), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "d")
			createWithACL(t, dir, nativeSD(t, tc.sddl))
			path := filepath.Join(dir, "s")
			ln := unixListen(t, path)
			c, err := net.DialTimeout("unix", path, 2*time.Second)
			t.Logf("ACL policy=%q dial_ok=%t err=%v", tc.name, err == nil, err)
			if c != nil {
				defer c.Close()
			}
			if !tc.allowed {
				if !errors.Is(err, wsaAccessDenied) && !errors.Is(err, syscall.ERROR_ACCESS_DENIED) {
					t.Fatalf("want access denied, got %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			_ = ln.SetDeadline(time.Now().Add(2 * time.Second))
			s, err := ln.Accept()
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			_ = c.SetDeadline(time.Now().Add(2 * time.Second))
			_ = s.SetDeadline(time.Now().Add(2 * time.Second))
			if _, err := io.WriteString(c, "ping\n"); err != nil {
				t.Fatal(err)
			}
			if line, err := bufio.NewReader(s).ReadString('\n'); err != nil || line != "ping\n" {
				t.Fatalf("got %q: %v", line, err)
			}
		})
	}
}

func TestSDDL(t *testing.T) {
	user := currentSID(t)
	good := proposed(user)
	for _, tc := range []struct {
		name, sddl string
		onDisk     bool
		want       bool
	}{
		{"proposed", good, true, true},
		{"Users", good + "(A;OICI;FR;;;BU)", true, false},
		{"Everyone", good + "(A;OICI;FR;;;WD)", true, false},
		{"Authenticated Users", good + "(A;OICI;FR;;;AU)", true, false},
		{"inherit-only", good + "(A;OICIIO;FR;;;WD)", true, false},
		{"absent DACL", "O:" + user, false, false},
		{"null DACL", "O:" + user + "D:NO_ACCESS_CONTROL", false, false},
		{"different owner", "O:SY" + good[strings.Index(good, "D:"):], false, false},
		{"conditional", good + "(XA;OICI;FR;;;" + user + `;(@User.Department == "Finance"))`, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sd := nativeSD(t, tc.sddl)
			if tc.onDisk {
				path := filepath.Join(t.TempDir(), "d")
				createWithACL(t, path, sd)
				sd = diskSD(t, path)
			}
			sddl := sddlText(t, sd)
			got := privateDescriptor(sddl, user)
			t.Logf("SDDL case=%q filesystem=%t accepted=%t", tc.name, tc.onDisk, got)
			if got != tc.want {
				t.Errorf("want accepted=%t for %s", tc.want, sddl)
			}
		})
	}
}
