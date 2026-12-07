package mesh

import (
	"bufio"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"testing/iotest"
	"time"
	"unsafe"
)

const (
	testAcceptLimit    = syscall.Errno(10024)
	testKilledExitCode = 1
)

func limitTestLog(uint64) error { return errors.New("RLIMIT_FSIZE is Unix-only") }

func testSecurityDescriptor(t *testing.T, value string) uintptr {
	t.Helper()
	sddl, err := syscall.UTF16PtrFromString(value)
	must(t, err)
	var sd uintptr
	r, _, err := fromSDDL.Call(uintptr(unsafe.Pointer(sddl)), sddlRevision, uintptr(unsafe.Pointer(&sd)), 0)
	if r == 0 {
		t.Fatal(err)
	}
	t.Cleanup(func() { syscall.LocalFree(syscall.Handle(sd)) })
	return sd
}

func TestWindowsPrivateDir(t *testing.T) {
	root := socketDir(t)
	good := filepath.Join(root, "create")
	err := CheckPrivateDir(good)
	require(t, errors.Is(err, os.ErrNotExist), "verify-only check on a missing path: %v", err)
	_, err = os.Stat(good)
	require(t, errors.Is(err, os.ErrNotExist), "verify-only check created the directory: %v", err)
	must(t, EnsurePrivateDir(good))
	must(t, EnsurePrivateDir(good))
	must(t, CheckPrivateDir(good))

	user, err := currentUserSID()
	must(t, err)
	protected := "O:" + user + "D:P(A;OICI;FA;;;" + user + ")(A;OICI;FA;;;SY)"
	for _, tc := range []struct{ name, sddl string }{
		{"users", protected + "(A;OICI;FR;;;BU)"},
		{"everyone", protected + "(A;OICI;FR;;;WD)"},
		{"authenticated", protected + "(A;OICI;FR;;;AU)"},
		{"inherit only", protected + "(A;OICIIO;FR;;;WD)"},
		{"conditional", protected + "(XA;OICI;FR;;;" + user + `;(@User.Department == "Finance"))`},
		{"unprotected", strings.Replace(protected, "D:P", "D:", 1)},
		{"no file inheritance", "O:" + user + "D:P(A;;FA;;;" + user + ")(A;OICI;FA;;;SY)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(root, strings.ReplaceAll(tc.name, " ", "-"))
			name, err := syscall.UTF16PtrFromString(path)
			must(t, err)
			sa := syscall.SecurityAttributes{SecurityDescriptor: testSecurityDescriptor(t, tc.sddl)}
			sa.Length = uint32(unsafe.Sizeof(sa))
			must(t, syscall.CreateDirectory(name, &sa))
			err = CheckPrivateDir(path)
			require(t, err != nil, "accepted %s directory", tc.name)
			if tc.name == "unprotected" {
				require(t, strings.Contains(err.Error(), "let agm create it"), "missing directory remedy: %v", err)
			}
			require(t, EnsurePrivateDir(path) != nil, "create-or-check accepted %s directory", tc.name)
		})
	}
	for _, value := range []string{"O:" + user, "O:" + user + "D:NO_ACCESS_CONTROL", "O:SY" + protected[strings.Index(protected, "D:"):]} {
		require(t, !privateDescriptor(value, user), "accepted absent/null DACL or different owner")
	}

	t.Run("conditional string with ace delimiters", func(t *testing.T) {
		literal := "y)(A;OICI;FA;;;" + user
		sd := testSecurityDescriptor(t, protected+`(XA;OICI;FA;;;WD;(@User.x == "`+literal+`"))`)
		var text *uint16
		var n uint32
		r, _, err := toSDDL.Call(sd, sddlRevision, ownerAndDACL, uintptr(unsafe.Pointer(&text)), uintptr(unsafe.Pointer(&n)))
		if r == 0 {
			t.Fatal(err)
		}
		defer syscall.LocalFree(syscall.Handle(uintptr(unsafe.Pointer(text))))
		value := syscall.UTF16ToString(unsafe.Slice(text, n))
		require(t, strings.Contains(value, literal), "Windows did not preserve the fixture's ACE delimiters")
		require(t, !privateDescriptor(value, user), "accepted a conditional ACE containing ACE delimiters")
	})

	link := filepath.Join(root, "junction")
	out, err := exec.Command("cmd.exe", "/d", "/c", "mklink", "/J", link, good).CombinedOutput()
	require(t, err == nil, "create test junction: %v: %s", err, out)
	require(t, CheckPrivateDir(link) != nil, "accepted a junction to a private directory")
}

func TestWindowsSocketPath(t *testing.T) {
	dir := socketDir(t)
	sock := filepath.Join(dir, "s")
	must(t, os.WriteFile(sock, []byte("keep"), 0o600))
	if d, err := Start(sock, dir); err == nil {
		_ = d.Close()
		t.Fatal("started over a regular file")
	}
	data, err := os.ReadFile(sock)
	must(t, err)
	require(t, string(data) == "keep", "refused start changed the regular file")

	long := filepath.Join(dir, strings.Repeat("x", 108-len(dir)-1))
	if d, err := Start(long, dir); err == nil {
		_ = d.Close()
		t.Fatal("started with a 108-byte socket path")
	} else {
		require(t, strings.Contains(err.Error(), "107 bytes"), "wrong path-length error: %v", err)
	}
}

func TestWindowsNonASCIIPath(t *testing.T) {
	dir := filepath.Join(socketDir(t), "ağ-ü")
	must(t, EnsurePrivateDir(dir))
	path := filepath.Join(dir, "mesh.sock")
	d, err := Start(path, dir)
	must(t, err)
	t.Cleanup(func() { _ = d.Close() })

	connect(t, path).ok("list", nil)
	fi, err := os.Lstat(path)
	must(t, err)
	require(t, fi.Mode().Type() == os.ModeSocket, "expected %s to be a socket, got %v", path, fi.Mode())
}

type timeoutOnceConn struct {
	net.Conn
	source io.Reader
	reads  int
}

func (c *timeoutOnceConn) SetReadDeadline(time.Time) error { return nil }

func (c *timeoutOnceConn) Read(p []byte) (int, error) {
	c.reads++
	if c.reads == 2 {
		return 0, os.ErrDeadlineExceeded
	}
	return c.source.Read(p)
}

func TestWindowsReadRetriesBelowBufio(t *testing.T) {
	c := &timeoutOnceConn{source: iotest.OneByteReader(strings.NewReader("a\n"))}
	r := bufio.NewReader(socketReader(c))
	line, err := r.ReadString('\n')
	require(t, err == nil && line == "a\n", "partial line was lost after retry: %q, %v", line, err)
	_, err = r.ReadByte()
	require(t, errors.Is(err, io.EOF), "retry hid the close: %v", err)
}
